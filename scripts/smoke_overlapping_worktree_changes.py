#!/usr/bin/env python3
"""Check overlapping worktree changes through the CLI, API, and browser."""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import shutil
import socket
import subprocess
import tempfile
import time
from pathlib import Path
from typing import Any
from urllib.error import URLError
from urllib.parse import parse_qs, urlencode, urlparse
from urllib.request import urlopen


FIXTURE_AUTHOR = "Branchdock Overlapping Worktree Smoke"
FIXTURE_EMAIL = "branchdock-overlap-smoke@example.invalid"
TRACKED_SHARED = "shared.txt"
TRACKED_SOLO = "solo.txt"
UNTRACKED_SHARED = "shared-note.txt"
BRANCH_A = "smoke/overlap-a"
BRANCH_B = "smoke/overlap-b"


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


def redact_text(value: str, replacements: dict[str, str]) -> str:
    for source, replacement in sorted(replacements.items(), key=lambda entry: len(entry[0]), reverse=True):
        value = value.replace(source, replacement)
    return value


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

    (repository / TRACKED_SHARED).write_text("base shared content\n", encoding="utf-8")
    (repository / TRACKED_SOLO).write_text("base solo content\n", encoding="utf-8")
    git(repository, "add", "--", TRACKED_SHARED, TRACKED_SOLO)
    run(["git", "-C", repository, "commit", "--quiet", "-m", "smoke: 创建公共基线"])

    for branch, path in ((BRANCH_A, worktree_a), (BRANCH_B, worktree_b)):
        run(["git", "-C", repository, "worktree", "add", "--quiet", "-b", branch, path, "HEAD"])

    (worktree_a / TRACKED_SHARED).write_text("base shared content\nchange from worktree A\n", encoding="utf-8")
    (worktree_b / TRACKED_SHARED).write_text("base shared content\nchange from worktree B\n", encoding="utf-8")
    (worktree_a / TRACKED_SOLO).write_text("base solo content\nchange only from worktree A\n", encoding="utf-8")
    (worktree_a / UNTRACKED_SHARED).write_text("untracked content from worktree A\n", encoding="utf-8")
    (worktree_b / UNTRACKED_SHARED).write_text("untracked content from worktree B\n", encoding="utf-8")


def index_path(repository: Path) -> Path:
    path = Path(git_text(repository, "rev-parse", "--git-path", "index"))
    return path if path.is_absolute() else repository / path


def worktree_snapshot(repository: Path) -> dict[str, Any]:
    index = index_path(repository)
    metadata = index.stat()
    status = git(repository, "status", "--porcelain=v2", "--untracked-files=all", "-z")
    return {
        "status": status,
        "index_sha256": hashlib.sha256(index.read_bytes()).hexdigest(),
        "index_mtime_ns": metadata.st_mtime_ns,
    }


def all_worktree_snapshots(worktrees: dict[str, Path]) -> dict[str, dict[str, Any]]:
    return {label: worktree_snapshot(repository) for label, repository in worktrees.items()}


def reserve_local_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.bind(("127.0.0.1", 0))
        return int(listener.getsockname()[1])


def wait_for_server(server: subprocess.Popen[bytes], base_url: str) -> None:
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        if server.poll() is not None:
            raise RuntimeError(f"Branchdock 网页服务提前退出，状态码为 {server.returncode}")
        try:
            with urlopen(base_url + "/", timeout=1) as response:
                if response.status == 200:
                    return
        except (OSError, URLError):
            time.sleep(0.1)
    raise RuntimeError("Branchdock 网页服务未能在时限内启动")


def assert_overlaps(payload: Any, worktree_a: Path, worktree_b: Path) -> None:
    if not isinstance(payload, list):
        raise AssertionError(f"overlaps API 应返回数组，实际为 {type(payload).__name__}")
    by_path = {item.get("path"): item for item in payload if isinstance(item, dict)}
    expected_paths = {TRACKED_SHARED, UNTRACKED_SHARED}
    if set(by_path) != expected_paths:
        raise AssertionError(f"重叠路径为 {sorted(by_path)}，预期为 {sorted(expected_paths)}")

    for path in expected_paths:
        entries = by_path[path].get("worktrees")
        if not isinstance(entries, list) or len(entries) != 2:
            raise AssertionError(f"{path} 应在两个工作区中重叠：{entries!r}")
        by_worktree = {entry.get("worktree_path"): entry for entry in entries if isinstance(entry, dict)}
        if set(by_worktree) != {str(worktree_a), str(worktree_b)}:
            raise AssertionError(f"{path} 工作区路径不匹配：{sorted(by_worktree)}")
        for entry in entries:
            if entry.get("branch") not in {BRANCH_A, BRANCH_B}:
                raise AssertionError(f"{path} 包含错误分支：{entry!r}")
            if path == TRACKED_SHARED and (not entry.get("unstaged") or entry.get("untracked")):
                raise AssertionError(f"{path} 的跟踪改动区域不匹配：{entry!r}")
            if path == UNTRACKED_SHARED and (not entry.get("untracked") or not entry.get("unstaged")):
                raise AssertionError(f"{path} 的未跟踪改动标记不匹配：{entry!r}")


def redact_browser_page(page: Any, replacements: dict[str, str]) -> None:
    entries = [[source, replacement] for source, replacement in replacements.items()]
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
        entries,
    )
    serialized = page.locator("html").evaluate("element => element.outerHTML")
    if any(source in serialized for source in replacements):
        raise AssertionError("截图页面脱敏后仍包含临时绝对路径")


def main() -> int:
    parser = argparse.ArgumentParser(description="验证跨工作区文件重叠 CLI、API 和浏览器界面")
    parser.add_argument(
        "--output-dir",
        type=Path,
        help="截图和 JSON 报告目录（默认保留在系统临时目录）",
    )
    arguments = parser.parse_args()

    repository_root = Path(__file__).resolve().parents[1]
    output_dir = arguments.output_dir.expanduser().resolve() if arguments.output_dir else Path(
        tempfile.mkdtemp(prefix="branchdock-worktree-overlaps-artifacts-")
    )
    output_dir.mkdir(parents=True, exist_ok=True)
    report_path = output_dir / "smoke-report.json"
    screenshot_path = output_dir / "overlapping-worktree-changes.png"
    result: dict[str, Any] = {"status": "running", "checks": [], "screenshots": [], "read_only_verified": False}
    server: subprocess.Popen[bytes] | None = None
    server_log = None
    browser = None
    failure: Exception | None = None

    with tempfile.TemporaryDirectory(prefix="branchdock-worktree-overlaps-") as temporary_name:
        temporary = Path(temporary_name).resolve()
        repository = temporary / "fixture repository"
        worktree_a = temporary / "linked worktree A"
        worktree_b = temporary / "linked worktree B"
        binary = temporary / "branchdock"
        web_binary = temporary / "branchdock-web"
        worktrees = {"main": repository, "worktree_a": worktree_a, "worktree_b": worktree_b}
        replacements = {
            str(temporary): "<temporary>",
            str(repository): "<main-worktree>",
            str(worktree_a): "<worktree-a>",
            str(worktree_b): "<worktree-b>",
        }

        try:
            missing = [name for name in ("git", "go") if shutil.which(name) is None]
            if missing:
                raise RuntimeError("缺少必需命令：" + ", ".join(missing))
            try:
                from playwright.sync_api import Error as PlaywrightError
                from playwright.sync_api import sync_playwright
            except ImportError:
                raise RuntimeError("缺少 Playwright Python 包；脚本不会安装 Python 包或浏览器") from None

            os.environ.setdefault("PLAYWRIGHT_BROWSERS_PATH", "/root/.cache/ms-playwright")
            create_fixture(repository, worktree_a, worktree_b)
            result["checks"].append("created real main and linked worktrees with tracked and untracked changes")

            build = run(["go", "build", "-o", binary, "./cmd/branchdock"], cwd=repository_root, timeout=120)
            if build.returncode:
                raise RuntimeError("构建 branchdock 失败：" + build.stderr.decode("utf-8", errors="replace"))
            web_build = run(["go", "build", "-o", web_binary, "."], cwd=repository_root, timeout=120)
            if web_build.returncode:
                raise RuntimeError("构建 Branchdock 管理台失败：" + web_build.stderr.decode("utf-8", errors="replace"))
            before = all_worktree_snapshots(worktrees)
            result["checks"].append("built the CLI and source-management web binaries; captured all worktree snapshots")

            cli_result = run([binary, "worktree", "overlaps", "--root", repository, "--json"])
            cli_payload = json.loads(cli_result.stdout.decode("utf-8"))
            assert_overlaps(cli_payload, worktree_a, worktree_b)
            if TRACKED_SOLO in {item.get("path") for item in cli_payload}:
                raise AssertionError("single-worktree-only change was incorrectly reported as overlap")
            cli_text_result = run([binary, "worktree", "overlaps", "--root", repository])
            cli_text = cli_text_result.stdout.decode("utf-8", errors="replace")
            for expected in (TRACKED_SHARED, UNTRACKED_SHARED, BRANCH_A, BRANCH_B, "未跟踪"):
                if expected not in cli_text:
                    raise AssertionError(f"正式 CLI 文本输出缺少 {expected!r}：{cli_text}")
            result["cli_output"] = redact_text(cli_text, replacements)
            after_cli = all_worktree_snapshots(worktrees)
            if after_cli != before:
                raise AssertionError("CLI 查询改变了 Git status 或索引")
            result["checks"].append("正式 CLI 文本输出跟踪及未跟踪重叠、排除单点改动，且保持只读")

            port = reserve_local_port()
            server_log = tempfile.TemporaryFile()
            server = subprocess.Popen(
                [web_binary, "serve", "--repo", repository, "--addr", f"127.0.0.1:{port}"],
                stdout=server_log,
                stderr=subprocess.STDOUT,
                env=command_environment(),
            )
            base_url = f"http://127.0.0.1:{port}"
            wait_for_server(server, base_url)
            with urlopen(base_url + "/api/worktrees/overlaps", timeout=15) as response:
                if response.status != 200:
                    raise AssertionError(f"overlaps API 返回 HTTP {response.status}")
                api_payload = json.loads(response.read().decode("utf-8"))
            assert_overlaps(api_payload, worktree_a, worktree_b)
            if all_worktree_snapshots(worktrees) != before:
                raise AssertionError("overlaps API 查询改变了 Git status 或索引")
            result["web_result"] = {
                "首页状态": 200,
                "接口": "GET /api/worktrees/overlaps",
                "重叠路径": sorted(item["path"] for item in api_payload),
            }
            result["checks"].append("GET /api/worktrees/overlaps returns expected paths without changing Git state")

            page_errors: list[str] = []
            console_errors: list[str] = []
            server_errors: list[int] = []
            with sync_playwright() as playwright:
                try:
                    browser = playwright.chromium.launch(headless=True)
                except PlaywrightError as error:
                    raise RuntimeError(
                        "无法启动现有 Playwright Chromium；脚本不会下载或安装浏览器"
                    ) from error
                page = browser.new_page(viewport={"width": 1440, "height": 1100}, device_scale_factor=1)
                page.on("pageerror", lambda error: page_errors.append(str(error)))
                page.on(
                    "console",
                    lambda message: console_errors.append(message.text) if message.type == "error" else None,
                )
                page.on("response", lambda response: server_errors.append(response.status) if response.status >= 500 else None)
                response = page.goto(base_url + "/", wait_until="domcontentloaded", timeout=20000)
                if response is None or response.status != 200:
                    raise AssertionError("Branchdock 网页首页加载失败")

                tracked_overlap = page.locator("#worktree-overlaps article.preview-file").filter(
                    has_text=TRACKED_SHARED
                )
                tracked_overlap.wait_for(timeout=20000)
                if tracked_overlap.count() != 1:
                    raise AssertionError("网页中跟踪文件重叠条目数量不是 1")
                diff_control = tracked_overlap.locator("button[data-overlap-file-index]").first
                if not diff_control.count():
                    raise AssertionError("网页没有提供打开重叠文件差异的操作")
                with page.expect_response(
                    lambda item: urlparse(item.url).path == "/api/worktrees/file-diff"
                    and parse_qs(urlparse(item.url).query).get("file") == [TRACKED_SHARED]
                    and parse_qs(urlparse(item.url).query).get("path") == [str(worktree_a)]
                ) as diff_response_info:
                    diff_control.click()
                diff_response = diff_response_info.value
                if diff_response.status != 200:
                    raise AssertionError(f"文件差异 API 返回 HTTP {diff_response.status}")
                diff_payload = diff_response.json()
                if "change from worktree A" not in diff_payload.get("diff", ""):
                    raise AssertionError("网页打开的差异没有使用 worktree A 的文件内容")
                page.get_by_text("change from worktree A", exact=False).wait_for(timeout=15000)
                result["web_result"].update(
                    {
                        "重叠文件操作": "查看实际差异",
                        "差异接口": "GET /api/worktrees/file-diff",
                        "差异状态": diff_response.status,
                        "差异包含目标工作区内容": True,
                    }
                )
                result["checks"].append("Playwright opens the overlap and its linked-worktree file diff")

                redact_browser_page(page, replacements)
                page.screenshot(path=str(screenshot_path), full_page=True, animations="disabled")
                result["screenshots"].append(screenshot_path.name)
                if page_errors:
                    raise AssertionError("页面 JavaScript 报错：" + "; ".join(page_errors))
                if console_errors:
                    raise AssertionError("浏览器控制台错误：" + "; ".join(console_errors))
                if server_errors:
                    raise AssertionError("网页服务返回 5xx：" + ", ".join(map(str, server_errors)))
                browser.close()
                browser = None

            after_browser = all_worktree_snapshots(worktrees)
            if after_browser != before:
                raise AssertionError("浏览器/API 查询改变了 Git status 或索引")
            result["read_only_verified"] = True
            result["checks"].append("all CLI, HTTP, and browser queries preserve worktree status and index bytes/mtime")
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
            result["status"] = "failed" if failure else "passed"
            if failure is not None:
                result["error"] = str(failure).replace(str(temporary), "<temporary>")
            report_path.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    print(f"报告：{report_path}")
    if result["screenshots"]:
        print(f"截图：{screenshot_path.name}（位于报告目录）")
    if failure:
        print(f"失败：{result['error']}")
        return 1
    print("通过：跨工作区重叠 CLI、API、浏览器和只读检查全部完成。")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
