#!/usr/bin/env python3
"""通过真实 Git worktree、CLI、API 和浏览器验证提交对比保持只读。"""

from __future__ import annotations

import hashlib
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path
from typing import Any
from urllib.error import URLError
from urllib.parse import urlencode
from urllib.request import urlopen


FIXTURE_AUTHOR = "Branchdock Worktree Commit Compare Smoke"
FIXTURE_EMAIL = "branchdock-commit-compare@example.invalid"
ARTIFACT_DIRECTORY = Path("artifacts/worktree-commit-compare")


def command_environment() -> dict[str, str]:
    environment = os.environ.copy()
    for key in (
        "GIT_DIR",
        "GIT_WORK_TREE",
        "GIT_COMMON_DIR",
        "GIT_INDEX_FILE",
        "GIT_OBJECT_DIRECTORY",
        "GIT_ALTERNATE_OBJECT_DIRECTORIES",
    ):
        environment.pop(key, None)
    environment.update(
        {
            "GIT_AUTHOR_NAME": FIXTURE_AUTHOR,
            "GIT_AUTHOR_EMAIL": FIXTURE_EMAIL,
            "GIT_COMMITTER_NAME": FIXTURE_AUTHOR,
            "GIT_COMMITTER_EMAIL": FIXTURE_EMAIL,
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_OPTIONAL_LOCKS": "0",
            "GIT_TERMINAL_PROMPT": "0",
            "LC_ALL": "C.UTF-8",
            "TZ": "UTC",
        }
    )
    return environment


def run(
    arguments: list[str | Path],
    *,
    cwd: Path | None = None,
    timeout: float = 30,
    check: bool = True,
) -> subprocess.CompletedProcess[bytes]:
    result = subprocess.run(
        [str(argument) for argument in arguments],
        cwd=cwd,
        env=command_environment(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
        timeout=timeout,
    )
    if check and result.returncode:
        raise RuntimeError(
            f"命令退出码 {result.returncode}："
            f"{' '.join(str(argument) for argument in arguments)}\n"
            f"{result.stderr.decode('utf-8', errors='replace')}"
        )
    return result


def git(repository: Path, *arguments: str, check: bool = True) -> bytes:
    return run(["git", "--no-optional-locks", "-C", repository, *arguments], check=check).stdout


def git_text(repository: Path, *arguments: str) -> str:
    return git(repository, *arguments).decode("utf-8", errors="replace").strip()


def write_file(repository: Path, name: str, contents: str) -> None:
    (repository / name).write_text(contents, encoding="utf-8")


def commit_file(repository: Path, name: str, contents: str, subject: str) -> str:
    write_file(repository, name, contents)
    git(repository, "add", "--", name)
    run(["git", "-C", repository, "commit", "--quiet", "-m", subject])
    return git_text(repository, "rev-parse", "HEAD")


def create_fixture(paths: dict[str, Path]) -> dict[str, str]:
    repository = paths["main"]
    repository.mkdir(parents=True)
    run(["git", "init", "--quiet", "--initial-branch=main", repository])
    for key, value in (
        ("user.name", FIXTURE_AUTHOR),
        ("user.email", FIXTURE_EMAIL),
        ("core.hooksPath", os.devnull),
        ("core.autocrlf", "false"),
        ("commit.gpgsign", "false"),
    ):
        git(repository, "config", key, value)

    write_file(repository, "base.txt", "shared base\n")
    git(repository, "add", "--", "base.txt")
    run(["git", "-C", repository, "commit", "--quiet", "-m", "shared base commit"])
    heads = {"base": git_text(repository, "rev-parse", "HEAD")}

    run(["git", "-C", repository, "worktree", "add", "--quiet", "-b", "smoke/first", paths["first"], "HEAD"])
    run(["git", "-C", repository, "worktree", "add", "--quiet", "-b", "smoke/second", paths["second"], "HEAD"])
    heads["first_older"] = commit_file(paths["first"], "first-a.txt", "first commit A\n", "first-only commit A")
    heads["first"] = commit_file(paths["first"], "first-b.txt", "first commit B\n", "first-only commit B")
    heads["second_older"] = commit_file(paths["second"], "second-a.txt", "second commit A\n", "second-only commit A")
    heads["second"] = commit_file(paths["second"], "second-b.txt", "second commit B\n", "second-only commit B")

    run(["git", "-C", repository, "worktree", "add", "--detach", "--quiet", paths["same"], heads["first"]])
    write_file(paths["first"], "first-staged.txt", "staged change in first worktree\n")
    git(paths["first"], "add", "--", "first-staged.txt")
    write_file(paths["first"], "first-staged.txt", "staged then unstaged change\n")
    write_file(paths["first"], "first-untracked.txt", "untracked first change\n")
    write_file(paths["second"], "second-b.txt", "unstaged second change\n")
    write_file(paths["same"], "same-head-untracked.txt", "detached same-head change\n")

    run(["git", "-C", repository, "switch", "--orphan", "smoke/unrelated-root"])
    write_file(repository, "unrelated.txt", "unrelated root\n")
    git(repository, "add", "--", "unrelated.txt")
    run(["git", "-C", repository, "commit", "--quiet", "-m", "unrelated root commit"])
    heads["unrelated"] = git_text(repository, "rev-parse", "HEAD")
    run(["git", "-C", repository, "switch", "--quiet", "main"])
    run(["git", "-C", repository, "worktree", "add", "--detach", "--quiet", paths["unrelated"], heads["unrelated"]])
    return heads


def content_digest(repository: Path) -> str:
    digest = hashlib.sha256()
    for current, directories, filenames in os.walk(repository, followlinks=False):
        current_path = Path(current)
        if current_path == repository:
            directories[:] = [name for name in directories if name != ".git"]
            filenames = [name for name in filenames if name != ".git"]
        for name in sorted(directories + filenames):
            path = current_path / name
            relative = path.relative_to(repository).as_posix().encode("utf-8", errors="surrogateescape")
            metadata = path.lstat()
            digest.update(relative + b"\0")
            digest.update(f"{metadata.st_mode}\0".encode("ascii"))
            if path.is_symlink():
                digest.update(b"symlink\0" + os.fsencode(os.readlink(path)))
            elif path.is_file():
                digest.update(b"file\0" + hashlib.sha256(path.read_bytes()).digest())
            elif path.is_dir():
                digest.update(b"directory\0")
            else:
                digest.update(b"other\0")
    return digest.hexdigest()


def repository_state(repository: Path) -> dict[str, str | int]:
    index_value = Path(git_text(repository, "rev-parse", "--git-path", "index"))
    index_path = index_value if index_value.is_absolute() else repository / index_value
    metadata = index_path.stat()
    return {
        "files_sha256": content_digest(repository),
        "head": git_text(repository, "rev-parse", "HEAD"),
        "staged_diff_sha256": hashlib.sha256(git(repository, "diff", "--cached", "--binary")).hexdigest(),
        "unstaged_diff_sha256": hashlib.sha256(git(repository, "diff", "--binary")).hexdigest(),
        "status_sha256": hashlib.sha256(
            git(repository, "status", "--porcelain=v1", "-z", "--untracked-files=all")
        ).hexdigest(),
        "index_sha256": hashlib.sha256(index_path.read_bytes()).hexdigest(),
        "index_mtime_ns": metadata.st_mtime_ns,
    }


def state_snapshot(worktrees: dict[str, Path]) -> dict[str, Any]:
    repository = worktrees["main"]
    refs = git_text(repository, "for-each-ref", "--format=%(refname) %(objectname)").splitlines()
    worktree_list = git(repository, "worktree", "list", "--porcelain")
    return {
        "refs": refs,
        "worktree_list_sha256": hashlib.sha256(worktree_list).hexdigest(),
        "worktrees": {label: repository_state(path) for label, path in worktrees.items()},
    }


def parse_porcelain_status(output: bytes) -> list[dict[str, str | bool]]:
    fields = output.split(b"\0")
    files: list[dict[str, str | bool]] = []
    index = 0
    while index < len(fields):
        entry = fields[index]
        index += 1
        if len(entry) < 3:
            continue
        staged_status, unstaged_status = entry[0], entry[1]
        if staged_status in (ord("R"), ord("C")) or unstaged_status in (ord("R"), ord("C")):
            index += 1
        files.append(
            {
                "path": os.fsdecode(entry[3:]),
                "status": (chr(staged_status) + chr(unstaged_status)),
                "staged": staged_status not in (ord(" "), ord("?")),
                "unstaged": unstaged_status != ord(" "),
                "untracked": staged_status == ord("?") and unstaged_status == ord("?"),
            }
        )
    return files


def redact_value(value: Any, replacements: dict[str, str]) -> Any:
    if isinstance(value, str):
        return redact_text(value, replacements)
    if isinstance(value, list):
        return [redact_value(item, replacements) for item in value]
    if isinstance(value, dict):
        return {key: redact_value(item, replacements) for key, item in value.items()}
    return value


def write_json_artifact(path: Path, payload: dict[str, Any], replacements: dict[str, str]) -> None:
    safe_payload = redact_value(payload, replacements)
    path.write_text(json.dumps(safe_payload, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def dirty_file(path: str, status: str) -> dict[str, str | bool]:
    return {
        "path": path,
        "status": status,
        "staged": status[0] not in (" ", "?"),
        "unstaged": status[1] != " ",
        "untracked": status == "??",
    }


def assert_cli_text(output: str, payload: dict[str, Any]) -> None:
    for side_name, heading in (
        ("first", "第一工作区未提交状态"),
        ("second", "第二工作区未提交状态"),
    ):
        side = payload[side_name]
        section = output.split(heading + "：", 1)
        if len(section) != 2:
            raise AssertionError(f"CLI 可读输出缺少 {heading}")
        section_text = section[1].split("\n\n", 1)[0]
        dirty_files = side.get("dirty_files", [])
        if side.get("dirty") is not bool(dirty_files):
            raise AssertionError(f"CLI JSON 的 {side_name} dirty 标记与文件列表不一致")
        if not dirty_files:
            if "干净" not in section_text:
                raise AssertionError(f"CLI 可读输出未将 {side_name} 标记为干净")
            continue
        for file in dirty_files:
            expected_line = f"[{file['status']}] {file['path']}"
            if expected_line not in section_text:
                raise AssertionError(f"CLI 可读输出缺少未提交文件：{expected_line}")


def assert_browser_dirty_files(
    page: Any,
    first_path: Path,
    second_path: Path,
    first_dirty_files: list[dict[str, str | bool]],
    second_dirty_files: list[dict[str, str | bool]],
) -> None:
    sections = page.locator("#worktree-commit-compare-result section.worktree-commit-group")
    if sections.count() != 2:
        raise AssertionError("浏览器结果未分别渲染两个工作区分组")
    for index, (worktree_path, expected_files) in enumerate(
        ((first_path, first_dirty_files), (second_path, second_dirty_files))
    ):
        section = sections.nth(index)
        headings = section.locator("h4")
        expected_heading = f"{worktree_path} 的未提交文件（{len(expected_files)}）"
        if headings.count() != 1 or headings.inner_text() != expected_heading:
            raise AssertionError(f"浏览器未正确显示未提交文件标题、数量或路径：{expected_heading}")
        file_items = section.locator("h4 + ul > li")
        if file_items.count() != len(expected_files):
            raise AssertionError(
                f"浏览器未提交文件数量不正确：{worktree_path} "
                f"{file_items.count()}/{len(expected_files)}"
            )
        for file_index, expected_file in enumerate(expected_files):
            item = file_items.nth(file_index)
            if expected_file["untracked"]:
                expected_label = "未跟踪"
            else:
                labels = []
                if expected_file["staged"]:
                    labels.append("已暂存")
                if expected_file["unstaged"]:
                    labels.append("未暂存")
                expected_label = "且有".join(labels) if labels else "未提交"
            status_label = item.locator(".worktree-commit-status-label")
            status_code = item.locator(".worktree-commit-status-code")
            if status_label.count() != 1 or status_label.inner_text() != expected_label:
                raise AssertionError(f"浏览器未正确区分未提交状态：{expected_label}")
            if status_code.count() != 1 or status_code.text_content() != expected_file["status"]:
                raise AssertionError(f"浏览器未保留原始 Git 状态码：{expected_file['status']!r}")
            expected_text = f"{expected_file['path']}"
            if expected_text not in item.inner_text():
                raise AssertionError(f"浏览器未正确显示未提交文件路径：{expected_text}")


def rev_list(repository: Path, first: str, second: str | None = None) -> list[str]:
    arguments = ["rev-list", first]
    if second is not None:
        arguments.append("^" + second)
    output = git(repository, *arguments).decode("ascii")
    return [line for line in output.splitlines() if line]


def expected_unique(repository: Path, first: Path, second: Path) -> tuple[list[str], list[str]]:
    first_head = git_text(first, "rev-parse", "HEAD")
    second_head = git_text(second, "rev-parse", "HEAD")
    return rev_list(repository, first_head, second_head), rev_list(repository, second_head, first_head)


def assert_comparison(
    payload: dict[str, Any],
    repository: Path,
    first_path: Path,
    second_path: Path,
    *,
    has_common_base: bool,
    same_head: bool,
    first_detached: bool,
    second_detached: bool,
    first_dirty_files: list[dict[str, str | bool]],
    second_dirty_files: list[dict[str, str | bool]],
) -> None:
    first_head = git_text(first_path, "rev-parse", "HEAD")
    second_head = git_text(second_path, "rev-parse", "HEAD")
    if payload.get("first", {}).get("path") != str(first_path) or payload.get("second", {}).get("path") != str(second_path):
        raise AssertionError("提交对比响应未保留请求的两个工作区路径")
    if payload.get("first", {}).get("head") != first_head or payload.get("second", {}).get("head") != second_head:
        raise AssertionError("提交对比响应返回了不匹配的 HEAD")
    if payload.get("first", {}).get("detached") is not first_detached or payload.get("second", {}).get("detached") is not second_detached:
        raise AssertionError("提交对比响应的 detached HEAD 标记不正确")
    if payload.get("has_common_base") is not has_common_base or payload.get("same_head") is not same_head:
        raise AssertionError("提交对比响应的共同祖先或相同 HEAD 标记不正确")
    merge_base = git(repository, "merge-base", first_head, second_head, check=False)
    expected_base = merge_base.decode("ascii").strip() if merge_base else ""
    if payload.get("merge_base", "") != expected_base:
        raise AssertionError("提交对比响应的 merge-base 与 git merge-base 不一致")
    first_expected, second_expected = expected_unique(repository, first_path, second_path)
    first_actual = [item.get("hash") for item in payload.get("first_only", [])]
    second_actual = [item.get("hash") for item in payload.get("second_only", [])]
    if first_actual != first_expected or second_actual != second_expected:
        raise AssertionError(
            "独有提交列表与独立 git rev-list 不一致："
            f"first={first_actual!r}/{first_expected!r}, second={second_actual!r}/{second_expected!r}"
        )
    for side_name, path, expected_files in (
        ("first", first_path, first_dirty_files),
        ("second", second_path, second_dirty_files),
    ):
        git_files = parse_porcelain_status(
            git(path, "status", "--porcelain=v1", "-z", "--untracked-files=all")
        )
        if git_files != expected_files:
            raise AssertionError(
                f"{side_name} fixture 状态与独立 git status --porcelain -z 不一致："
                f"{git_files!r}/{expected_files!r}"
            )
        side = payload.get(side_name, {})
        actual_files = side.get("dirty_files", [])
        if actual_files != git_files or side.get("dirty") is not bool(git_files):
            raise AssertionError(
                f"提交对比的 {side_name} 未提交文件与独立 git status 不一致："
                f"{actual_files!r}/{git_files!r}"
            )


def redact_text(value: str, replacements: dict[str, str]) -> str:
    for source, replacement in sorted(replacements.items(), key=lambda item: len(item[0]), reverse=True):
        value = value.replace(source, replacement)
    return value


def redact_browser_page(page: Any, replacements: dict[str, str]) -> None:
    page.evaluate(
        """(replacements) => {
          const replace = value => replacements.reduce(
            (result, [source, replacement]) => result.split(source).join(replacement), value
          );
          const walker = document.createTreeWalker(document.documentElement, NodeFilter.SHOW_TEXT);
          let node;
          while ((node = walker.nextNode())) node.nodeValue = replace(node.nodeValue);
          for (const element of document.querySelectorAll('*')) {
            for (const attribute of Array.from(element.attributes)) {
              element.setAttribute(attribute.name, replace(attribute.value));
            }
          }
        }""",
        [[source, replacement] for source, replacement in replacements.items()],
    )
    serialized_dom = page.locator("html").evaluate("element => element.outerHTML")
    if any(source in serialized_dom for source in replacements):
        raise AssertionError("截图页面脱敏后仍包含临时绝对路径")


def reserve_local_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.bind(("127.0.0.1", 0))
        return int(listener.getsockname()[1])


def wait_for_server(server: subprocess.Popen[bytes], base_url: str, timeout: float = 20) -> None:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if server.poll() is not None:
            raise RuntimeError("Branchdock 网页服务提前退出")
        try:
            with urlopen(base_url + "/", timeout=1) as response:
                if response.status == 200:
                    return
        except (OSError, URLError):
            time.sleep(0.15)
    raise RuntimeError("等待 Branchdock 网页服务超时")


def api_compare(base_url: str, first: Path, second: Path) -> dict[str, Any]:
    query = urlencode({"first": str(first), "second": str(second)})
    with urlopen(base_url + "/api/worktrees/compare-commits?" + query, timeout=10) as response:
        if response.status != 200:
            raise RuntimeError(f"提交对比 API 返回 HTTP {response.status}")
        return json.loads(response.read().decode("utf-8"))


def compare_case(
    binary: Path,
    repository: Path,
    first: Path,
    second: Path,
    *,
    has_common_base: bool,
    same_head: bool,
    first_detached: bool,
    second_detached: bool,
    first_dirty_files: list[dict[str, str | bool]],
    second_dirty_files: list[dict[str, str | bool]],
) -> dict[str, Any]:
    result = run(
        [binary, "worktree", "compare", "--root", repository, "--first", first, "--second", second, "--json"]
    )
    payload = json.loads(result.stdout.decode("utf-8"))
    assert_comparison(
        payload,
        repository,
        first,
        second,
        has_common_base=has_common_base,
        same_head=same_head,
        first_detached=first_detached,
        second_detached=second_detached,
        first_dirty_files=first_dirty_files,
        second_dirty_files=second_dirty_files,
    )
    return payload


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    artifact_dir = root / ARTIFACT_DIRECTORY
    artifact_dir.mkdir(parents=True, exist_ok=True)
    report_path = artifact_dir / "smoke-report.json"
    log_path = artifact_dir / "smoke.log"
    temporary = Path(tempfile.mkdtemp(prefix="branchdock-worktree-commit-compare-", dir=os.environ.get("TMPDIR", "/tmp")))
    paths = {
        "main": temporary / "fixture repo",
        "first": temporary / "first worktree",
        "second": temporary / "second worktree",
        "same": temporary / "same-head detached worktree",
        "unrelated": temporary / "unrelated detached worktree",
    }
    binary = temporary / "branchdock"
    replacements = {str(path.resolve()): f"<临时工作区 {label}>" for label, path in paths.items()}
    replacements[str(temporary.resolve())] = "<临时目录>"
    messages: list[str] = []
    result: dict[str, Any] = {
        "status": "running",
        "checks": [],
        "snapshots_before": {},
        "snapshots_after": {},
        "screenshots": [],
        "comparison_artifacts": [],
        "browser_errors": {"pageerror": [], "console_error": [], "http_5xx": []},
        "log": log_path.relative_to(root).as_posix(),
        "browser_executable_configured": False,
        "browser_launched": False,
        "browser_source": None,
    }
    browser_errors: dict[str, list[str]] = result["browser_errors"]
    server: subprocess.Popen[bytes] | None = None
    browser = None
    before: dict[str, dict[str, str | int]] | None = None
    failure: Exception | None = None

    def report(message: str) -> None:
        safe_message = redact_text(message, replacements)
        messages.append(safe_message)
        print(safe_message, flush=True)

    try:
        for executable in ("go", "git"):
            if shutil.which(executable) is None:
                raise RuntimeError(f"缺少必需命令：{executable}")
        try:
            from playwright.sync_api import Error as PlaywrightError
            from playwright.sync_api import expect, sync_playwright
        except ImportError:
            raise RuntimeError("缺少 Playwright Python 包；脚本不会安装浏览器") from None

        configured_browser = os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH", "").strip()
        result["browser_executable_configured"] = bool(configured_browser)
        if configured_browser and not Path(configured_browser).is_file():
            raise RuntimeError("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH 指向的浏览器可执行文件不存在")

        heads = create_fixture(paths)
        result["fixture_heads"] = heads
        result["checks"].append("created divergent, same-head detached, and unrelated real linked worktrees")
        report("✓ 已建立真实分叉提交、双方未提交改动、相同 HEAD detached worktree 与无共同历史场景。")

        build = run(["go", "build", "-o", binary, "./cmd/branchdock"], cwd=root, timeout=120)
        if build.returncode:
            raise RuntimeError("构建 branchdock 失败：" + build.stderr.decode("utf-8", errors="replace"))
        before = state_snapshot(paths)
        result["snapshots_before"] = before
        result["snapshots_include"] = ["head", "files_sha256", "staged_diff_sha256", "unstaged_diff_sha256", "status_sha256", "index_sha256", "index_mtime_ns"]

        scenarios = [
            {
                "name": "diverged",
                "first": paths["first"],
                "second": paths["second"],
                "has_common_base": True,
                "same_head": False,
                "first_detached": False,
                "second_detached": False,
                "first_dirty_files": [
                    dirty_file("first-staged.txt", "AM"),
                    dirty_file("first-untracked.txt", "??"),
                ],
                "second_dirty_files": [dirty_file("second-b.txt", " M")],
            },
            {
                "name": "same-head-detached",
                "first": paths["first"],
                "second": paths["same"],
                "has_common_base": True,
                "same_head": True,
                "first_detached": False,
                "second_detached": True,
                "first_dirty_files": [
                    dirty_file("first-staged.txt", "AM"),
                    dirty_file("first-untracked.txt", "??"),
                ],
                "second_dirty_files": [dirty_file("same-head-untracked.txt", "??")],
            },
            {
                "name": "no-common-base",
                "first": paths["first"],
                "second": paths["unrelated"],
                "has_common_base": False,
                "same_head": False,
                "first_detached": False,
                "second_detached": True,
                "first_dirty_files": [
                    dirty_file("first-staged.txt", "AM"),
                    dirty_file("first-untracked.txt", "??"),
                ],
                "second_dirty_files": [],
            },
        ]
        for scenario in scenarios:
            cli_payload = compare_case(
                binary,
                paths["main"],
                scenario["first"],
                scenario["second"],
                has_common_base=scenario["has_common_base"],
                same_head=scenario["same_head"],
                first_detached=scenario["first_detached"],
                second_detached=scenario["second_detached"],
                first_dirty_files=scenario["first_dirty_files"],
                second_dirty_files=scenario["second_dirty_files"],
            )
            cli_text_result = run(
                [binary, "worktree", "compare", "--root", paths["main"], "--first", scenario["first"], "--second", scenario["second"]]
            )
            cli_text = cli_text_result.stdout.decode("utf-8", errors="replace")
            assert_cli_text(cli_text, cli_payload)
            cli_json_path = artifact_dir / f"{scenario['name']}-cli.json"
            cli_text_path = artifact_dir / f"{scenario['name']}-cli.txt"
            write_json_artifact(cli_json_path, cli_payload, replacements)
            safe_cli_text = redact_text(cli_text, replacements)
            cli_text_path.write_text(safe_cli_text, encoding="utf-8")
            scenario["cli_artifacts"] = {
                "json": cli_json_path.relative_to(root).as_posix(),
                "text": cli_text_path.relative_to(root).as_posix(),
            }
            scenario["cli"] = cli_payload
            result["comparison_artifacts"].append(
                {"scenario": scenario["name"], **scenario["cli_artifacts"]}
            )
        result["checks"].append("CLI JSON commit hashes and ancestry match independent git rev-list and merge-base")
        report("✓ CLI JSON 的独有提交哈希逐项匹配独立 git rev-list，merge-base 匹配 Git 原生命令。")

        port = reserve_local_port()
        server_log = tempfile.TemporaryFile()
        server = subprocess.Popen(
            [binary, "web", "--root", paths["main"], "--addr", f"127.0.0.1:{port}"],
            stdout=server_log,
            stderr=subprocess.STDOUT,
            env=command_environment(),
        )
        base_url = f"http://127.0.0.1:{port}"
        wait_for_server(server, base_url)
        for scenario_index, scenario in enumerate(scenarios):
            payload = api_compare(base_url, scenario["first"], scenario["second"])
            assert_comparison(
                payload,
                paths["main"],
                scenario["first"],
                scenario["second"],
                has_common_base=scenario["has_common_base"],
                same_head=scenario["same_head"],
                first_detached=scenario["first_detached"],
                second_detached=scenario["second_detached"],
                first_dirty_files=scenario["first_dirty_files"],
                second_dirty_files=scenario["second_dirty_files"],
            )
            if payload != scenario["cli"]:
                raise AssertionError(f"{scenario['name']} 的 API JSON 与 CLI JSON 不一致")
            api_json_path = artifact_dir / f"{scenario['name']}-api.json"
            write_json_artifact(api_json_path, payload, replacements)
            scenario["cli_artifacts"]["api_json"] = api_json_path.relative_to(root).as_posix()
            result["comparison_artifacts"][scenario_index]["api_json"] = api_json_path.relative_to(root).as_posix()
            scenario["api"] = payload
        result["checks"].append("HTTP API matches CLI JSON for divergent, same-head, and unrelated histories")
        report("✓ HTTP API 对分叉、相同 HEAD 与无共同祖先场景均与 CLI JSON 一致。")

        browser_path = configured_browser or None
        with sync_playwright() as playwright:
            try:
                launch_options: dict[str, Any] = {"headless": True}
                if browser_path:
                    launch_options["executable_path"] = browser_path
                browser = playwright.chromium.launch(**launch_options)
                result["browser_launched"] = True
                result["browser_source"] = "configured executable" if configured_browser else "Playwright Chromium"
            except PlaywrightError as error:
                if "Executable doesn't exist" in str(error):
                    raise RuntimeError(
                        "未找到已安装的 Playwright Chromium；可设置 PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH 指定现有浏览器，脚本不会安装浏览器"
                    ) from None
                raise RuntimeError("Playwright Chromium 启动失败") from error

            context = browser.new_context(viewport={"width": 1440, "height": 1100}, device_scale_factor=1)
            page = context.new_page()
            page.on("pageerror", lambda error: browser_errors["pageerror"].append(str(error)))
            page.on(
                "console",
                lambda message: browser_errors["console_error"].append(message.text)
                if message.type == "error"
                else None,
            )
            page.on(
                "response",
                lambda response: browser_errors["http_5xx"].append(
                    f"HTTP {response.status} {response.url.split('?', 1)[0]}"
                )
                if response.status >= 500
                else None,
            )

            def load_comparison_form() -> None:
                page.goto(base_url + "/", wait_until="domcontentloaded")
                expect(page.locator("#worktree-commit-compare-status")).to_contain_text("已读取", timeout=15000)

            for scenario in scenarios:
                load_comparison_form()
                page.locator("#worktree-commit-first").select_option(str(scenario["first"]))
                page.locator("#worktree-commit-second").select_option(str(scenario["second"]))
                page.locator("#worktree-commit-compare-button").click()
                expect(page.locator("#worktree-commit-compare-status")).to_have_text("比较完成。", timeout=15000)
                result_text = page.locator("#worktree-commit-compare-result").inner_text()
                if scenario["has_common_base"] and "共同祖先：" not in result_text:
                    raise AssertionError(f"浏览器没有显示 {scenario['name']} 的共同祖先")
                if scenario["same_head"] and "HEAD 完全相同" not in result_text:
                    raise AssertionError("浏览器没有显示相同 HEAD 提示")
                if not scenario["has_common_base"] and "没有共同祖先" not in result_text:
                    raise AssertionError("浏览器没有显示无共同祖先提示")
                assert_browser_dirty_files(
                    page,
                    scenario["first"],
                    scenario["second"],
                    scenario["first_dirty_files"],
                    scenario["second_dirty_files"],
                )
                for commit in scenario["cli"]["first_only"] + scenario["cli"]["second_only"]:
                    if commit["subject"] not in result_text:
                        raise AssertionError(f"浏览器结果遗漏独有提交：{commit['subject']}")
                redact_browser_page(page, replacements)
                screenshot = artifact_dir / f"{scenario['name']}.png"
                page.locator("#worktree-commit-compare-result").screenshot(path=str(screenshot), animations="disabled")
                result["screenshots"].append(screenshot.relative_to(root).as_posix())
            if browser_errors["pageerror"]:
                raise AssertionError("浏览器页面 JavaScript 报错：" + "; ".join(browser_errors["pageerror"]))
            if browser_errors["console_error"]:
                raise AssertionError("浏览器控制台错误：" + "; ".join(browser_errors["console_error"]))
            if browser_errors["http_5xx"]:
                raise AssertionError("网页服务返回 5xx：" + "; ".join(browser_errors["http_5xx"]))
            result["checks"].append("browser form renders all comparison outcomes without JavaScript, console, or server errors")
            browser.close()
            browser = None

        report("✓ 浏览器表单覆盖共同历史、相同 HEAD、游离 HEAD 与无共同祖先状态；截图已脱敏。")
    except Exception as error:
        failure = error
    finally:
        if browser is not None:
            try:
                browser.close()
            except Exception:
                pass
        if server is not None:
            server.terminate()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait(timeout=5)
        if before is not None:
            try:
                after = state_snapshot(paths)
                result["snapshots_after"] = after
                if before != after:
                    changed = [label for label in before if before[label] != after[label]]
                    raise AssertionError("CLI/API/浏览器比较改变了工作区状态：" + ", ".join(changed))
                result["read_only_verified"] = True
                result["checks"].append("all worktree HEADs, files, status, staged/unstaged diffs, and indexes unchanged")
            except Exception as error:
                result["read_only_verified"] = False
                if failure is None:
                    failure = error
        result["status"] = "failed" if failure else "passed"
        if failure is not None:
            safe_failure = redact_text(str(failure), replacements)
            result["error"] = safe_failure
            report("失败：" + safe_failure)
        else:
            report("✓ 比较前后所有工作区 HEAD、文件内容、暂存/未暂存状态、index 内容与 mtime 均保持不变。")
            report("通过")
        for screenshot in result["screenshots"]:
            report(f"截图已保存：{screenshot}")
        report(f"报告已保存：{ARTIFACT_DIRECTORY.as_posix()}/smoke-report.json")
        report(f"运行日志已保存：{ARTIFACT_DIRECTORY.as_posix()}/smoke.log")
        result["messages"] = messages
        safe_result = redact_value(result, replacements)
        report_path.write_text(json.dumps(safe_result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        log_path.write_text("\n".join(messages) + "\n", encoding="utf-8")
        shutil.rmtree(temporary, ignore_errors=True)

    return 1 if failure else 0


if __name__ == "__main__":
    sys.exit(main())
