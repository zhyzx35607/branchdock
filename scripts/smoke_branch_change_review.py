#!/usr/bin/env python3
"""Exercise CLI and browser branch-diff review against a disposable Git fixture."""

from __future__ import annotations

import hashlib
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import traceback
from pathlib import Path
from typing import Any
from urllib.error import URLError
from urllib.parse import parse_qs, urlparse
from urllib.request import urlopen


AUTHOR = "Branchdock Branch Review Smoke"
EMAIL = "branchdock-branch-review@example.invalid"
FIXTURE_BRANCH = "feature"
UNICODE_FILE = "说明/审阅说明.txt"
BINARY_FILE = "assets/sample.bin"
DEFAULT_BROWSER = "/root/.cache/ms-playwright/chromium-1259/chrome-linux64/chrome"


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
            "GIT_AUTHOR_NAME": AUTHOR,
            "GIT_AUTHOR_EMAIL": EMAIL,
            "GIT_COMMITTER_NAME": AUTHOR,
            "GIT_COMMITTER_EMAIL": EMAIL,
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
    command = [str(argument) for argument in arguments]
    result = subprocess.run(
        command,
        cwd=cwd,
        env=command_environment(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        timeout=timeout,
        check=False,
    )
    if check and result.returncode != 0:
        raise RuntimeError(
            f"命令退出码 {result.returncode}：{' '.join(command)}\n"
            f"stdout:\n{result.stdout.decode('utf-8', errors='replace')}\n"
            f"stderr:\n{result.stderr.decode('utf-8', errors='replace')}"
        )
    return result


def git(repository: Path, *arguments: str, check: bool = True) -> bytes:
    return run(["git", "-C", repository, *arguments], check=check).stdout


def git_text(repository: Path, *arguments: str) -> str:
    return git(repository, *arguments).decode("utf-8", errors="replace").strip()


def commit(repository: Path, message: str, paths: list[str] | None = None) -> str:
    add_args = ["add", "--all"] if paths is None else ["add", "--", *paths]
    git(repository, *add_args)
    run(["git", "-C", repository, "commit", "--quiet", "-m", message])
    return git_text(repository, "rev-parse", "HEAD")


def create_fixture(repository: Path) -> dict[str, str]:
    repository.mkdir(parents=True)
    initialized = run(
        ["git", "-C", repository, "init", "--quiet", "--initial-branch=main"], check=False
    )
    if initialized.returncode != 0:
        run(["git", "-C", repository, "init", "--quiet"])
        git(repository, "branch", "-M", "main")
    for key, value in (
        ("user.name", AUTHOR),
        ("user.email", EMAIL),
        ("core.hooksPath", os.devnull),
        ("core.autocrlf", "false"),
        ("commit.gpgsign", "false"),
    ):
        git(repository, "config", key, value)

    (repository / "shared.txt").write_text("base shared line\n", encoding="utf-8")
    (repository / "obsolete.txt").write_text("remove from feature\n", encoding="utf-8")
    (repository / "dirty-staged.txt").write_text("staged base\n", encoding="utf-8")
    (repository / "dirty-unstaged.txt").write_text("unstaged base\n", encoding="utf-8")
    merge_base = commit(repository, "base: common ancestor")

    git(repository, "switch", "--quiet", "--create", "main-followup")
    (repository / "shared.txt").write_text("main shared line\n", encoding="utf-8")
    (repository / "main-only.txt").write_text("main side change\n", encoding="utf-8")
    main_commit = commit(repository, "main: independent update")
    git(repository, "branch", "-M", "main")

    git(repository, "switch", "--quiet", "--create", FIXTURE_BRANCH, merge_base)
    (repository / "shared.txt").write_text("feature shared line\n", encoding="utf-8")
    feature_update = commit(repository, "feature: update shared file")
    unicode_path = repository / UNICODE_FILE
    unicode_path.parent.mkdir(parents=True)
    unicode_path.write_text("分支变更审阅冒烟测试\n中文文件内容\n", encoding="utf-8")
    binary_path = repository / BINARY_FILE
    binary_path.parent.mkdir(parents=True)
    binary_path.write_bytes(b"\x00\x01\x02binary fixture\xff\x00\n")
    feature_add = commit(repository, "feature: add Unicode and binary files")
    git(repository, "rm", "--quiet", "--", "obsolete.txt")
    feature_delete = commit(repository, "feature: delete obsolete file")

    git(repository, "switch", "--quiet", "main")
    (repository / "dirty-staged.txt").write_text("staged local edit\n", encoding="utf-8")
    git(repository, "add", "--", "dirty-staged.txt")
    (repository / "dirty-unstaged.txt").write_text("unstaged local edit\n", encoding="utf-8")
    (repository / "untracked-local.txt").write_text("untracked local edit\n", encoding="utf-8")

    return {
        "merge_base": merge_base,
        "main_commit": main_commit,
        "feature_update": feature_update,
        "feature_add": feature_add,
        "feature_delete": feature_delete,
    }


def tree_digest(repository: Path) -> str:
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
            digest.update(relative + b"\0" + f"{metadata.st_mode}\0".encode("ascii"))
            if path.is_symlink():
                digest.update(b"symlink\0" + os.fsencode(os.readlink(path)))
            elif path.is_file():
                digest.update(b"file\0")
                with path.open("rb") as source:
                    for block in iter(lambda: source.read(1024 * 1024), b""):
                        digest.update(block)
            elif path.is_dir():
                digest.update(b"directory\0")
            else:
                digest.update(b"other\0")
    return digest.hexdigest()


def state_snapshot(repository: Path) -> dict[str, Any]:
    index_path = Path(git_text(repository, "rev-parse", "--git-path", "index"))
    if not index_path.is_absolute():
        index_path = repository / index_path
    index_metadata = index_path.stat()
    refs = git(repository, "for-each-ref", "--format=%(refname) %(objectname)")
    status = git(repository, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all")
    return {
        "files_sha256": tree_digest(repository),
        "head": git_text(repository, "rev-parse", "HEAD"),
        "symbolic_head": git_text(repository, "symbolic-ref", "--short", "HEAD"),
        "refs_sha256": hashlib.sha256(refs).hexdigest(),
        "status_sha256": hashlib.sha256(status).hexdigest(),
        "status": status.decode("utf-8", errors="replace").replace("\0", "\\0"),
        "staged_diff_sha256": hashlib.sha256(git(repository, "diff", "--cached", "--binary")).hexdigest(),
        "unstaged_diff_sha256": hashlib.sha256(git(repository, "diff", "--binary")).hexdigest(),
        "index_sha256": hashlib.sha256(index_path.read_bytes()).hexdigest(),
        "index_mtime_ns": index_metadata.st_mtime_ns,
        "index_size": index_metadata.st_size,
        "worktrees_sha256": hashlib.sha256(git(repository, "worktree", "list", "--porcelain")).hexdigest(),
    }


def reference_patch(repository: Path, base: str, target: str) -> bytes:
    return git(
        repository,
        "diff",
        "--no-ext-diff",
        "--no-textconv",
        "--no-color",
        "--binary",
        "-M",
        base,
        target,
    )


def comparison_patch(repository: Path, base: str, target: str) -> bytes:
    merge_base = git_text(repository, "merge-base", base, target)
    return reference_patch(repository, merge_base, target)


def expected_commits(repository: Path, base: str, branch: str) -> list[str]:
    output = git_text(repository, "rev-list", "--reverse", f"{base}..{branch}")
    return output.splitlines() if output else []


def replace_paths(text: str, replacements: dict[str, str]) -> str:
    for source, replacement in sorted(replacements.items(), key=lambda item: len(item[0]), reverse=True):
        text = text.replace(source, replacement)
    return text


def write_bytes(path: Path, content: bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(content)


def write_json(path: Path, value: Any) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def command_output(arguments: list[str | Path], cwd: Path | None = None) -> str:
    result = run(arguments, cwd=cwd)
    return result.stdout.decode("utf-8", errors="replace")


def workspace_snapshot(root: Path) -> dict[str, str]:
    return {
        "full_status": command_output(
            ["git", "-C", root, "status", "--branch", "--untracked-files=all"]
        ),
        "short_status": command_output(["git", "-C", root, "status", "--short", "--branch"]),
        "porcelain_status": command_output(["git", "-C", root, "status", "--porcelain=v2", "--branch"]),
        "head": command_output(["git", "-C", root, "rev-parse", "HEAD"]).strip(),
    }


def write_workspace_snapshot(path: Path, snapshot: dict[str, str]) -> None:
    path.write_text(
        "$ git status --branch --untracked-files=all\n"
        + snapshot["full_status"]
        + "\n$ git status --short --branch\n"
        + snapshot["short_status"]
        + "\n$ git status --porcelain=v2 --branch\n"
        + snapshot["porcelain_status"]
        + "\n$ git rev-parse HEAD\n"
        + snapshot["head"]
        + "\n",
        encoding="utf-8",
    )


def write_fixture_status(path: Path, repository: Path) -> None:
    status = git(repository, "status", "--branch", "--untracked-files=all")
    short_status = git(repository, "status", "--short", "--branch", "--untracked-files=all")
    porcelain_status = git(repository, "status", "--porcelain=v2", "--branch", "--untracked-files=all")
    path.write_text(
        "$ git status --branch --untracked-files=all\n"
        + status.decode("utf-8", errors="replace")
        + "\n$ git status --short --branch --untracked-files=all\n"
        + short_status.decode("utf-8", errors="replace")
        + "\n$ git status --porcelain=v2 --branch --untracked-files=all\n"
        + porcelain_status.decode("utf-8", errors="replace"),
        encoding="utf-8",
    )


def reserve_local_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.bind(("127.0.0.1", 0))
        return int(listener.getsockname()[1])


def wait_for_server(server: subprocess.Popen[bytes], base_url: str, timeout: float = 20) -> None:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if server.poll() is not None:
            raise RuntimeError("branchdock serve 提前退出")
        try:
            with urlopen(base_url + "/", timeout=1) as response:
                if response.status == 200:
                    return
        except (OSError, URLError):
            time.sleep(0.15)
    raise RuntimeError("等待 branchdock serve 超时")


def assert_same_state(label: str, before: dict[str, Any], after: dict[str, Any]) -> None:
    if before != after:
        changed = [key for key in before if before[key] != after.get(key)]
        raise AssertionError(f"{label} 改变了 Git 状态字段：{', '.join(changed)}")


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    temp_parent = Path(os.environ.get("TMPDIR") or tempfile.gettempdir())
    evidence_setting = os.environ.get("BRANCH_REVIEW_EVIDENCE_DIR", "").strip()
    if evidence_setting:
        evidence = Path(evidence_setting).expanduser().resolve()
        evidence.mkdir(parents=True, exist_ok=True)
    else:
        evidence = Path(tempfile.mkdtemp(prefix="branchdock-branch-change-review-evidence-", dir=temp_parent))
    evidence.mkdir(parents=True, exist_ok=True)
    log_path = evidence / "smoke.log"
    report_path = evidence / "report.json"
    workspace_before = workspace_snapshot(root)
    write_workspace_snapshot(evidence / "workspace-before.txt", workspace_before)
    cli_log: list[str] = []
    browser_log: list[str] = []
    checks: list[str] = []
    report: dict[str, Any] = {
        "status": "running",
        "checks": checks,
        "snapshots": {},
        "patches": {},
        "screenshots": [],
        "browser_executable": None,
        "workspace_before": workspace_before,
        "artifacts": [],
    }
    report_path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    fixture_tmp = tempfile.TemporaryDirectory(prefix="branchdock-branch-change-review-", dir=temp_parent)
    fixture_root = Path(fixture_tmp.name)
    repository = fixture_root / "fixture repository"
    binary = fixture_root / "branchdock"
    replacements = {
        str(fixture_root.resolve()): "<临时目录>",
        str(repository.resolve()): "<临时仓库>",
        str(evidence.resolve()): "<证据目录>",
    }
    server: subprocess.Popen[bytes] | None = None
    server_output = None
    failure: Exception | None = None
    fixture_data: dict[str, str] = {}
    initial_state: dict[str, Any] | None = None
    configured_browser = os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH", "").strip()
    if not configured_browser and Path(DEFAULT_BROWSER).is_file():
        configured_browser = DEFAULT_BROWSER
    report["browser_executable"] = "configured Chromium" if configured_browser else "Playwright default"

    def log_command(label: str, arguments: list[str | Path], result: subprocess.CompletedProcess[bytes]) -> None:
        command = " ".join(str(value) for value in arguments)
        cli_log.append(f"$ {replace_paths(command, replacements)}\nexit={result.returncode}")
        stdout = result.stdout.decode("utf-8", errors="replace")
        stderr = result.stderr.decode("utf-8", errors="replace")
        if stdout:
            cli_log.append("stdout:\n" + replace_paths(stdout, replacements).rstrip())
        if stderr:
            cli_log.append("stderr:\n" + replace_paths(stderr, replacements).rstrip())
        cli_log.append("")

    try:
        missing = [name for name in ("git", "go") if shutil.which(name) is None]
        if missing:
            raise RuntimeError("缺少必需命令：" + ", ".join(missing))
        try:
            from playwright.sync_api import Error as PlaywrightError
            from playwright.sync_api import expect, sync_playwright
        except ImportError:
            raise RuntimeError("缺少 Playwright Python 包；脚本不会安装浏览器") from None
        if configured_browser and not Path(configured_browser).is_file():
            raise RuntimeError(f"PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH 不存在：{configured_browser}")

        fixture_data = create_fixture(repository)
        checks.append("created divergent main/feature history with Unicode and binary changes")
        report["fixture"] = {
            "merge_base": fixture_data["merge_base"],
            "main_commit": fixture_data["main_commit"],
            "feature_commits": [fixture_data["feature_update"], fixture_data["feature_add"], fixture_data["feature_delete"]],
            "dirty_paths": ["dirty-staged.txt (staged)", "dirty-unstaged.txt (unstaged)", "untracked-local.txt (untracked)"],
        }
        if git_text(repository, "symbolic-ref", "--short", "HEAD") != "main":
            raise AssertionError("fixture checkout is not main")
        status = git(repository, "status", "--porcelain=v1", "-z", "--untracked-files=all")
        status_text = status.decode("utf-8", errors="replace")
        if "dirty-staged.txt" not in status_text or "dirty-unstaged.txt" not in status_text or "untracked-local.txt" not in status_text:
            raise AssertionError("fixture does not contain staged, unstaged, and untracked changes")
        staged = run(["git", "-C", repository, "diff", "--cached", "--quiet"], check=False)
        unstaged = run(["git", "-C", repository, "diff", "--quiet"], check=False)
        if staged.returncode == 0 or unstaged.returncode == 0:
            raise AssertionError("fixture staged and unstaged changes were not both created")

        build = run(["go", "build", "-o", binary, "."], cwd=root, timeout=120)
        log_command("build", ["go", "build", "-o", binary, "."], build)
        checks.append("built product CLI from repository root")
        initial_state = state_snapshot(repository)
        report["snapshots"]["before_cli"] = initial_state
        write_json(evidence / "fixture-state-before.json", initial_state)
        write_fixture_status(evidence / "fixture-git-status-before.txt", repository)

        merge_base = fixture_data["merge_base"]
        comparisons = [
            ("main-to-feature", "main", "feature"),
            ("feature-to-main", "feature", "main"),
            ("same-main", "main", "main"),
        ]
        for label, base_branch, target_branch in comparisons:
            patch_path = evidence / f"cli-{label}.patch"
            arguments: list[str | Path] = [
                binary,
                "branch-diff",
                "--repo",
                repository,
                "--base",
                base_branch,
                "--target",
                target_branch,
                "--patch",
                patch_path,
            ]
            result = run(arguments)
            log_command(label, arguments, result)
            actual_patch = patch_path.read_bytes()
            expected_patch = comparison_patch(repository, base_branch, target_branch)
            write_bytes(evidence / f"expected-{label}.patch", expected_patch)
            if actual_patch != expected_patch:
                raise AssertionError(f"CLI {label} patch differs from native git diff --binary -M")
            report["patches"][label] = {
                "sha256": hashlib.sha256(actual_patch).hexdigest(),
                "bytes": len(actual_patch),
                "native_git_equal": True,
                "actual": patch_path.name,
                "expected": f"expected-{label}.patch",
            }
            output = result.stdout.decode("utf-8", errors="replace") + result.stderr.decode("utf-8", errors="replace")
            if label == "main-to-feature":
                if f"合并基点：{merge_base}" not in output or "比较范围：main...feature" not in output:
                    raise AssertionError("CLI did not report expected main...feature merge base and direction")
                base_commits = expected_commits(repository, merge_base, "main")
                target_commits = expected_commits(repository, merge_base, "feature")
                output_hashes = re.findall(r"^    ([0-9a-f]{40,64})  ", output, flags=re.MULTILINE)
                if output_hashes != base_commits + target_commits:
                    raise AssertionError("CLI commit list differs from native git rev-list --reverse results")
                for required in (
                    UNICODE_FILE,
                    BINARY_FILE,
                    "[新增] assets/sample.bin",
                    "[删除] obsolete.txt",
                    "[修改] shared.txt",
                    "[新增] 说明/审阅说明.txt",
                    "冲突状态：存在冲突",
                    "  shared.txt",
                    "文件变化：4 个，+3 / -2",
                ):
                    if required not in output:
                        raise AssertionError(f"CLI main-to-feature output lacks {required!r}")
            elif label == "feature-to-main":
                if f"合并基点：{merge_base}" not in output or "比较范围：feature...main" not in output:
                    raise AssertionError("CLI did not report expected feature...main merge base and direction")
                base_commits = expected_commits(repository, merge_base, "feature")
                target_commits = expected_commits(repository, merge_base, "main")
                output_hashes = re.findall(r"^    ([0-9a-f]{40,64})  ", output, flags=re.MULTILINE)
                if output_hashes != base_commits + target_commits:
                    raise AssertionError("reverse CLI commit list differs from native git rev-list --reverse results")
                for required in (
                    "[新增] main-only.txt",
                    "[修改] shared.txt",
                    "冲突状态：存在冲突",
                    "  shared.txt",
                    "文件变化：2 个，+2 / -1",
                ):
                    if required not in output:
                        raise AssertionError(f"reverse CLI output lacks {required!r}")
            else:
                if "两个分支之间没有差异。" not in output or "文件变化：0 个，+0 / -0" not in output:
                    raise AssertionError("identical endpoint comparison is not reported as empty")
                if actual_patch:
                    raise AssertionError("identical endpoint patch must be empty")
        checks.append("CLI both directions and identical endpoints match native Git patches and commit lists")

        after_cli = state_snapshot(repository)
        report["snapshots"]["after_cli"] = after_cli
        assert_same_state("CLI comparisons", initial_state, after_cli)
        write_json(evidence / "fixture-state-after-cli.json", after_cli)
        write_fixture_status(evidence / "fixture-git-status-after-cli.txt", repository)
        checks.append("CLI comparisons preserve staged, unstaged, untracked, index, refs, and worktree state")

        port = reserve_local_port()
        server_log_path = evidence / "server.log"
        server_output = server_log_path.open("wb")
        server_args = [binary, "serve", "--repo", repository, "--addr", f"127.0.0.1:{port}"]
        server = subprocess.Popen(server_args, stdout=server_output, stderr=subprocess.STDOUT, env=command_environment())
        base_url = f"http://127.0.0.1:{port}"
        wait_for_server(server, base_url)
        before_browser = state_snapshot(repository)
        report["snapshots"]["before_browser"] = before_browser
        assert_same_state("serve startup", after_cli, before_browser)
        write_json(evidence / "fixture-state-before-browser.json", before_browser)
        write_fixture_status(evidence / "fixture-git-status-before-browser.txt", repository)

        browser_path = configured_browser or None
        with sync_playwright() as playwright:
            try:
                launch_options: dict[str, Any] = {"headless": True}
                if browser_path:
                    launch_options["executable_path"] = browser_path
                browser = playwright.chromium.launch(**launch_options)
            except PlaywrightError as error:
                if "Executable doesn't exist" in str(error):
                    raise RuntimeError(
                        "没有找到现有 Playwright Chromium；脚本不会下载浏览器。"
                        "设置 PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH 可指定现有浏览器。"
                    ) from None
                raise RuntimeError("Playwright Chromium 启动失败") from error

            context = browser.new_context(viewport={"width": 1440, "height": 1050}, device_scale_factor=1)
            page = context.new_page()
            page_errors: list[str] = []
            console_errors: list[str] = []
            server_errors: list[str] = []
            page.on("pageerror", lambda error: page_errors.append(str(error)))
            page.on("console", lambda message: console_errors.append(message.text) if message.type == "error" else None)
            page.on("response", lambda response: server_errors.append(f"{response.status} {response.url}") if response.status >= 500 else None)
            response = page.goto(base_url + "/", wait_until="domcontentloaded", timeout=20000)
            if response is None or response.status != 200:
                raise RuntimeError("Branchdock 首页加载失败")
            expect(page.locator(".worktree")).to_have_count(2, timeout=20000)
            rows = page.locator(".worktree")
            main_row = None
            for index in range(rows.count()):
                row = rows.nth(index)
                title = row.locator(".worktree-title").inner_text()
                if title.startswith("main ") or title == "main":
                    main_row = row
                    break
            if main_row is None:
                raise AssertionError("网页工作区概览未找到 main 主工作区")
            main_row.get_by_role("button", name="分支比较").click()
            form = page.locator("#branch-diff-form")
            expect(form).to_be_visible()
            browser_comparisons = [
                ("main-to-feature", "main", "feature"),
                ("feature-to-main", "feature", "main"),
                ("same-main", "main", "main"),
            ]
            for label, base_branch, target_branch in browser_comparisons:
                form.locator('[name="base"]').select_option(base_branch)
                form.locator('[name="target"]').select_option(target_branch)
                with page.expect_response(
                    lambda item, base_branch=base_branch, target_branch=target_branch: "/api/worktrees/branch-diff?" in item.url
                    and parse_qs(urlparse(item.url).query).get("base") == [base_branch]
                    and parse_qs(urlparse(item.url).query).get("target") == [target_branch]
                ) as diff_response_info:
                    form.get_by_role("button", name="比较分支").click()
                diff_response = diff_response_info.value
                if diff_response.status != 200:
                    raise RuntimeError(f"网页 {base_branch}...{target_branch} 分支差异 API 请求失败")
                raw_payload = diff_response.body()
                payload = json.loads(raw_payload.decode("utf-8"))
                write_bytes(evidence / f"browser-{label}-response.json", raw_payload)
                expected_range = f"{base_branch}...{target_branch}"
                if (
                    payload.get("base") != base_branch
                    or payload.get("target") != target_branch
                    or payload.get("comparison_range") != expected_range
                    or payload.get("merge_base") != merge_base
                    or payload.get("comparison_mode") != "three_dot"
                    or payload.get("read_only") is not True
                    or payload.get("uncommitted_changes_included") is not False
                ):
                    raise AssertionError(f"网页 {label} API 比较方向、范围、共同祖先或只读语义错误")
                expected_base_commits = expected_commits(repository, merge_base, base_branch)
                expected_target_commits = expected_commits(repository, merge_base, target_branch)
                actual_base_commits = [commit_item["hash"] for commit_item in payload.get("base_commits", [])]
                actual_target_commits = [commit_item["hash"] for commit_item in payload.get("target_commits", [])]
                if actual_base_commits != expected_base_commits or actual_target_commits != expected_target_commits:
                    raise AssertionError(f"网页 {label} API 提交范围与原生 git rev-list 不符")
                if label == "main-to-feature":
                    expected_files = {
                        BINARY_FILE: "新增",
                        "obsolete.txt": "删除",
                        "shared.txt": "修改",
                        UNICODE_FILE: "新增",
                    }
                    expected_insertions, expected_deletions, expected_conflicts = 3, 2, ["shared.txt"]
                elif label == "feature-to-main":
                    expected_files = {"main-only.txt": "新增", "shared.txt": "修改"}
                    expected_insertions, expected_deletions, expected_conflicts = 2, 1, ["shared.txt"]
                else:
                    expected_files = {}
                    expected_insertions, expected_deletions, expected_conflicts = 0, 0, []
                actual_files = {file["path"]: file["status"] for file in payload.get("files", [])}
                if actual_files != expected_files:
                    raise AssertionError(f"网页 {label} 文件状态错误：{actual_files!r}")
                if (
                    payload.get("insertions") != expected_insertions
                    or payload.get("deletions") != expected_deletions
                    or payload.get("conflict_files", []) != expected_conflicts
                ):
                    raise AssertionError(f"网页 {label} 行数或合并冲突语义错误")
                if label == "main-to-feature":
                    binary_file = next(file for file in payload["files"] if file["path"] == BINARY_FILE)
                    if binary_file.get("binary") is not True:
                        raise AssertionError("网页 API 未将样例文件标为二进制")
                expected_patch = comparison_patch(repository, base_branch, target_branch)
                actual_patch = payload.get("patch", "").encode("utf-8")
                if actual_patch != expected_patch:
                    raise AssertionError(f"网页 {label} API patch differs from native Git merge-base patch")
                patch_path = evidence / f"browser-{label}.patch"
                write_bytes(patch_path, actual_patch)
                report["patches"][f"browser-{label}"] = {
                    "sha256": hashlib.sha256(actual_patch).hexdigest(),
                    "bytes": len(actual_patch),
                    "native_git_equal": True,
                    "actual": patch_path.name,
                }

                result_region = page.locator("#branch-diff-result")
                expect(result_region).to_contain_text(f"方向：{base_branch} ← {target_branch}", timeout=20000)
                expect(result_region).to_contain_text(f"比较范围：{expected_range}")
                expect(result_region).to_contain_text(f"共同祖先：{merge_base}")
                rendered = result_region.inner_text()
                if "基准分支提交" not in rendered or "目标分支提交" not in rendered:
                    raise AssertionError(f"网页 {label} 未渲染两侧提交清单")
                for commit_hash in expected_base_commits + expected_target_commits:
                    if commit_hash not in rendered:
                        raise AssertionError(f"网页 {label} 页面缺少提交 {commit_hash}")
                for commit_item in payload.get("base_commits", []) + payload.get("target_commits", []):
                    if commit_item["subject"] not in rendered:
                        raise AssertionError(f"网页 {label} 页面缺少提交摘要 {commit_item['subject']!r}")
                if label == "main-to-feature":
                    for required in (UNICODE_FILE, BINARY_FILE, "二进制"):
                        if required not in rendered:
                            raise AssertionError(f"网页主到特性方向缺少文件提示 {required!r}")
                    unicode_details = result_region.locator("details.branch-diff-file").filter(has_text=UNICODE_FILE)
                    unicode_details.locator("summary").click()
                    unicode_preview = unicode_details.locator("pre").inner_text()
                    if "中文文件内容" not in unicode_preview or "分支变更审阅冒烟测试" not in unicode_preview:
                        raise AssertionError("网页未显示中文文件的文本补丁预览")
                    write_bytes(evidence / "browser-unicode-text-preview.txt", unicode_preview.encode("utf-8"))
                    binary_details = result_region.locator("details.branch-diff-file").filter(has_text=BINARY_FILE)
                    binary_details.locator("summary").click()
                    if "二进制文件，没有可显示的文本差异。" not in binary_details.inner_text():
                        raise AssertionError("网页未显示二进制文件提示")
                    if binary_details.locator("pre").count() != 0:
                        raise AssertionError("网页错误地为二进制文件显示文本补丁")
                elif label == "same-main":
                    if "没有变更文件。" not in rendered:
                        raise AssertionError("网页同分支比较未显示无差异提示")
                    if payload.get("empty") is not True or payload.get("patch") != "":
                        raise AssertionError("网页同分支 API 未返回无差异结果")
                elif set(expected_files) - set(rendered.split()):
                    for path in expected_files:
                        if path not in rendered:
                            raise AssertionError(f"网页反向比较页面缺少文件 {path!r}")

                rendered_path = evidence / f"browser-{label}-rendered.txt"
                write_bytes(rendered_path, rendered.encode("utf-8"))
                markdown_href = page.locator("#branch-diff-markdown").get_attribute("href")
                if not markdown_href:
                    raise AssertionError(f"网页 {label} 未提供 Markdown 报告下载链接")
                markdown_response = page.request.get(base_url + markdown_href)
                if not markdown_response.ok:
                    raise RuntimeError(f"网页 {label} Markdown 报告下载失败")
                markdown = markdown_response.body()
                markdown_text = markdown.decode("utf-8", errors="replace")
                if expected_range not in markdown_text or "共同祖先" not in markdown_text:
                    raise AssertionError(f"网页 {label} Markdown 报告缺少比较范围或共同祖先")
                if label == "same-main" and "无文件差异。" not in markdown_text:
                    raise AssertionError("网页同分支 Markdown 报告缺少无差异提示")
                write_bytes(evidence / f"browser-{label}.md", markdown)

                status_text = page.locator("#branch-diff-status").inner_text()
                if status_text != "比较完成。":
                    raise AssertionError(f"网页 {label} 比较状态不是完成：{status_text!r}")
                screenshot = evidence / f"browser-{label}.png"
                page.locator("#branch-diff-result").scroll_into_view_if_needed()
                page.evaluate(
                    """(replacements) => {
                      const replace = value => replacements.reduce(
                        (result, [source, target]) => result.split(source).join(target), value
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
                    raise AssertionError("截图脱敏后的 DOM 仍含临时绝对路径")
                page.screenshot(path=str(screenshot), full_page=True)
                report["screenshots"].append(screenshot.name)
                browser_log.extend(
                    [
                        f"GET /api/worktrees/branch-diff?base={base_branch}&target={target_branch} status={diff_response.status}",
                        f"range={payload['comparison_range']} merge_base={payload['merge_base']}",
                        "base_commits=" + json.dumps(actual_base_commits, ensure_ascii=False),
                        "target_commits=" + json.dumps(actual_target_commits, ensure_ascii=False),
                        "files=" + json.dumps(payload.get("files", []), ensure_ascii=False),
                        f"rendered={rendered_path.name}",
                        f"api_json=browser-{label}-response.json patch={patch_path.name}",
                        f"markdown=browser-{label}.md screenshot={screenshot.name}",
                    ]
                )
            if page_errors:
                raise AssertionError("浏览器 JavaScript 异常：" + " | ".join(page_errors))
            if server_errors:
                raise AssertionError("服务返回 HTTP 5xx：" + " | ".join(server_errors))
            if console_errors:
                raise AssertionError("浏览器控制台错误：" + " | ".join(console_errors))

            browser_log.extend(
                [
                    "page_errors=" + json.dumps(page_errors, ensure_ascii=False),
                    "console_errors=" + json.dumps(console_errors, ensure_ascii=False),
                    "server_errors=" + json.dumps(server_errors, ensure_ascii=False),
                ]
            )
            context.close()
            browser.close()
        checks.append("Playwright compares both directions and identical branches with API, rendered text, Markdown, patches, and screenshots")
        checks.append("browser preview verifies Chinese text, binary notice, and empty-difference notice")

        after_browser = state_snapshot(repository)
        report["snapshots"]["after_browser"] = after_browser
        assert_same_state("browser review", before_browser, after_browser)
        write_json(evidence / "fixture-state-after-browser.json", after_browser)
        write_fixture_status(evidence / "fixture-git-status-after-browser.txt", repository)
        checks.append("browser review preserves staged, unstaged, untracked, index, refs, and worktree state")

    except Exception as error:
        failure = error
        report["error"] = replace_paths(str(error), replacements)
        (evidence / "failure.log").write_text(
            replace_paths(traceback.format_exc(), replacements), encoding="utf-8"
        )
    finally:
        if server is not None:
            server.terminate()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait(timeout=5)
        if server_output is not None:
            server_output.close()
        if initial_state is not None and repository.exists():
            try:
                final_state = state_snapshot(repository)
                report["snapshots"]["after_server_shutdown"] = final_state
                assert_same_state("complete smoke test", initial_state, final_state)
                write_json(evidence / "fixture-state-after-server-shutdown.json", final_state)
                write_fixture_status(evidence / "fixture-git-status-after-server-shutdown.txt", repository)
            except Exception as error:
                if failure is None:
                    failure = error
                    report["error"] = replace_paths(str(error), replacements)
                    (evidence / "failure.log").write_text(
                        replace_paths(traceback.format_exc(), replacements), encoding="utf-8"
                    )
        fixture_tmp.cleanup()
        workspace_after = workspace_snapshot(root)
        report["workspace_after"] = workspace_after
        report["workspace_unchanged"] = workspace_before == workspace_after
        if not report["workspace_unchanged"] and failure is None:
            failure = AssertionError("冒烟脚本改变了源工作区 Git 状态")
            report["error"] = str(failure)
            (evidence / "failure.log").write_text(str(failure) + "\n", encoding="utf-8")
        write_workspace_snapshot(evidence / "workspace-after.txt", workspace_after)
        report["status"] = "failed" if failure else "passed"
        report["artifacts"] = sorted(path.name for path in evidence.iterdir() if path.is_file())
        (evidence / "cli.log").write_text("\n".join(cli_log).rstrip() + "\n", encoding="utf-8")
        (evidence / "browser.log").write_text("\n".join(browser_log).rstrip() + "\n", encoding="utf-8")
        report["checks"] = checks
        report_path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        log_path.write_text(
            ("FAILED: " + report.get("error", "unknown error") if failure else "PASSED")
            + "\nchecks:\n"
            + "\n".join(f"- {item}" for item in checks)
            + f"\nevidence: {evidence}\n",
            encoding="utf-8",
        )

    if failure:
        print(f"Branch change review smoke test failed: {report.get('error')}", file=sys.stderr)
        print(f"Evidence: {evidence}", file=sys.stderr)
        return 1
    print("Branch change review smoke test passed: bidirectional CLI, identical endpoints, browser review, native patches, and read-only state verified.")
    print(f"Evidence: {evidence}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
