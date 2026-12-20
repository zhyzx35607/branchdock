#!/usr/bin/env python3
"""通过真实 worktree 和浏览器检查未提交文件差异，并验证仓库保持只读。"""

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
from urllib.parse import parse_qs, urlparse
from urllib.request import urlopen


BRANCH_A = "smoke/file-diff-a"
BRANCH_B = "smoke/file-diff-b"
SHARED_FILE = "shared.txt"
UNTRACKED_TEXT = "a-notes.txt"
UNTRACKED_BINARY = "z-image.bin"
SECOND_WORKTREE_FILE = "b-only.txt"
SECOND_UNTRACKED_FILE = "b-notes.txt"
DELETED_FILE = "removed.txt"
CHINESE_UNTRACKED_FILE = "中文说明.txt"
FIXTURE_AUTHOR = "Branchdock Worktree File Diff Smoke"
FIXTURE_EMAIL = "branchdock-file-diff@example.invalid"
ARTIFACT_DIRECTORY = Path("artifacts/worktree-file-diff")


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
    environment: dict[str, str] | None = None,
    timeout: float = 30,
    check: bool = True,
) -> subprocess.CompletedProcess[bytes]:
    result = subprocess.run(
        [str(argument) for argument in arguments],
        cwd=cwd,
        env=environment or command_environment(),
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


def git(repository: Path, *arguments: str) -> bytes:
    return run(["git", "--no-optional-locks", "-C", repository, *arguments]).stdout


def git_text(repository: Path, *arguments: str) -> str:
    return git(repository, *arguments).decode("utf-8", errors="replace").strip()


def create_fixture(repository: Path, worktree_a: Path, worktree_b: Path) -> None:
    run(["git", "init", "--quiet", "--initial-branch=main", repository])
    for key, value in (
        ("user.name", FIXTURE_AUTHOR),
        ("user.email", FIXTURE_EMAIL),
        ("core.hooksPath", os.devnull),
        ("core.autocrlf", "false"),
        ("commit.gpgsign", "false"),
    ):
        git(repository, "config", key, value)

    (repository / SHARED_FILE).write_text("baseline shared content\n", encoding="utf-8")
    (repository / SECOND_WORKTREE_FILE).write_text("baseline context content\n", encoding="utf-8")
    (repository / DELETED_FILE).write_text("This tracked file is removed in worktree A.\n", encoding="utf-8")
    git(repository, "add", "--", SHARED_FILE, SECOND_WORKTREE_FILE, DELETED_FILE)
    run(["git", "-C", repository, "commit", "--quiet", "-m", "建立文件差异冒烟测试基础提交"])

    for branch, path in ((BRANCH_A, worktree_a), (BRANCH_B, worktree_b)):
        run(["git", "-C", repository, "worktree", "add", "--quiet", "-b", branch, path, "HEAD"])

    (worktree_a / SHARED_FILE).write_text("A staged version\n", encoding="utf-8")
    git(worktree_a, "add", "--", SHARED_FILE)
    (worktree_a / SHARED_FILE).write_text("A unstaged version\n", encoding="utf-8")
    (worktree_a / DELETED_FILE).unlink()
    (worktree_a / UNTRACKED_TEXT).write_text("A untracked text content\n", encoding="utf-8")
    (worktree_a / UNTRACKED_BINARY).write_bytes(b"\x00\x01\x02binary fixture\xff\n")
    (worktree_a / CHINESE_UNTRACKED_FILE).write_text("中文文件名差异内容。\n", encoding="utf-8")

    (worktree_b / SHARED_FILE).write_text("B-only worktree content\n", encoding="utf-8")
    (worktree_b / SECOND_WORKTREE_FILE).write_text("B-only context change\n", encoding="utf-8")
    (worktree_b / SECOND_UNTRACKED_FILE).write_text("B untracked context\n", encoding="utf-8")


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
                digest.update(b"symlink\0")
                digest.update(os.fsencode(os.readlink(path)))
            elif path.is_file():
                digest.update(b"file\0")
                file_hash = hashlib.sha256()
                with path.open("rb") as file:
                    for chunk in iter(lambda: file.read(1024 * 1024), b""):
                        file_hash.update(chunk)
                digest.update(file_hash.digest())
            elif path.is_dir():
                digest.update(b"directory\0")
            else:
                digest.update(b"other\0")
    return digest.hexdigest()


def repository_state(repository: Path) -> dict[str, str | int]:
    index_value = Path(git_text(repository, "rev-parse", "--git-path", "index"))
    index_path = index_value if index_value.is_absolute() else repository / index_value
    index_metadata = index_path.stat()
    index_hash = hashlib.sha256(index_path.read_bytes()).hexdigest()
    return {
        "files_sha256": content_digest(repository),
        "head": git_text(repository, "rev-parse", "HEAD"),
        "staged_diff_sha256": hashlib.sha256(git(repository, "diff", "--cached", "--binary")).hexdigest(),
        "unstaged_diff_sha256": hashlib.sha256(git(repository, "diff", "--binary")).hexdigest(),
        "status_sha256": hashlib.sha256(
            git(repository, "status", "--porcelain=v1", "-z", "--untracked-files=all")
        ).hexdigest(),
        "index_sha256": index_hash,
        "index_mtime_ns": index_metadata.st_mtime_ns,
    }


def state_snapshot(worktrees: dict[str, Path]) -> dict[str, dict[str, str | int]]:
    return {label: repository_state(path) for label, path in worktrees.items()}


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
    for source in replacements:
        if source in serialized_dom:
            raise AssertionError("截图页面脱敏后仍包含临时绝对路径")


def reserve_local_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.bind(("127.0.0.1", 0))
        return int(listener.getsockname()[1])


def wait_for_server(server: subprocess.Popen[bytes], base_url: str, timeout: float = 15) -> None:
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


def assert_file_statuses(files: list[dict[str, Any]], label: str) -> dict[str, dict[str, Any]]:
    by_path = {item.get("path", ""): item for item in files}
    if len(by_path) != len(files):
        raise AssertionError(f"{label} 的文件状态包含重复路径")
    return by_path


def assert_worktree_file_list(payload: dict[str, Any], label: str) -> dict[str, dict[str, Any]]:
    files = payload.get("files")
    if not isinstance(files, list):
        raise AssertionError(f"{label} 文件列表 API 没有返回 files 数组")
    return assert_file_statuses(files, label)


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    artifact_dir = root / ARTIFACT_DIRECTORY
    artifact_dir.mkdir(parents=True, exist_ok=True)
    report_path = artifact_dir / "smoke-report.json"
    log_path = artifact_dir / "smoke.log"
    temporary = Path(tempfile.mkdtemp(prefix="branchdock-worktree-file-diff-", dir=os.environ.get("TMPDIR", "/tmp")))
    repository = temporary / "fixture repo"
    worktree_a = temporary / "linked worktree A"
    worktree_b = temporary / "linked worktree B"
    binary = temporary / "branchdock"
    worktrees = {"main": repository, "worktree_a": worktree_a, "worktree_b": worktree_b}
    replacements = {
        str(repository.resolve()): "<临时主工作区>",
        str(worktree_a.resolve()): "<临时工作区 A>",
        str(worktree_b.resolve()): "<临时工作区 B>",
        str(temporary.resolve()): "<临时目录>",
    }
    messages: list[str] = []
    result: dict[str, Any] = {
        "status": "running",
        "checks": [],
        "snapshots_before": {},
        "snapshots_after": {},
        "screenshots": [],
        "log": log_path.relative_to(root).as_posix(),
        "browser_executable_configured": False,
        "browser_launched": False,
        "browser_source": None,
    }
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

        repository.mkdir(parents=True)
        create_fixture(repository, worktree_a, worktree_b)
        result["checks"].append("created two real linked worktrees")
        report("✓ 已建立含暂存、未暂存、删除、中文名称及未跟踪文本与二进制改动的两个真实 linked worktree。")

        build = run(["go", "build", "-o", binary, "./cmd/branchdock"], cwd=root, timeout=120)
        if build.returncode:
            raise RuntimeError("构建 branchdock 失败：" + build.stderr.decode("utf-8", errors="replace"))

        before = state_snapshot(worktrees)
        result["snapshots_before"] = before
        cli_diff_result = run(
            [
                binary,
                "worktree",
                "diff-file",
                "--root",
                repository,
                "--path",
                worktree_a,
                "--file",
                DELETED_FILE,
                "--area",
                "unstaged",
                "--json",
            ]
        )
        cli_diff = json.loads(cli_diff_result.stdout.decode("utf-8"))
        if (
            cli_diff.get("path") != DELETED_FILE
            or cli_diff.get("area") != "unstaged"
            or not cli_diff.get("deleted")
            or cli_diff.get("binary")
            or "-This tracked file is removed in worktree A." not in cli_diff.get("diff", "")
        ):
            raise AssertionError("worktree diff-file CLI 未返回预期的跟踪文件删除差异")
        result["checks"].append("formal worktree diff-file CLI reports the tracked deletion")

        cli_shared_diffs: dict[str, dict[str, Any]] = {}
        for area in ("staged", "unstaged"):
            cli_shared_result = run(
                [
                    binary,
                    "worktree",
                    "diff-file",
                    "--root",
                    repository,
                    "--path",
                    worktree_a,
                    "--file",
                    SHARED_FILE,
                    "--area",
                    area,
                    "--json",
                ]
            )
            cli_shared_diff = json.loads(cli_shared_result.stdout.decode("utf-8"))
            if (
                cli_shared_diff.get("path") != SHARED_FILE
                or cli_shared_diff.get("area") != area
                or cli_shared_diff.get("status") != "M"
                or cli_shared_diff.get("binary")
            ):
                raise AssertionError(f"worktree diff-file CLI 未返回 shared.txt 的 {area} 差异")
            cli_shared_diffs[area] = cli_shared_diff

        staged_cli_text = cli_shared_diffs["staged"].get("diff", "")
        unstaged_cli_text = cli_shared_diffs["unstaged"].get("diff", "")
        if "+A staged version" not in staged_cli_text or "A unstaged version" in staged_cli_text:
            raise AssertionError("worktree diff-file CLI staged 区域混入了 unstaged 文件内容")
        if (
            "-A staged version" not in unstaged_cli_text
            or "+A unstaged version" not in unstaged_cli_text
            or "+A staged version" in unstaged_cli_text
        ):
            raise AssertionError("worktree diff-file CLI unstaged 区域未单独显示暂存后的工作区变化")
        result["checks"].append("formal worktree diff-file CLI separates staged and unstaged changes to shared.txt")

        port = reserve_local_port()
        server_log = tempfile.TemporaryFile()
        server = subprocess.Popen(
            [binary, "web", "--root", repository, "--addr", f"127.0.0.1:{port}"],
            stdout=server_log,
            stderr=subprocess.STDOUT,
            env=command_environment(),
        )
        base_url = f"http://127.0.0.1:{port}"
        wait_for_server(server, base_url)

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
                        "未找到已安装的 Playwright Chromium；可设置 "
                        "PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH 指定现有浏览器，脚本不会安装浏览器"
                    ) from None
                raise RuntimeError("Playwright Chromium 启动失败") from error

            context = browser.new_context(viewport={"width": 1440, "height": 1100}, device_scale_factor=1)
            page = context.new_page()
            page_errors: list[str] = []
            console_errors: list[str] = []
            server_errors: list[str] = []
            page.on("pageerror", lambda error: page_errors.append(str(error)))
            page.on(
                "console",
                lambda message: console_errors.append(message.text) if message.type == "error" else None,
            )
            page.on(
                "response",
                lambda response: server_errors.append(str(response.status)) if response.status >= 500 else None,
            )
            response = page.goto(base_url + "/", wait_until="domcontentloaded", timeout=20000)
            if response is None or response.status != 200:
                raise RuntimeError("工作区概览首页加载失败")

            overview_status = page.locator("#worktree-overview-status")
            expect(overview_status).to_have_text("共 3 个工作区。", timeout=20000)
            overview_rows = page.locator("#worktree-overview-rows tr")
            expect(overview_rows).to_have_count(3)
            result["checks"].append("overview lists main worktree and both linked worktrees")

            def open_worktree(branch: str, workspace_path: Path) -> dict[str, Any]:
                matching_rows = [
                    candidate
                    for candidate in overview_rows.all()
                    if candidate.locator("td").nth(1).inner_text().strip() == branch
                ]
                if len(matching_rows) != 1:
                    raise AssertionError(f"概览中找到 {len(matching_rows)} 个分支为 {branch} 的工作区")
                row = matching_rows[0]
                with page.expect_response(
                    lambda item: "/api/worktrees/files?" in item.url
                    and parse_qs(urlparse(item.url).query).get("path") == [str(workspace_path)]
                ) as files_response_info:
                    row.get_by_role("button", name="查看未提交文件").click()
                files_response = files_response_info.value
                if files_response.status != 200:
                    raise RuntimeError("工作区文件列表 API 请求失败")
                payload = files_response.json()
                expect(page.locator("#worktree-files-panel")).to_be_visible()
                expect(page.locator("#worktree-files-status")).to_contain_text("已读取", timeout=15000)
                return payload

            def open_file_diff(area: str, file_path: str, workspace_path: Path) -> tuple[dict[str, Any], Any]:
                group_index = {"staged": 0, "unstaged": 1, "untracked": 2}[area]
                group = page.locator("#worktree-files-list .worktree-files-group").nth(group_index)
                details = group.locator("details").filter(has_text=file_path)
                expect(details).to_have_count(1)
                with page.expect_response(
                    lambda item: "/api/worktrees/file-diff?" in item.url
                    and parse_qs(urlparse(item.url).query).get("path") == [str(workspace_path)]
                    and parse_qs(urlparse(item.url).query).get("file") == [file_path]
                    and parse_qs(urlparse(item.url).query).get("area") == [area]
                ) as diff_response_info:
                    details.locator("summary").click()
                diff_response = diff_response_info.value
                if diff_response.status != 200:
                    raise RuntimeError(f"{area} 文件差异 API 请求失败")
                payload = diff_response.json()
                expect(details.locator(".worktree-file-detail")).to_contain_text("文件路径：", timeout=15000)
                return payload, details.locator(".worktree-file-detail")

            payload_a = open_worktree(BRANCH_A, worktree_a)
            files_a = assert_worktree_file_list(payload_a, "工作区 A")
            if len(files_a) != 5:
                raise AssertionError(f"工作区 A 返回 {len(files_a)} 个状态条目，预期 5 个")
            shared_a = files_a.get(SHARED_FILE, {})
            if not shared_a.get("staged") or not shared_a.get("unstaged") or shared_a.get("untracked"):
                raise AssertionError("工作区 A 的 shared.txt 未同时标记为 staged 和 unstaged")
            for path in (UNTRACKED_TEXT, UNTRACKED_BINARY):
                if not files_a.get(path, {}).get("untracked"):
                    raise AssertionError(f"工作区 A 文件列表缺少未跟踪文件：{path}")
            if not files_a.get(CHINESE_UNTRACKED_FILE, {}).get("untracked"):
                raise AssertionError(f"工作区 A 文件列表缺少中文名称的未跟踪文件：{CHINESE_UNTRACKED_FILE}")
            if not files_a.get(DELETED_FILE, {}).get("unstaged"):
                raise AssertionError(f"工作区 A 文件列表缺少已删除跟踪文件：{DELETED_FILE}")
            expect(page.locator("#worktree-files-list .worktree-files-group").nth(0).locator("h3")).to_have_text(
                "已暂存（staged）（1）"
            )
            expect(page.locator("#worktree-files-list .worktree-files-group").nth(1).locator("h3")).to_have_text(
                "未暂存（unstaged）（2）"
            )
            expect(page.locator("#worktree-files-list .worktree-files-group").nth(2).locator("h3")).to_have_text(
                "未跟踪（untracked）（3）"
            )

            deleted, deleted_detail = open_file_diff("unstaged", DELETED_FILE, worktree_a)
            if (
                not deleted.get("deleted")
                or deleted.get("binary")
                or "-This tracked file is removed in worktree A." not in deleted.get("diff", "")
            ):
                raise AssertionError("已删除跟踪文件的网页差异没有显示被删除内容")
            if deleted.get("diff") != cli_diff.get("diff"):
                raise AssertionError("网页 API 与 worktree diff-file CLI 的删除差异不一致")
            expect(deleted_detail).to_contain_text("-This tracked file is removed in worktree A.")
            patch_artifact = artifact_dir / "deleted-tracked-file.patch"
            safe_patch = redact_text(deleted["diff"], replacements)
            if any(source in safe_patch for source in replacements):
                raise AssertionError("删除文件补丁脱敏后仍包含临时绝对路径")
            patch_artifact.write_text(safe_patch.rstrip() + "\n", encoding="utf-8")
            result.setdefault("patch_artifacts", []).append(patch_artifact.relative_to(root).as_posix())

            staged, staged_detail = open_file_diff("staged", SHARED_FILE, worktree_a)
            if staged.get("binary") or "+A staged version" not in staged.get("diff", ""):
                raise AssertionError("staged 差异未显示预期的暂存文本内容")
            if staged.get("diff") != cli_shared_diffs["staged"].get("diff"):
                raise AssertionError("staged 网页 API 与 worktree diff-file CLI 的差异不一致")
            expect(staged_detail).to_contain_text("+A staged version")

            unstaged, unstaged_detail = open_file_diff("unstaged", SHARED_FILE, worktree_a)
            if unstaged.get("binary") or "-A staged version" not in unstaged.get("diff", "") or "+A unstaged version" not in unstaged.get("diff", ""):
                raise AssertionError("unstaged 差异未显示从暂存版本到工作区版本的变化")
            if unstaged.get("diff") != cli_shared_diffs["unstaged"].get("diff"):
                raise AssertionError("unstaged 网页 API 与 worktree diff-file CLI 的差异不一致")
            expect(unstaged_detail).to_contain_text("-A staged version")
            expect(unstaged_detail).to_contain_text("+A unstaged version")

            untracked, untracked_detail = open_file_diff("untracked", UNTRACKED_TEXT, worktree_a)
            if untracked.get("binary") or "+A untracked text content" not in untracked.get("diff", ""):
                raise AssertionError("未跟踪文本差异未显示预期内容")
            expect(untracked_detail).to_contain_text("+A untracked text content")

            binary_diff, binary_detail = open_file_diff("untracked", UNTRACKED_BINARY, worktree_a)
            if not binary_diff.get("binary"):
                raise AssertionError("未跟踪二进制文件没有标记 binary")
            expect(binary_detail).to_contain_text("这是二进制文件，没有可显示的文本差异。")

            chinese_diff, chinese_detail = open_file_diff("untracked", CHINESE_UNTRACKED_FILE, worktree_a)
            if chinese_diff.get("binary") or chinese_diff.get("path") != CHINESE_UNTRACKED_FILE or "+中文文件名差异内容。" not in chinese_diff.get("diff", ""):
                raise AssertionError("中文文件名的未跟踪差异未正确往返显示")
            expect(chinese_detail).to_contain_text(f"文件路径：{CHINESE_UNTRACKED_FILE}")

            redact_browser_page(page, replacements)
            screenshot_a = artifact_dir / "worktree-a-file-diff.png"
            page.locator("#worktree-files-panel").screenshot(path=str(screenshot_a), animations="disabled")
            result["screenshots"].append(screenshot_a.relative_to(root).as_posix())
            result["checks"].append("staged, unstaged, deleted, Chinese-named, untracked text and binary diffs render correctly")

            page.locator("#worktree-files-back").click()
            expect(page.locator("#worktree-files-panel")).to_be_hidden()
            expect(overview_status).to_have_text("已返回工作区列表。")

            payload_b = open_worktree(BRANCH_B, worktree_b)
            files_b = assert_worktree_file_list(payload_b, "工作区 B")
            if len(files_b) != 3:
                raise AssertionError(f"工作区 B 返回 {len(files_b)} 个状态条目，预期 3 个")
            shared_b = files_b.get(SHARED_FILE, {})
            if shared_b.get("staged") or not shared_b.get("unstaged") or shared_b.get("untracked"):
                raise AssertionError("工作区 B 的 shared.txt 状态错误或混入了工作区 A 的状态")
            if not files_b.get(SECOND_UNTRACKED_FILE, {}).get("untracked"):
                raise AssertionError("工作区 B 文件列表缺少自身的未跟踪文件")
            if UNTRACKED_TEXT in files_b or UNTRACKED_BINARY in files_b:
                raise AssertionError("工作区 B 文件列表泄漏了工作区 A 的未跟踪文件")

            second_diff, second_detail = open_file_diff("unstaged", SHARED_FILE, worktree_b)
            if second_diff.get("binary") or "+B-only worktree content" not in second_diff.get("diff", ""):
                raise AssertionError("工作区 B 的 shared.txt 差异没有使用工作区 B 的文件上下文")
            if "A staged version" in second_diff.get("diff", "") or "A unstaged version" in second_diff.get("diff", ""):
                raise AssertionError("工作区 B 的差异混入了工作区 A 的内容")
            expect(second_detail).to_contain_text("+B-only worktree content")

            worktree_b_text, worktree_b_detail = open_file_diff("unstaged", SECOND_WORKTREE_FILE, worktree_b)
            if "+B-only context change" not in worktree_b_text.get("diff", ""):
                raise AssertionError("工作区 B 的专属文件差异内容不匹配")
            expect(worktree_b_detail).to_contain_text("+B-only context change")

            redact_browser_page(page, replacements)
            screenshot_b = artifact_dir / "worktree-b-file-diff.png"
            page.locator("#worktree-files-panel").screenshot(path=str(screenshot_b), animations="disabled")
            result["screenshots"].append(screenshot_b.relative_to(root).as_posix())
            result["checks"].append("second worktree list and diff use only its own file context")

            page.locator("#worktree-files-back").click()
            expect(page.locator("#worktree-files-panel")).to_be_hidden()

            payload_main = open_worktree("main", repository)
            files_main = assert_worktree_file_list(payload_main, "主工作区")
            if files_main:
                raise AssertionError(f"干净主工作区返回了 {len(files_main)} 个文件状态条目，预期为 0")
            expect(page.locator("#worktree-files-status")).to_contain_text("已读取 0 个状态条目")
            clean_groups = page.locator("#worktree-files-list .worktree-files-group h3")
            expect(clean_groups).to_have_count(3)
            expect(clean_groups.nth(0)).to_have_text("已暂存（staged）（0）")
            expect(clean_groups.nth(1)).to_have_text("未暂存（unstaged）（0）")
            expect(clean_groups.nth(2)).to_have_text("未跟踪（untracked）（0）")
            redact_browser_page(page, replacements)
            screenshot_clean = artifact_dir / "clean-main-worktree.png"
            page.locator("#worktree-files-panel").screenshot(path=str(screenshot_clean), animations="disabled")
            result["screenshots"].append(screenshot_clean.relative_to(root).as_posix())
            result["checks"].append("clean main worktree lists no changed files")
            page.locator("#worktree-files-back").click()
            expect(page.locator("#worktree-files-panel")).to_be_hidden()
            if page_errors:
                raise AssertionError("浏览器页面 JavaScript 报错：" + "; ".join(page_errors))
            if console_errors:
                raise AssertionError("浏览器控制台错误：" + "; ".join(console_errors))
            if server_errors:
                raise AssertionError("网页服务返回 5xx：" + "; ".join(server_errors))
            result["checks"].append("browser completed without JavaScript, console, or server errors")
            browser.close()
            browser = None

        report("✓ 浏览器验证两个关联工作区、主工作区空状态、逐文件差异、返回操作和独立上下文。")
        report("✓ 截图页面已脱敏，浏览器未安装任何软件包或浏览器。")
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
                after = state_snapshot(worktrees)
                result["snapshots_after"] = after
                if before != after:
                    changed = [label for label in before if before[label] != after[label]]
                    raise AssertionError("浏览器操作改变了工作区状态：" + ", ".join(changed))
                result["read_only_verified"] = True
                result["checks"].append("HEAD, file hashes, index, staged/unstaged diffs, and status unchanged")
            except Exception as error:
                result["read_only_verified"] = False
                if failure is None:
                    failure = error
        result["status"] = "failed" if failure else "passed"
        result["messages"] = messages
        if failure is not None:
            safe_failure = redact_text(str(failure), replacements)
            result["error"] = safe_failure
            report("失败：" + safe_failure)
        else:
            report("✓ 浏览器操作前后所有工作区文件、HEAD、索引、差异和状态摘要均保持不变。")
            report("通过")
        report(f"报告已保存：{ARTIFACT_DIRECTORY.as_posix()}/smoke-report.json")
        for screenshot in result["screenshots"]:
            report(f"截图已保存：{screenshot}")
        result["messages"] = messages
        report(f"运行日志已保存：{ARTIFACT_DIRECTORY.as_posix()}/smoke.log")
        report_path.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        log_path.write_text("\n".join(messages) + "\n", encoding="utf-8")
        shutil.rmtree(temporary, ignore_errors=True)

    if failure:
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
