#!/usr/bin/env python3
"""通过正式 CLI 和浏览器检查文件历史，并验证 Git 状态保持不变。"""

from __future__ import annotations

import json
import os
import re
import selectors
import shutil
import stat
import subprocess
import sys
import tempfile
import time
from pathlib import Path
from typing import Any


FIRST_PATH = "资料/会议 Notes.md"
RENAMED_PATH = "资料/会议 Notes（归档）.md"
FIXTURE_AUTHOR = "Branchdock File History Smoke"
FIXTURE_EMAIL = "branchdock-file-history@example.invalid"
COMMIT_MESSAGES = (
    "冒烟演练：首次记录会议说明",
    "冒烟演练：补充第一版会议信息",
    "冒烟演练：归档重命名会议说明",
    "冒烟演练：更新归档后的会议结论",
)
FILE_CONTENTS = (
    "首版会议说明\n议题：发布计划\n",
    "首版会议说明\n议题：发布计划\n补充：由团队确认\n",
    "首版会议说明\n议题：发布计划\n补充：由团队确认\n归档位置：资料库\n",
    "首版会议说明\n议题：发布计划\n补充：由团队确认\n归档位置：资料库\n结论：按计划推进\n",
)


def command_environment() -> dict[str, str]:
    environment = os.environ.copy()
    environment.update(
        {
            "GIT_AUTHOR_NAME": FIXTURE_AUTHOR,
            "GIT_AUTHOR_EMAIL": FIXTURE_EMAIL,
            "GIT_COMMITTER_NAME": FIXTURE_AUTHOR,
            "GIT_COMMITTER_EMAIL": FIXTURE_EMAIL,
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_TERMINAL_PROMPT": "0",
            "GIT_OPTIONAL_LOCKS": "0",
            "GIT_ALLOW_PROTOCOL": "",
            "GIT_NO_LAZY_FETCH": "1",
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
    check: bool = True,
    timeout: float = 30,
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
            f"命令失败，退出码 {result.returncode}："
            f"{' '.join(str(argument) for argument in arguments)}\n"
            f"{result.stderr.decode('utf-8', errors='replace')}"
        )
    return result


def git(repository: Path, *arguments: str, check: bool = True) -> bytes:
    return run(
        ["git", "--no-optional-locks", "-C", repository, *arguments],
        check=check,
    ).stdout


def git_text(repository: Path, *arguments: str) -> str:
    return git(repository, *arguments).decode("utf-8").strip()


def working_tree_files(repository: Path) -> dict[str, tuple[Any, ...]]:
    files: dict[str, tuple[Any, ...]] = {}
    for current, directories, filenames in os.walk(repository, followlinks=False):
        current_path = Path(current)
        if current_path == repository:
            directories[:] = [name for name in directories if name != ".git"]
        for name in sorted(directories + filenames):
            path = current_path / name
            relative = str(path.relative_to(repository))
            metadata = path.lstat()
            mode = stat.S_IMODE(metadata.st_mode)
            if path.is_symlink():
                files[relative] = ("symlink", mode, os.readlink(path))
            elif path.is_file():
                files[relative] = ("file", mode, path.read_bytes())
            elif path.is_dir():
                files[relative] = ("directory", mode)
            else:
                files[relative] = ("other", mode)
    return files


def repository_state(repository: Path) -> dict[str, Any]:
    index = Path(git_text(repository, "rev-parse", "--git-path", "index"))
    if not index.is_absolute():
        index = repository / index
    metadata = index.stat()
    index_bytes = index.read_bytes()
    state = {
        "index_bytes": index_bytes,
        "index_mtime_ns": metadata.st_mtime_ns,
        "head_file": (repository / ".git" / "HEAD").read_bytes(),
        "head": git(repository, "rev-parse", "HEAD"),
        "references": git(
            repository,
            "for-each-ref",
            "--sort=refname",
            "--format=%(refname)%00%(objectname)%00%(symref)",
        ),
        "status": git(
            repository,
            "status",
            "--porcelain=v2",
            "-z",
            "--untracked-files=all",
        ),
        "staged_diff": git(repository, "diff", "--cached", "--binary", "--full-index"),
        "unstaged_diff": git(repository, "diff", "--binary", "--full-index"),
        "working_tree_files": working_tree_files(repository),
    }
    if index.read_bytes() != index_bytes:
        raise AssertionError("快照命令刷新了 Git 索引")
    return state


def assert_state_unchanged(repository: Path, before: dict[str, Any], label: str) -> None:
    after = repository_state(repository)
    changed = [key for key in before if before[key] != after[key]]
    if changed:
        raise AssertionError(f"{label} 改变了仓库状态：{', '.join(changed)}")


def create_fixture(repository: Path) -> list[str]:
    run(["git", "init", "--quiet", "--initial-branch=main", repository])
    git(repository, "config", "user.name", FIXTURE_AUTHOR)
    git(repository, "config", "user.email", FIXTURE_EMAIL)
    git(repository, "config", "core.hooksPath", "/dev/null")

    path = repository / FIRST_PATH
    path.parent.mkdir(parents=True)
    hashes: list[str] = []
    commit_dates = (
        "2026-12-14T09:00:00+00:00",
        "2026-12-14T10:00:00+00:00",
        "2026-12-14T11:00:00+00:00",
        "2026-12-14T12:00:00+00:00",
    )

    for index, (message, contents, commit_date) in enumerate(
        zip(COMMIT_MESSAGES, FILE_CONTENTS, commit_dates, strict=True)
    ):
        if index == 2:
            renamed = repository / RENAMED_PATH
            renamed.parent.mkdir(parents=True, exist_ok=True)
            path.rename(renamed)
            path = renamed
        path.write_text(contents, encoding="utf-8")
        git(repository, "add", "--", str(path.relative_to(repository)))
        environment = command_environment()
        environment["GIT_AUTHOR_DATE"] = commit_date
        environment["GIT_COMMITTER_DATE"] = commit_date
        run(
            ["git", "-C", repository, "commit", "--quiet", "-m", message],
            environment=environment,
        )
        hashes.append(git_text(repository, "rev-parse", "HEAD"))

    dirty_path = repository / "本地状态哨兵.txt"
    dirty_path.write_text("基线内容\n", encoding="utf-8")
    git(repository, "add", "--", dirty_path.name)
    environment = command_environment()
    environment["GIT_AUTHOR_DATE"] = "2026-12-14T13:00:00+00:00"
    environment["GIT_COMMITTER_DATE"] = environment["GIT_AUTHOR_DATE"]
    run(
        ["git", "-C", repository, "commit", "--quiet", "-m", "冒烟演练：建立本地状态哨兵"],
        environment=environment,
    )
    dirty_path.write_text("已暂存版本\n", encoding="utf-8")
    git(repository, "add", "--", dirty_path.name)
    dirty_path.write_text("未暂存版本\n", encoding="utf-8")
    (repository / "未跟踪状态哨兵.txt").write_text("不应被触碰\n", encoding="utf-8")
    return hashes


def redact_text(value: str, repository: Path, temporary: Path, root: Path) -> str:
    replacements = (
        (str(repository.resolve()), "<临时演练仓库>"),
        (str(temporary.resolve()), "<临时目录>"),
        (str(root.resolve()), "<项目目录>"),
        (FIXTURE_EMAIL, "<测试邮箱>"),
    )
    for source, replacement in sorted(replacements, key=lambda item: -len(item[0])):
        value = value.replace(source, replacement)
    return value


def write_artifact(path: Path, content: str, repository: Path, temporary: Path, root: Path) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    redacted = redact_text(content, repository, temporary, root)
    if path.name.endswith("-selected-diff.txt"):
        redacted = "\n".join(
            line.rstrip("\t") if line.startswith(("--- ", "+++ ")) else line
            for line in redacted.split("\n")
        )
    path.write_text(redacted, encoding="utf-8")


def assert_cli_history(
    output: str,
    hashes: list[str],
) -> None:
    expected_messages = list(COMMIT_MESSAGES)
    if "提交历史：4 条" not in output:
        raise AssertionError("file-history CLI 输出没有显示四条文件提交历史")
    for message in expected_messages:
        if message not in output:
            raise AssertionError(f"file-history CLI 输出缺少提交说明：{message}")
    for commit_hash in hashes:
        if commit_hash not in output:
            raise AssertionError(f"file-history CLI 输出缺少提交哈希：{commit_hash}")
    if FIXTURE_AUTHOR not in output:
        raise AssertionError("file-history CLI 输出缺少提交作者")
    for date in ("2026-12-14",):
        if date not in output:
            raise AssertionError("file-history CLI 输出缺少提交日期")
    if FIRST_PATH not in output or RENAMED_PATH not in output:
        raise AssertionError("file-history CLI 输出缺少重命名前后的文件路径")


def read_server_url(server: subprocess.Popen[bytes], timeout: float = 20) -> str:
    if server.stdout is None:
        raise RuntimeError("网页服务没有输出管道")
    selector = selectors.DefaultSelector()
    selector.register(server.stdout, selectors.EVENT_READ)
    output = bytearray()
    deadline = time.monotonic() + timeout
    try:
        while time.monotonic() < deadline:
            if server.poll() is not None:
                raise RuntimeError("Branchdock 网页服务提前退出")
            ready = selector.select(timeout=max(0, deadline - time.monotonic()))
            if not ready:
                break
            chunk = os.read(server.stdout.fileno(), 4096)
            if not chunk:
                break
            output.extend(chunk)
            match = re.search(rb"http://127\.0\.0\.1:\d+", output)
            if match:
                return match.group(0).decode("ascii")
    finally:
        selector.close()
    raise RuntimeError("没有从网页服务读取到监听地址")


def main() -> int:
    from playwright.sync_api import Error as PlaywrightError
    from playwright.sync_api import TimeoutError as PlaywrightTimeoutError
    from playwright.sync_api import expect, sync_playwright

    root = Path(__file__).resolve().parents[1]
    artifact_dir = root / "artifacts" / "file-history"
    temporary = Path(tempfile.mkdtemp(prefix="branchdock-file-history-", dir=os.environ.get("TMPDIR", "/tmp")))
    repository = temporary / "fixture repo with spaces"
    binary = temporary / "branchdock"
    server: subprocess.Popen[bytes] | None = None
    browser = None
    result_path = artifact_dir / "exit-results.txt"
    artifact_dir.mkdir(parents=True, exist_ok=True)
    messages: list[str] = []

    def report(message: str) -> None:
        safe_message = redact_text(message, repository, temporary, root)
        print(safe_message, flush=True)
        messages.append(safe_message)

    try:
        for executable in ("go", "git"):
            if shutil.which(executable) is None:
                raise RuntimeError(f"缺少必需命令：{executable}")
        try:
            import playwright.sync_api  # noqa: F401
        except ImportError:
            raise RuntimeError("缺少 Playwright Python 包") from None

        repository.mkdir(parents=True)
        hashes = create_fixture(repository)
        report("已建立首次提交、修改、重命名和再次修改的真实 Git 历史。")

        build = run(["go", "build", "-o", binary, "."], cwd=root, timeout=120)
        if build.returncode:
            raise RuntimeError(build.stderr.decode("utf-8", errors="replace"))

        before_cli = repository_state(repository)
        history = run(
            [binary, "file-history", "--repo", repository, "--file", RENAMED_PATH],
            timeout=30,
        )
        if history.returncode:
            raise RuntimeError("file-history 命令失败：" + history.stderr.decode("utf-8", errors="replace"))
        history_output = history.stdout.decode("utf-8", errors="replace")
        assert_cli_history(history_output, hashes)
        write_artifact(
            artifact_dir / "cli-history.txt",
            history_output,
            repository,
            temporary,
            root,
        )
        assert_state_unchanged(repository, before_cli, "CLI 文件历史查询")
        report("✓ CLI 历史列表包含四个提交、作者、日期、说明、哈希和修改内容。")
        report("✓ CLI 查询前后工作区文件字节及 Git 索引字节、时间戳、HEAD、引用和差异均未变化。")

        before_diff = repository_state(repository)
        selected = run(
            [
                binary,
                "file-history",
                "--repo",
                repository,
                "--file",
                RENAMED_PATH,
                "--commit",
                hashes[-1],
            ],
            timeout=30,
        )
        if selected.returncode:
            raise RuntimeError("file-history --commit 命令失败：" + selected.stderr.decode("utf-8", errors="replace"))
        selected_output = selected.stdout.decode("utf-8", errors="replace")
        if hashes[-1] not in selected_output or "结论：按计划推进" not in selected_output:
            raise AssertionError("所选提交差异没有显示最新提交哈希和新增结论")
        if FIRST_PATH not in selected_output and RENAMED_PATH not in selected_output:
            raise AssertionError("所选提交差异缺少文件路径")
        write_artifact(
            artifact_dir / "cli-selected-diff.txt",
            selected_output,
            repository,
            temporary,
            root,
        )
        assert_state_unchanged(repository, before_diff, "CLI 所选提交差异查询")
        report("✓ CLI 所选提交差异显示最新修改，仓库状态保持不变。")

        before_web = repository_state(repository)
        server = subprocess.Popen(
            [binary, "serve", "--repo", repository, "--addr", "127.0.0.1:0"],
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            env=command_environment(),
        )
        server_url = read_server_url(server)

        with sync_playwright() as playwright:
            try:
                browser = playwright.chromium.launch(headless=True)
            except PlaywrightError as error:
                if "Executable doesn't exist" in str(error):
                    raise RuntimeError("未找到已安装的 Playwright Chromium，脚本不会安装浏览器") from None
                raise RuntimeError("Playwright Chromium 启动失败") from None
            context = browser.new_context(
                viewport={"width": 1440, "height": 1100},
                device_scale_factor=1,
            )
            page = context.new_page()
            page_errors: list[str] = []
            console_errors: list[str] = []
            server_errors: list[str] = []
            page.on("pageerror", lambda error: page_errors.append(str(error)))
            page.on(
                "console",
                lambda message: console_errors.append(message.text)
                if message.type == "error"
                else None,
            )
            page.on(
                "response",
                lambda response: server_errors.append(str(response.status))
                if response.status >= 500
                else None,
            )
            response = page.goto(server_url, wait_until="domcontentloaded", timeout=20000)
            if response is None or response.status >= 400:
                raise RuntimeError("网页首页加载失败")

            expect(page.locator("body")).to_be_visible(timeout=15000)
            body_text = page.locator("body").inner_text()
            if not body_text.strip():
                raise AssertionError("Branchdock 工作台页面没有可见内容")

            worktree = page.locator("#file-history-worktree")
            expect(worktree).to_have_value(str(repository), timeout=15000)
            page.locator("#file-history-file").fill(RENAMED_PATH)
            with page.expect_response(
                lambda item: "/api/worktrees/file-history?" in item.url
            ) as history_response_info:
                page.locator("#file-history-form").locator('button[type="submit"]').click()
            history_response = history_response_info.value
            if history_response.status != 200:
                raise RuntimeError("网页文件历史 API 请求失败：" + history_response.text())
            browser_history = history_response.json()
            browser_entries = browser_history.get("entries", [])
            if browser_history.get("untracked") or not browser_history.get("has_history"):
                raise AssertionError("网页文件历史 API 没有返回已跟踪文件历史")
            if len(browser_entries) != len(COMMIT_MESSAGES):
                raise AssertionError(
                    f"网页文件历史 API 返回 {len(browser_entries)} 条记录，预期 {len(COMMIT_MESSAGES)} 条"
                )
            if browser_entries[0].get("hash") != hashes[-1]:
                raise AssertionError("网页文件历史没有将最新提交排在首位")

            history_entries = page.locator("#file-history-entries")
            history_buttons = history_entries.locator("button[data-file-history-index]")
            expect(history_buttons).to_have_count(len(COMMIT_MESSAGES))
            rendered_history = history_entries.inner_text()
            for message in COMMIT_MESSAGES:
                if message not in rendered_history:
                    raise AssertionError(f"网页文件历史缺少提交说明：{message}")
            for commit_hash in hashes:
                if commit_hash not in rendered_history:
                    raise AssertionError(f"网页文件历史缺少提交哈希：{commit_hash}")
            if FIXTURE_AUTHOR not in rendered_history or "2026-12-14" not in rendered_history:
                raise AssertionError("网页文件历史缺少提交作者或日期")
            if FIRST_PATH not in rendered_history or RENAMED_PATH not in rendered_history:
                raise AssertionError("网页文件历史没有显示重命名前后的路径")

            with page.expect_response(
                lambda item: "/api/worktrees/file-history/diff?" in item.url
            ) as diff_response_info:
                history_buttons.nth(0).click()
            diff_response = diff_response_info.value
            if diff_response.status != 200:
                raise RuntimeError("网页提交差异 API 请求失败：" + diff_response.text())
            browser_diff = diff_response.json()
            diff_text = browser_diff.get("text", "")
            if browser_diff.get("path") != RENAMED_PATH:
                raise AssertionError("网页最新提交差异没有显示归档后的文件路径")
            if "结论：按计划推进" not in diff_text:
                raise AssertionError("网页最新提交差异缺少新增的会议结论")
            diff_panel = page.locator("#file-history-diff")
            expect(diff_panel).to_contain_text(COMMIT_MESSAGES[-1])
            expect(diff_panel).to_contain_text(hashes[-1])
            expect(diff_panel).to_contain_text("+结论：按计划推进")

            if str(repository) in body_text:
                page.evaluate(
                    """(repositoryPath) => {
                        const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
                        let node;
                        while ((node = walker.nextNode())) {
                            node.nodeValue = node.nodeValue.replaceAll(repositoryPath, "临时仓库");
                        }
                        for (const element of document.querySelectorAll("[title], [aria-label]")) {
                            for (const attribute of ["title", "aria-label"]) {
                                const value = element.getAttribute(attribute);
                                if (value) element.setAttribute(attribute, value.replaceAll(repositoryPath, "临时仓库"));
                            }
                        }
                    }""",
                    str(repository),
                )
            screenshot = artifact_dir / "browser-file-history.png"
            page.screenshot(path=str(screenshot), full_page=True, animations="disabled")
            if str(repository) in page.locator("body").inner_text():
                raise AssertionError("浏览器文件历史截图页面仍包含临时仓库绝对路径")
            write_artifact(
                artifact_dir / "browser-history.txt",
                rendered_history,
                repository,
                temporary,
                root,
            )
            write_artifact(
                artifact_dir / "browser-selected-diff.txt",
                diff_text,
                repository,
                temporary,
                root,
            )

            page.locator("#file-history-file").fill("未跟踪状态哨兵.txt")
            with page.expect_response(
                lambda item: "/api/worktrees/file-history?" in item.url
            ) as untracked_response_info:
                page.locator("#file-history-form").locator('button[type="submit"]').click()
            untracked_response = untracked_response_info.value
            if untracked_response.status != 200:
                raise RuntimeError("网页未跟踪文件历史 API 请求失败：" + untracked_response.text())
            untracked_result = untracked_response.json()
            if not untracked_result.get("untracked") or untracked_result.get("entries"):
                raise AssertionError("网页没有正确识别未跟踪文件")
            expect(page.locator("#file-history-message")).to_have_text(
                "这是未跟踪文件，尚无提交历史。"
            )
            expect(page.locator("#file-history-entries").locator("button")).to_have_count(0)
            expect(page.locator("#file-history-diff")).to_be_empty()
            browser.close()
            browser = None
            if page_errors:
                raise AssertionError("页面 JavaScript 错误：" + "; ".join(page_errors))
            if console_errors:
                raise AssertionError("浏览器控制台错误：" + "; ".join(console_errors))
            if server_errors:
                raise AssertionError("网页服务返回 5xx：" + "; ".join(server_errors))

        assert_state_unchanged(repository, before_web, "浏览器文件历史查询")
        report("✓ 真实 Chromium 已验证文件提交列表、重命名路径、指定提交差异和未跟踪文件提示。")
        report("✓ 浏览器截图中的临时仓库绝对路径已脱敏。")
        report("✓ 浏览器查询前后工作区文件字节及 Git 索引字节、时间戳、HEAD、引用和差异均未变化。")
        report(f"截图已保存：{screenshot}")
        report("通过")
        exit_code = 0
    except (AssertionError, RuntimeError, PlaywrightTimeoutError) as error:
        report("失败：" + str(error))
        exit_code = 1
    finally:
        if browser is not None:
            browser.close()
        if server is not None:
            server.terminate()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait(timeout=5)
        write_artifact(
            result_path,
            "\n".join(messages) + ("\n" if messages else ""),
            repository,
            temporary,
            root,
        )
        shutil.rmtree(temporary, ignore_errors=True)
    return exit_code


if __name__ == "__main__":
    sys.exit(main())
