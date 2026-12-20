#!/usr/bin/env python3
"""用真实浏览器复验工作区概览、状态及未提交文件详情。"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import shlex
import socket
import subprocess
import tempfile
import time
from pathlib import Path
from urllib.parse import parse_qs, urlparse
from urllib.request import urlopen


def verify(actual: object, expected: object, label: str) -> None:
    if actual != expected:
        raise AssertionError(f"{label}：预期 {expected!r}，实际 {actual!r}")


def snapshot(directory: Path) -> dict[str, str]:
    result = {}
    for path in sorted(directory.rglob("*")):
        if path.is_file():
            result[path.relative_to(directory).as_posix()] = (
                f"{path.stat().st_mode}:" + hashlib.sha256(path.read_bytes()).hexdigest()
            )
    return result


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, add_help=False)
    parser.add_argument("-h", "--help", action="help", help="显示帮助并退出")
    parser.add_argument("--output-dir", type=Path, help="保存日志、报告和截图的目录")
    parser._optionals.title = "选项"
    arguments = parser.parse_args()
    source = Path(__file__).resolve().parents[1]
    output = arguments.output_dir or Path(tempfile.mkdtemp(prefix="branchdock-workspace-report-"))
    output = output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    temporary = tempfile.TemporaryDirectory(prefix="branchdock-workspace-recovery-")
    fixture = Path(temporary.name).resolve()
    repository = fixture / "主工作区 #1"
    clean = fixture / "干净工作区"
    dirty = fixture / "有改动工作区"
    binary = fixture / "branchdock"
    replacements = {
        str(repository): "<临时主工作区>",
        str(clean): "<临时干净工作区>",
        str(dirty): "<临时改动工作区>",
        str(fixture): "<临时目录>",
        str(source): "<源码目录>",
    }
    environment = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
    environment.update(
        GIT_CONFIG_NOSYSTEM="1",
        GIT_CONFIG_GLOBAL=os.devnull,
        GIT_OPTIONAL_LOCKS="0",
        GIT_TERMINAL_PROMPT="0",
        GIT_AUTHOR_NAME="工作区冒烟测试",
        GIT_AUTHOR_EMAIL="workspace-smoke@example.invalid",
        GIT_COMMITTER_NAME="工作区冒烟测试",
        GIT_COMMITTER_EMAIL="workspace-smoke@example.invalid",
    )
    result = {"status": "failed", "checks": [], "browser_errors": [], "screenshots": []}
    messages = []
    server = None
    browser_runtime_dir = None
    before = None

    def redact(message: str) -> str:
        for original, replacement in replacements.items():
            message = message.replace(original, replacement)
        return message

    def log(message: str) -> None:
        message = redact(message)
        messages.append(message)
        print(message, flush=True)

    def checked(label: str) -> None:
        result["checks"].append(label)
        log("通过：" + label)

    def run(*command: str | Path, cwd: Path = source, allowed: tuple[int, ...] = (0,)) -> str:
        argv = [str(argument) for argument in command]
        log("$ " + shlex.join(argv))
        completed = subprocess.run(
            argv, cwd=cwd, env=environment, capture_output=True, timeout=180
        )
        stdout = completed.stdout.decode("utf-8", errors="replace")
        stderr = completed.stderr.decode("utf-8", errors="replace")
        log(f"退出码：{completed.returncode}\n{stdout}{stderr}".rstrip())
        if completed.returncode not in allowed:
            raise RuntimeError("命令执行失败：" + shlex.join(argv))
        return stdout

    def git(worktree: Path, *command: str, allowed: tuple[int, ...] = (0,)) -> str:
        return run("git", "--no-optional-locks", "-C", worktree, *command, allowed=allowed)

    try:
        from playwright.sync_api import expect, sync_playwright

        run("git", "init", "--quiet", "--initial-branch=main", repository)
        git(repository, "config", "core.hooksPath", os.devnull)
        git(repository, "config", "commit.gpgsign", "false")
        git(repository, "config", "core.autocrlf", "false")
        for filename in ("已暂存.txt", "未暂存.txt"):
            (repository / filename).write_text("基础内容\n", encoding="utf-8")
        git(repository, "add", ".")
        git(repository, "commit", "--quiet", "-m", "建立工作区概览复验基线")
        git(repository, "worktree", "add", "--quiet", "-b", "feature/clean", str(clean))
        git(repository, "worktree", "add", "--quiet", "-b", "feature/dirty", str(dirty))
        (dirty / "已暂存.txt").write_text("基础内容\n已暂存内容\n", encoding="utf-8")
        git(dirty, "add", "已暂存.txt")
        (dirty / "未暂存.txt").write_text("基础内容\n未暂存内容\n", encoding="utf-8")
        (dirty / "新文件.txt").write_text("未跟踪内容\n", encoding="utf-8")
        paths = (repository, clean, dirty)
        listed = git(repository, "worktree", "list", "--porcelain", "-z")
        verify(
            {field[9:] for field in listed.split("\0") if field.startswith("worktree ")},
            {str(path) for path in paths},
            "真实 Git 工作树集合",
        )
        expected = {}
        for path in paths:
            expected[str(path)] = {
                "branch": git(path, "branch", "--show-current").strip(),
                "dirty": bool(git(path, "status", "--porcelain=v1", "-z")),
                "main": path == repository,
                "current": path == dirty,
            }
        verify([expected[str(path)]["dirty"] for path in paths], [False, False, True], "Git 脏状态")
        checked("已创建主工作区、干净工作区及含三类改动的真实关联工作区")
        run("go", "build", "-o", binary, "./cmd/branchdock")
        before = snapshot(fixture)
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            address = "127.0.0.1:" + str(listener.getsockname()[1])
        base_url = "http://" + address
        replacements[base_url] = "<本机服务>"
        replacements[address] = "<本机地址>"
        command = [str(binary), "web", "--root", str(dirty), "--addr", address]
        log("$ " + shlex.join(command))
        with (output / "server.log").open("w", encoding="utf-8") as server_log:
            server = subprocess.Popen(command, cwd=source, env=environment, stdout=server_log, stderr=server_log)
            deadline = time.monotonic() + 30
            while True:
                if server.poll() is not None:
                    raise RuntimeError("网页服务提前退出，请查看 server.log")
                try:
                    with urlopen(base_url + "/", timeout=1) as response:
                        verify(response.status, 200, "首页 HTTP 状态")
                    break
                except OSError:
                    if time.monotonic() >= deadline:
                        raise RuntimeError("等待网页服务启动超时") from None
                    time.sleep(0.1)

            browser_runtime_dir = tempfile.TemporaryDirectory(
                prefix="bd-", dir=tempfile.gettempdir()
            )
            previous_cwd = Path.cwd()
            try:
                os.chdir(browser_runtime_dir.name)
                with sync_playwright() as runtime:
                    executable = os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH", "").strip()
                    executable = executable or runtime.chromium.executable_path
                    if not Path(executable).is_file():
                        raise RuntimeError("未找到已有 Chromium，请设置 PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH；脚本不会下载浏览器")
                    browser_environment = {**environment, "TMPDIR": "."}
                    browser = runtime.chromium.launch(
                        headless=True,
                        executable_path=executable,
                        env=browser_environment,
                    )
                    page = browser.new_page(viewport={"width": 1440, "height": 1100}, device_scale_factor=1)
                    page.on("pageerror", lambda error: result["browser_errors"].append(str(error)))
                    page.on("console", lambda message: result["browser_errors"].append(message.text) if message.type == "error" else None)
                    page.on("response", lambda response: result["browser_errors"].append(f"HTTP {response.status} {response.url}") if response.status >= 500 else None)
                    page.on("requestfailed", lambda request: result["browser_errors"].append(f"请求失败：{request.url} {request.failure}"))
                    with page.expect_response(lambda response: urlparse(response.url).path == "/api/worktree-overview") as received:
                        page.goto(base_url, wait_until="networkidle")
                    verify(received.value.status, 200, "概览 API 状态")
                    payload = received.value.json()
                    verify(len(payload), 3, "概览 API 工作区数量")
                    verify({item["path"] for item in payload}, set(expected), "概览 API 工作区路径")
                    rows = page.locator("#worktree-overview-rows > tr")
                    expect(rows).to_have_count(3)
                    expect(page.locator("#worktree-overview-status")).to_have_text("共 3 个工作区。")
                    for item in payload:
                        state = expected[item["path"]]
                        for key, value in state.items():
                            verify(item[key], value, f"{item['branch']} 的 {key}")
                        row = rows.filter(has=page.locator("td:first-child code", has_text=item["path"]))
                        expect(row).to_have_count(1)
                        cells = row.locator("td")
                        expect(cells.nth(0).locator("code")).to_have_text(item["path"])
                        expect(cells.nth(1)).to_have_text(state["branch"])
                        expect(cells.nth(2)).to_have_text("有未提交改动" if state["dirty"] else "干净")
                        markers = cells.nth(5).locator(".worktree-marker")
                        expect(markers).to_have_text([label for key, label in (("main", "主工作区"), ("current", "当前工作区")) if state[key]])
                    checked("默认首页的三个工作区路径、分支、状态及主/当前标记与真实 Git 一致")

                    def open_files(path: Path, count: int) -> None:
                        row = rows.filter(has=page.locator("td:first-child code", has_text=str(path)))
                        with page.expect_response(lambda response: urlparse(response.url).path == "/api/worktrees/files") as files_response:
                            row.get_by_role("button", name="查看未提交文件", exact=True).click()
                        verify(files_response.value.status, 200, "文件列表 API 状态")
                        verify(len(files_response.value.json()["files"]), count, "文件列表 API 数量")
                        expect(page.locator("#worktree-files-panel")).to_be_visible()
                        expect(page.locator("#worktree-files-workspace")).to_have_text("工作区：" + str(path))
                        expect(page.locator("#worktree-files-status")).to_have_text(f"已读取 {count} 个状态条目；同一文件在不同区域分别显示。")

                    open_files(clean, 0)
                    expect(page.locator(".worktree-file-entry")).to_have_count(0)
                    page.locator("#worktree-files-back").click()
                    expect(page.locator("#worktree-files-panel")).to_be_hidden()
                    open_files(dirty, 3)
                    groups = page.locator("#worktree-files-list .worktree-files-group")
                    expect(groups).to_have_count(3)
                    areas = (("已暂存（staged）", "staged", "已暂存.txt", "已暂存内容"), ("未暂存（unstaged）", "unstaged", "未暂存.txt", "未暂存内容"), ("未跟踪（untracked）", "untracked", "新文件.txt", "未跟踪内容"))
                    for index, (label, area, filename, content) in enumerate(areas):
                        group = groups.nth(index)
                        expect(group.locator("h3")).to_have_text(label + "（1）")
                        expect(group.locator("summary code")).to_have_text(filename)
                        with page.expect_response(lambda response: urlparse(response.url).path == "/api/worktrees/file-diff") as diff_response:
                            group.locator("summary").click()
                        response = diff_response.value
                        verify(response.status, 200, "文件差异 API 状态")
                        verify(parse_qs(urlparse(response.url).query), {"path": [str(dirty)], "area": [area], "file": [filename]}, "差异请求参数")
                        body = response.json()
                        verify((body["path"], body["area"]), (filename, area), "差异文件和区域")
                        if area == "untracked":
                            verify((dirty / filename).read_text(encoding="utf-8"), content + "\n", "未跟踪文件内容")
                        else:
                            options = ["--cached"] if area == "staged" else []
                            original = git(dirty, "diff", "--no-ext-diff", "--no-color", "--binary", "--find-renames", *options, "--", filename)
                            verify(body["diff"], original, "网页 API 与真实 Git 差异")
                        expect(group.locator("pre")).to_have_text(body["diff"])
                        expect(group.locator("pre")).to_contain_text("+" + content)
                    checked("干净及改动工作区详情可进入，三类文件与真实差异正确显示")
                    with page.expect_response(lambda response: urlparse(response.url).path == "/api/worktrees/files") as refreshed:
                        page.locator("#worktree-files-refresh").click()
                    verify(refreshed.value.status, 200, "刷新文件列表状态")
                    expect(page.locator(".worktree-file-entry")).to_have_count(3)
                    expect(page.locator("#worktree-files-status")).to_contain_text("已读取 3 个状态条目")
                    page.locator("#worktree-files-back").click()
                    expect(page.locator("#worktree-files-panel")).to_be_hidden()
                    expect(page.locator("#worktree-overview-status")).to_have_text("已返回工作区列表。")
                    open_files(dirty, 3)
                    checked("刷新、返回概览及再次进入详情均可用")
                    page.wait_for_load_state("networkidle")
                    verify(result["browser_errors"], [], "浏览器脚本、控制台、网络及 HTTP 5xx 错误")
                    checked("浏览器无脚本错误、控制台错误、失败请求或 HTTP 5xx")
                    page.evaluate(
                        """replacements => {
                          const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
                          while (walker.nextNode()) {
                            for (const [source, replacement] of replacements)
                              walker.currentNode.textContent = walker.currentNode.textContent.split(source).join(replacement);
                          }
                          for (const element of document.body.querySelectorAll('*')) {
                            for (const attribute of Array.from(element.attributes)) {
                              for (const [source, replacement] of replacements)
                                element.setAttribute(attribute.name, element.getAttribute(attribute.name).split(source).join(replacement));
                            }
                          }
                        }""",
                        list(replacements.items()),
                    )
                    for selector, filename in ((".worktree-overview", "overview.png"), ("#worktree-files-panel", "details.png")):
                        page.locator(selector).screenshot(path=str(output / filename), animations="disabled")
                        result["screenshots"].append(filename)
                    verify(result["browser_errors"], [], "截图期间浏览器错误")
                    browser.close()
            finally:
                os.chdir(previous_cwd)
        result["status"] = "passed"
    except Exception as error:
        result["error"] = redact(str(error))
        log("失败：" + str(error))
    finally:
        if server is not None and server.poll() is None:
            server.terminate()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait(timeout=5)
        result["server_stopped"] = server is None or server.poll() is not None
        if before is not None:
            after = snapshot(fixture)
            result["fixture_unchanged"] = before == after
            result["snapshot_before"] = hashlib.sha256(json.dumps(before, sort_keys=True).encode()).hexdigest()
            result["snapshot_after"] = hashlib.sha256(json.dumps(after, sort_keys=True).encode()).hexdigest()
            if before != after:
                result["status"] = "failed"
                result["error"] = "网页读取改变了临时 Git 仓库、索引或文件"
                log("失败：" + result["error"])
            else:
                checked("网页读取前后全部临时 Git 数据、索引和工作区文件保持不变")
        temporary.cleanup()
        result["temporary_data_removed"] = not fixture.exists()
        if browser_runtime_dir is not None:
            browser_runtime_path = Path(browser_runtime_dir.name)
            browser_runtime_dir.cleanup()
            result["browser_runtime_data_removed"] = not browser_runtime_path.exists()
        else:
            result["browser_runtime_data_removed"] = True
        server_log = output / "server.log"
        if server_log.exists():
            server_log.write_text(redact(server_log.read_text(encoding="utf-8")), encoding="utf-8")
        result["browser_errors"] = [redact(message) for message in result["browser_errors"]]
        log("已停止自建服务并清理临时仓库。")
        (output / "smoke-report.json").write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        (output / "smoke.log").write_text("\n".join(messages) + "\n", encoding="utf-8")
    print(f"报告目录：{output}", flush=True)
    print("工作区概览浏览器复验通过。" if result["status"] == "passed" else "工作区概览浏览器复验失败。", flush=True)
    return 0 if result["status"] == "passed" else 1


if __name__ == "__main__":
    raise SystemExit(main())
