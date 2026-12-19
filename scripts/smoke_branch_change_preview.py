#!/usr/bin/env python3
"""Exercise the branch-diff browser preview against an isolated Git fixture.

Requires the Python Playwright package and an existing Chromium browser. Install
them manually when needed (``python3 -m pip install playwright`` and
``python3 -m playwright install chromium``), or set
``PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH`` to an existing browser executable. This
script never installs Python packages or browsers. Fixture and report artifacts
are kept under ``$TMPDIR``.
"""

from __future__ import annotations

import hashlib
import os
import shutil
import socket
import stat
import subprocess
import sys
import tempfile
import time
from dataclasses import dataclass
from pathlib import Path
from typing import Any
from urllib.error import URLError
from urllib.parse import parse_qs, urlparse
from urllib.request import urlopen


FIXTURE_AUTHOR = "Branchdock Branch Change Preview Smoke"
FIXTURE_EMAIL = "branch-change-preview@example.invalid"
SHARED_FILE = "共享 文本.txt"
UNCHANGED_FILE = "保持 不变.txt"
ADDED_TEXT_FILE = "新增 中文 文件.txt"
BINARY_FILE = "二进制 文件.bin"
FOLLOWUP_FILE = "follow up.txt"
BASE_ONLY_FILE = "基准 独有 文件.txt"
FIRST_FEATURE_SUBJECT = "冒烟测试：文本与二进制变更"
SECOND_FEATURE_SUBJECT = "smoke: add follow-up note"
BASE_SUBJECT = "smoke: add base-only file"
SCREENSHOT_FORWARD = "branch-diff-main-to-feature.png"
SCREENSHOT_REVERSE = "branch-diff-feature-to-main.png"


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
    command = [str(argument) for argument in arguments]
    result = subprocess.run(
        command,
        cwd=cwd,
        env=command_environment(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
        timeout=timeout,
    )
    if check and result.returncode:
        raise RuntimeError(
            f"命令退出码 {result.returncode}：{' '.join(command)}\n"
            f"{result.stderr.decode('utf-8', errors='replace')}"
        )
    return result


def git(repository: Path, *arguments: str) -> bytes:
    return run(["git", "--no-optional-locks", "-C", repository, *arguments]).stdout


def git_text(repository: Path, *arguments: str) -> str:
    return git(repository, *arguments).decode("utf-8", errors="replace").strip()


def commit(repository: Path, subject: str) -> None:
    git(repository, "add", "--all")
    run(["git", "-C", repository, "commit", "--quiet", "-m", subject])


def create_fixture(repository: Path) -> None:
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

    (repository / SHARED_FILE).write_text("基线内容\n", encoding="utf-8")
    (repository / UNCHANGED_FILE).write_text("这个文件在两条分支上都不变\n", encoding="utf-8")
    commit(repository, "smoke: create common base")

    run(["git", "-C", repository, "switch", "--quiet", "--create", "feature"])
    (repository / SHARED_FILE).write_text("基线内容\n目标分支新增内容\n", encoding="utf-8")
    (repository / ADDED_TEXT_FILE).write_text("新增文件内容来自 feature\n", encoding="utf-8")
    (repository / BINARY_FILE).write_bytes(b"\x00\x01branch-diff-binary\xff\n")
    commit(repository, FIRST_FEATURE_SUBJECT)
    (repository / FOLLOWUP_FILE).write_text("follow-up note from feature\n", encoding="utf-8")
    commit(repository, SECOND_FEATURE_SUBJECT)

    run(["git", "-C", repository, "switch", "--quiet", "main"])
    (repository / BASE_ONLY_FILE).write_text("这是 main 分支独有的新增文件\n", encoding="utf-8")
    commit(repository, BASE_SUBJECT)


def entry_state(path: Path) -> tuple[str, int, str]:
    try:
        metadata = path.lstat()
    except FileNotFoundError:
        return ("missing", 0, "")
    mode = stat.S_IMODE(metadata.st_mode)
    if stat.S_ISLNK(metadata.st_mode):
        return ("symlink", mode, os.readlink(path))
    if stat.S_ISREG(metadata.st_mode):
        return ("file", mode, hashlib.sha256(path.read_bytes()).hexdigest())
    if stat.S_ISDIR(metadata.st_mode):
        return ("directory", mode, "")
    return ("other", mode, "")


def git_path_states(repository: Path, encoded_paths: bytes) -> tuple[tuple[str, tuple[str, int, str]], ...]:
    entries = []
    for encoded_path in encoded_paths.split(b"\0"):
        if encoded_path:
            relative_path = os.fsdecode(encoded_path)
            entries.append((relative_path, entry_state(repository / relative_path)))
    return tuple(sorted(entries))


def worktree_path_states(repository: Path) -> tuple[tuple[str, tuple[str, int, str]], ...]:
    entries = []
    for current, directories, filenames in os.walk(repository, followlinks=False):
        current_path = Path(current)
        if current_path == repository:
            directories[:] = [name for name in directories if name != ".git"]
        for name in sorted(directories + filenames):
            path = current_path / name
            relative_path = path.relative_to(repository).as_posix()
            entries.append((relative_path, entry_state(path)))
    return tuple(sorted(entries))


@dataclass(frozen=True)
class RepositorySnapshot:
    branch: str
    head: str
    refs: bytes
    index_sha256: str
    index_mtime_ns: int
    status: bytes
    staged_diff: bytes
    unstaged_diff: bytes
    tracked_files: tuple[tuple[str, tuple[str, int, str]], ...]
    untracked_files: tuple[tuple[str, tuple[str, int, str]], ...]
    worktree_files: tuple[tuple[str, tuple[str, int, str]], ...]

    def report(self) -> dict[str, Any]:
        def file_entries(entries: tuple[tuple[str, tuple[str, int, str]], ...]) -> list[dict[str, Any]]:
            return [
                {"path": path, "kind": state[0], "mode": state[1], "content_sha256_or_target": state[2]}
                for path, state in entries
            ]

        return {
            "branch": self.branch,
            "head": self.head,
            "refs": self.refs.decode("utf-8", errors="replace").splitlines(),
            "index": {"sha256": self.index_sha256, "mtime_ns": self.index_mtime_ns},
            "status_porcelain_v2": self.status.decode("utf-8", errors="replace").replace("\0", "\n"),
            "staged_diff": self.staged_diff.decode("utf-8", errors="replace"),
            "unstaged_diff": self.unstaged_diff.decode("utf-8", errors="replace"),
            "tracked_files": file_entries(self.tracked_files),
            "untracked_files": file_entries(self.untracked_files),
            "worktree_files": file_entries(self.worktree_files),
        }


def repository_snapshot(repository: Path) -> RepositorySnapshot:
    index_value = Path(git_text(repository, "rev-parse", "--git-path", "index"))
    index_path = index_value if index_value.is_absolute() else repository / index_value
    index_metadata = index_path.stat()
    return RepositorySnapshot(
        branch=git_text(repository, "symbolic-ref", "--quiet", "--short", "HEAD"),
        head=git_text(repository, "rev-parse", "HEAD"),
        refs=git(repository, "for-each-ref", "--sort=refname", "--format=%(refname) %(objectname)", "refs"),
        index_sha256=hashlib.sha256(index_path.read_bytes()).hexdigest(),
        index_mtime_ns=index_metadata.st_mtime_ns,
        status=git(repository, "status", "--porcelain=v2", "--untracked-files=all"),
        staged_diff=git(repository, "diff", "--cached", "--binary", "--no-ext-diff", "--"),
        unstaged_diff=git(repository, "diff", "--binary", "--no-ext-diff", "--"),
        tracked_files=git_path_states(repository, git(repository, "ls-files", "-z")),
        untracked_files=git_path_states(
            repository,
            git(repository, "ls-files", "--others", "--exclude-standard", "-z"),
        ),
        worktree_files=worktree_path_states(repository),
    )


def redact_text(value: str, replacements: dict[str, str]) -> str:
    for source, replacement in sorted(replacements.items(), key=lambda item: len(item[0]), reverse=True):
        value = value.replace(source, replacement)
    return value


def redact_browser_page(page: Any, replacements: dict[str, str]) -> None:
    page.evaluate(
        """(entries) => {
          const replace = value => entries.reduce(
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


def assert_file_map(files: Any, label: str) -> dict[str, dict[str, Any]]:
    if not isinstance(files, list):
        raise AssertionError(f"{label} API 结果没有 files 数组")
    by_path = {item.get("path", ""): item for item in files if isinstance(item, dict)}
    if len(by_path) != len(files):
        raise AssertionError(f"{label} API 结果包含无效或重复文件路径")
    return by_path


def assert_branch_result(
    payload: dict[str, Any],
    *,
    base: str,
    target: str,
    paths: set[str],
    base_subjects: set[str],
    target_subjects: set[str],
) -> dict[str, dict[str, Any]]:
    if payload.get("base") != base or payload.get("target") != target:
        raise AssertionError(f"API 比较方向错误：{payload.get('base')} ← {payload.get('target')}")
    if payload.get("comparison_range") != f"{base}...{target}":
        raise AssertionError("API 比较范围不是预期的三点分支比较")
    if not payload.get("read_only") or payload.get("uncommitted_changes_included"):
        raise AssertionError("API 未标记为只读提交快照比较")
    if payload.get("conflicted") or payload.get("conflict_files"):
        raise AssertionError("fixture 分支比较意外检测到冲突")
    files = assert_file_map(payload.get("files"), f"{base} ← {target}")
    if set(files) != paths:
        raise AssertionError(f"{base} ← {target} 文件清单不匹配：{sorted(files)}")
    if payload.get("commits") != len(target_subjects):
        raise AssertionError(f"{base} ← {target} 领先提交数不匹配")
    actual_base_subjects = {item.get("subject") for item in payload.get("base_commits", [])}
    actual_target_subjects = {item.get("subject") for item in payload.get("target_commits", [])}
    if actual_base_subjects != base_subjects:
        raise AssertionError(f"{base} ← {target} 落后提交消息不匹配：{actual_base_subjects}")
    if actual_target_subjects != target_subjects:
        raise AssertionError(f"{base} ← {target} 领先提交消息不匹配：{actual_target_subjects}")
    return files


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    temporary_parent = Path(os.environ.get("TMPDIR") or tempfile.gettempdir()).expanduser()
    temporary_parent.mkdir(parents=True, exist_ok=True)
    artifact_dir = Path(tempfile.mkdtemp(prefix="branchdock-branch-change-preview-artifacts-", dir=temporary_parent))
    temporary = Path(tempfile.mkdtemp(prefix="branchdock-branch-change-preview-", dir=temporary_parent))
    repository = temporary / "fixture repository with spaces"
    binary = temporary / "branchdock"
    replacements = {
        str(repository.resolve()): "<临时测试仓库>",
        str(temporary.resolve()): "<临时目录>",
    }
    result: dict[str, Any] = {
        "status": "running",
        "checks": [],
        "snapshots_before": None,
        "snapshots_after": None,
        "read_only_verified": None,
        "screenshots": [],
        "browser_executable_configured": bool(os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH")),
    }
    report_path = artifact_dir / "smoke-report.json"
    messages: list[str] = []
    server: subprocess.Popen[bytes] | None = None
    server_log = None
    browser = None
    before: RepositorySnapshot | None = None
    failure: Exception | None = None

    def report(message: str) -> None:
        safe_message = redact_text(message, replacements)
        messages.append(safe_message)
        print(safe_message, flush=True)

    try:
        missing = [name for name in ("git", "go") if shutil.which(name) is None]
        if missing:
            raise RuntimeError("缺少必需命令：" + ", ".join(missing))
        try:
            from playwright.sync_api import Error as PlaywrightError
            from playwright.sync_api import expect, sync_playwright
        except ImportError:
            raise RuntimeError(
                "缺少 Playwright Python 包；请手动安装 playwright，并确保 Chromium 已安装。"
                "脚本不会自动安装软件包或浏览器。"
            ) from None

        configured_browser = os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH", "").strip()
        if configured_browser and not Path(configured_browser).is_file():
            raise RuntimeError("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH 指向的浏览器可执行文件不存在")

        create_fixture(repository)
        result["checks"].append("created isolated main/feature history with Chinese and spaced paths")
        report("✓ 已建立隔离的 main/feature fixture，包含中英文提交、中文空格路径、文本和二进制差异。")

        build = run(["go", "build", "-o", binary, "./cmd/branchdock"], cwd=root, timeout=120)
        if build.returncode:
            raise RuntimeError("构建 branchdock 失败：" + build.stderr.decode("utf-8", errors="replace"))

        before = repository_snapshot(repository)
        result["snapshots_before"] = before.report()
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

        with sync_playwright() as playwright:
            launch_options: dict[str, Any] = {"headless": True}
            if configured_browser:
                launch_options["executable_path"] = configured_browser
            try:
                browser = playwright.chromium.launch(**launch_options)
            except PlaywrightError as error:
                if "Executable doesn't exist" in str(error) or "executable doesn't exist" in str(error).lower():
                    raise RuntimeError(
                        "未找到可用的 Playwright Chromium；请手动安装 Chromium，或设置 "
                        "PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH 指定现有浏览器。脚本不会安装浏览器。"
                    ) from None
                raise RuntimeError("Playwright Chromium 启动失败") from error

            context = browser.new_context(viewport={"width": 1440, "height": 1100}, device_scale_factor=1)
            page = context.new_page()
            page_errors: list[str] = []
            console_errors: list[str] = []
            server_errors: list[int] = []
            page.on("pageerror", lambda error: page_errors.append(str(error)))
            page.on(
                "console",
                lambda message: console_errors.append(message.text) if message.type == "error" else None,
            )
            page.on("response", lambda response: server_errors.append(response.status) if response.status >= 500 else None)
            response = page.goto(base_url + "/", wait_until="domcontentloaded", timeout=20000)
            if response is None or response.status != 200:
                raise RuntimeError("Branchdock 网页首页加载失败")

            status = page.locator("#branch-diff-status")
            result_panel = page.locator("#branch-diff-result")

            def compare(base: str, target: str) -> dict[str, Any]:
                page.locator('#branch-diff-form select[name="base"]').select_option(base)
                page.locator('#branch-diff-form select[name="target"]').select_option(target)
                with page.expect_response(
                    lambda item: urlparse(item.url).path == "/api/worktrees/branch-diff"
                    and parse_qs(urlparse(item.url).query).get("base") == [base]
                    and parse_qs(urlparse(item.url).query).get("target") == [target]
                ) as comparison_response_info:
                    page.locator('#branch-diff-form button[type="submit"]').click()
                comparison_response = comparison_response_info.value
                if comparison_response.status != 200:
                    raise RuntimeError(f"{base} ← {target} 分支差异 API 返回 {comparison_response.status}")
                payload = comparison_response.json()
                expect(status).to_have_text("比较完成。", timeout=20000)
                return payload

            forward_payload = compare("main", "feature")
            forward_files = assert_branch_result(
                forward_payload,
                base="main",
                target="feature",
                paths={SHARED_FILE, ADDED_TEXT_FILE, BINARY_FILE, FOLLOWUP_FILE},
                base_subjects={BASE_SUBJECT},
                target_subjects={FIRST_FEATURE_SUBJECT, SECOND_FEATURE_SUBJECT},
            )
            if forward_files[SHARED_FILE].get("status") != "修改":
                raise AssertionError("目标分支共享文本文件状态不是修改")
            if forward_files[SHARED_FILE].get("binary") or "+目标分支新增内容" not in forward_payload.get("patch", ""):
                raise AssertionError("目标分支共享文本差异内容不匹配")
            if forward_files[ADDED_TEXT_FILE].get("binary") or "+新增文件内容来自 feature" not in forward_payload.get("patch", ""):
                raise AssertionError("中文空格路径的新增文本差异内容不匹配")
            if not forward_files[BINARY_FILE].get("binary"):
                raise AssertionError("中文空格路径的二进制文件未标记 binary")
            if UNCHANGED_FILE in forward_files:
                raise AssertionError("未变化文件意外出现在目标分支文件清单中")
            for text in ("方向：main ← feature", "比较范围：main...feature", "领先提交数：2", "落后提交数：1", "变更文件：4"):
                expect(result_panel).to_contain_text(text)
            if UNCHANGED_FILE in result_panel.inner_text():
                raise AssertionError("未变化文件意外显示在浏览器结果中")

            summaries = page.locator("#branch-diff-result details.branch-diff-file summary").all_text_contents()
            if len(summaries) != 4 or not all(path in "\n".join(summaries) for path in forward_files):
                raise AssertionError("浏览器变更文件清单未显示所有中文或空格路径")
            shared_details = page.locator("#branch-diff-result details.branch-diff-file").filter(has_text=SHARED_FILE)
            expect(shared_details).to_have_count(1)
            shared_details.locator("summary").click()
            expect(shared_details.locator("pre")).to_contain_text("+目标分支新增内容")
            added_details = page.locator("#branch-diff-result details.branch-diff-file").filter(has_text=ADDED_TEXT_FILE)
            added_details.locator("summary").click()
            expect(added_details.locator("pre")).to_contain_text("+新增文件内容来自 feature")
            binary_details = page.locator("#branch-diff-result details.branch-diff-file").filter(has_text=BINARY_FILE)
            expect(binary_details).to_contain_text("二进制文件，没有可显示的文本差异。")

            redact_browser_page(page, replacements)
            page.locator("#branch-diff-result").screenshot(
                path=str(artifact_dir / SCREENSHOT_FORWARD), animations="disabled"
            )
            result["screenshots"].append(SCREENSHOT_FORWARD)
            result["checks"].append("main to feature direction, commit/file counts, text/binary content, and unchanged-file omission")

            reverse_payload = compare("feature", "main")
            reverse_files = assert_branch_result(
                reverse_payload,
                base="feature",
                target="main",
                paths={BASE_ONLY_FILE},
                base_subjects={FIRST_FEATURE_SUBJECT, SECOND_FEATURE_SUBJECT},
                target_subjects={BASE_SUBJECT},
            )
            if reverse_files[BASE_ONLY_FILE].get("status") != "新增":
                raise AssertionError("反向比较没有将基准分支独有文件标记为新增")
            for text in ("方向：feature ← main", "比较范围：feature...main", "领先提交数：1", "落后提交数：2", "变更文件：1"):
                expect(result_panel).to_contain_text(text)
            expect(result_panel).to_contain_text(BASE_ONLY_FILE)
            if UNCHANGED_FILE in result_panel.inner_text() or SHARED_FILE in result_panel.inner_text():
                raise AssertionError("反向比较泄漏了未变化文件或 feature 侧文件")

            redact_browser_page(page, replacements)
            page.locator("#branch-diff-result").screenshot(
                path=str(artifact_dir / SCREENSHOT_REVERSE), animations="disabled"
            )
            result["screenshots"].append(SCREENSHOT_REVERSE)
            result["checks"].append("feature to main reverse direction and target-side file isolation")

            if page_errors:
                raise AssertionError("浏览器 JavaScript 报错：" + "; ".join(page_errors))
            if console_errors:
                raise AssertionError("浏览器控制台错误：" + "; ".join(console_errors))
            if server_errors:
                raise AssertionError("网页服务返回 5xx：" + ", ".join(map(str, server_errors)))
            result["checks"].append("browser completed without JavaScript, console, or HTTP 5xx errors")
            browser.close()
            browser = None

        report("✓ 浏览器已验证正反方向、提交和文件计数、中文空格路径、文本差异、二进制提示与未变化文件排除。")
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
        if server_log is not None:
            server_log.close()
        if before is not None:
            try:
                after = repository_snapshot(repository)
                result["snapshots_after"] = after.report()
                if before != after:
                    changed = [
                        name
                        for name in RepositorySnapshot.__dataclass_fields__
                        if getattr(before, name) != getattr(after, name)
                    ]
                    raise AssertionError("浏览器操作改变了 fixture 仓库状态：" + ", ".join(changed))
                result["read_only_verified"] = True
                result["checks"].append(
                    "HEAD, refs, index content/mtime, status, diffs, tracked/untracked files, and worktree modes/content unchanged"
                )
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
            report("✓ 操作前后 HEAD、refs、index、Git 状态、差异和所有工作区文件均保持不变。")
            report("通过")
        report_path.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        shutil.rmtree(temporary, ignore_errors=True)

    report(f"报告已保存：$TMPDIR/{artifact_dir.name}/smoke-report.json")
    if failure:
        report(f"截图及报告目录：$TMPDIR/{artifact_dir.name}")
        return 1
    for screenshot in result["screenshots"]:
        report(f"截图：$TMPDIR/{artifact_dir.name}/{screenshot}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
