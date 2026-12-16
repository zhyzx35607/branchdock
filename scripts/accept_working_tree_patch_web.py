#!/usr/bin/env python3
"""Exercise the working-tree patch UI against an isolated real Git repository."""

from __future__ import annotations

import argparse
import os
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
from datetime import datetime, timezone
from importlib.metadata import version
from pathlib import Path

from playwright.sync_api import sync_playwright


REPO_ROOT = Path(__file__).resolve().parents[1]
TRACKED_STAGED = "资料/已选中的暂存改动.txt"
UNSELECTED_STAGED = "资料/未选中的暂存改动.txt"
TRACKED_UNSTAGED = "资料/已选中的未暂存改动.txt"
UNSELECTED_UNSTAGED = "资料/未选中的未暂存改动.txt"
UNTRACKED = "资料/未跟踪文件.txt"


class Acceptance:
    def __init__(self, output_dir: Path) -> None:
        self.output_dir = output_dir
        self.log_file = (output_dir / "working-tree-patch-web.log").open(
            "w", encoding="utf-8"
        )

    def log(self, message: str) -> None:
        timestamp = datetime.now(timezone.utc).isoformat(timespec="seconds")
        line = f"{timestamp} {message}"
        print(line, flush=True)
        self.log_file.write(line + "\n")
        self.log_file.flush()

    def close(self) -> None:
        self.log_file.close()


def run(command: list[str], *, cwd: Path | None = None) -> bytes:
    result = subprocess.run(
        command,
        cwd=cwd,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    if result.returncode:
        raise RuntimeError(f"子进程失败，退出码 {result.returncode}")
    return result.stdout


def git(repository: Path, *args: str) -> bytes:
    return run(["git", "-C", str(repository), *args])


def snapshot(repository: Path) -> tuple[bytes, bytes, bytes, bytes, bytes]:
    index_path = Path(git(repository, "rev-parse", "--git-path", "index").decode().strip())
    if not index_path.is_absolute():
        index_path = repository / index_path
    return (
        git(repository, "rev-parse", "HEAD"),
        index_path.read_bytes(),
        git(repository, "status", "--porcelain=v2", "--untracked-files=all", "-z"),
        git(repository, "diff", "--cached", "--binary"),
        git(repository, "diff", "--binary"),
    )


def configure_fixture(repository: Path) -> str:
    repository.mkdir(parents=True)
    run(["git", "init", "--quiet", "--initial-branch=main", str(repository)])
    run(["git", "-C", str(repository), "config", "user.name", "Branchdock Acceptance"])
    run(["git", "-C", str(repository), "config", "user.email", "acceptance@example.invalid"])
    run(["git", "-C", str(repository), "config", "core.hooksPath", "/dev/null"])
    run(["git", "-C", str(repository), "config", "commit.gpgsign", "false"])
    (repository / "资料").mkdir()
    initial = {
        TRACKED_STAGED: "暂存基线\n",
        UNSELECTED_STAGED: "未选暂存基线\n",
        TRACKED_UNSTAGED: "未暂存基线\n",
        UNSELECTED_UNSTAGED: "未选未暂存基线\n",
    }
    for relative, content in initial.items():
        (repository / relative).write_text(content, encoding="utf-8")
    run(["git", "-C", str(repository), "add", "--", "."])
    run(["git", "-C", str(repository), "commit", "--quiet", "-m", "建立网页验收基线"])
    base = git(repository, "rev-parse", "HEAD").decode().strip()

    (repository / TRACKED_STAGED).write_text("暂存基线\n已选暂存内容\n", encoding="utf-8")
    (repository / UNSELECTED_STAGED).write_text("未选暂存基线\n排除暂存内容\n", encoding="utf-8")
    run(["git", "-C", str(repository), "add", "--", TRACKED_STAGED, UNSELECTED_STAGED])
    (repository / TRACKED_UNSTAGED).write_text("未暂存基线\n已选未暂存内容\n", encoding="utf-8")
    (repository / UNSELECTED_UNSTAGED).write_text("未选未暂存基线\n排除未暂存内容\n", encoding="utf-8")
    (repository / UNTRACKED).write_text("未跟踪数据不应进入补丁\n", encoding="utf-8")
    return base


def verify_download_and_apply(
    acceptance: Acceptance,
    source: str,
    selected_path: str,
    excluded_path: str,
    initial_excluded_content: str,
    expected_selected_content: str,
    downloaded_patch: Path,
    base_commit: str,
    source_repository: Path,
    temporary_dir: Path,
) -> None:
    patch = downloaded_patch.read_bytes()
    if patch.count(b"diff --git ") != 1:
        raise AssertionError(f"{source} 下载补丁包含非预期文件")

    target = temporary_dir / f"apply-{source}"
    run(["git", "clone", "--quiet", str(source_repository), str(target)])
    if git(target, "rev-parse", "HEAD").decode().strip() != base_commit:
        raise AssertionError(f"{source} 应用仓库不在共同基线")
    run(["git", "-C", str(target), "apply", "--check", "--binary", str(downloaded_patch)])
    run(["git", "-C", str(target), "apply", "--binary", str(downloaded_patch)])
    changed_paths = git(target, "diff", "--name-only", "-z")
    if changed_paths != f"{selected_path}\0".encode():
        raise AssertionError(f"{source} 补丁应用后的实际变更路径与选择不一致")
    if (target / selected_path).read_text(encoding="utf-8") != expected_selected_content:
        raise AssertionError(f"{source} 应用结果与选中内容不一致")
    if (target / excluded_path).read_text(encoding="utf-8") != initial_excluded_content:
        raise AssertionError(f"{source} 补丁改动了未选择文件")
    if (target / UNTRACKED).exists():
        raise AssertionError(f"{source} 补丁包含未跟踪文件")
    acceptance.log(f"PASS {source} 下载补丁可检查并应用；仅选中路径变更，未选与未跟踪文件排除")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--output-dir", type=Path, default=REPO_ROOT / "artifacts")
    args = parser.parse_args()
    args.output_dir.mkdir(parents=True, exist_ok=True)
    source_head = git(REPO_ROOT, "rev-parse", "HEAD").decode().strip()
    if git(REPO_ROOT, "status", "--porcelain").strip():
        print("失败：真实 Web 验收要求从干净提交启动", file=sys.stderr)
        return 1
    acceptance = Acceptance(args.output_dir)
    server = None
    server_output = None
    stage = "初始化"
    try:
        env = os.environ.copy()
        env.update(
            {
                "GIT_AUTHOR_NAME": "Branchdock Acceptance",
                "GIT_AUTHOR_EMAIL": "acceptance@example.invalid",
                "GIT_COMMITTER_NAME": "Branchdock Acceptance",
                "GIT_COMMITTER_EMAIL": "acceptance@example.invalid",
                "GIT_CONFIG_NOSYSTEM": "1",
                "GIT_CONFIG_GLOBAL": os.devnull,
                "GIT_OPTIONAL_LOCKS": "0",
                "GIT_TERMINAL_PROMPT": "0",
            }
        )
        acceptance.log(f"开始真实 Web 验收；Branchdock HEAD={source_head}；启动前工作区干净")
        acceptance.log(f"环境：Python {sys.version.split()[0]}；Playwright {version('playwright')}；{run(['git', '--version']).decode().strip()}；{run(['go', 'version']).decode().strip()}")

        with tempfile.TemporaryDirectory(prefix="branchdock-web-acceptance-") as temporary_root:
            temporary_dir = Path(temporary_root)
            source_repository = temporary_dir / "临时源仓库"
            stage = "建立隔离的真实 Git 仓库"
            base_commit = configure_fixture(source_repository)
            acceptance.log("创建真实临时 Git 仓库；准备两类已跟踪差异、未选文件和未跟踪文件")

            binary = temporary_dir / "branchdock"
            stage = "构建当前工作区程序"
            run(["go", "build", "-o", str(binary), "./cmd/branchdock"], cwd=REPO_ROOT)
            acceptance.log("PASS 使用当前工作区源码构建 branchdock")

            with socket.socket() as port_socket:
                port_socket.bind(("127.0.0.1", 0))
                port = port_socket.getsockname()[1]
            address = f"127.0.0.1:{port}"
            server_output = (temporary_dir / "server.log").open("w", encoding="utf-8")
            stage = "启动网页服务并等待就绪"
            server = subprocess.Popen(
                [str(binary), "web", "--root", str(source_repository), "--addr", address],
                stdout=server_output,
                stderr=subprocess.STDOUT,
                env=env,
            )
            base_url = f"http://{address}"
            for _ in range(100):
                if server.poll() is not None:
                    raise RuntimeError("网页服务提前退出")
                try:
                    with urllib.request.urlopen(base_url + "/", timeout=1) as response:
                        if response.status == 200:
                            break
                except OSError:
                    time.sleep(0.1)
            else:
                raise RuntimeError("网页服务未在时限内就绪")
            acceptance.log("PASS 启动真实网页服务并通过 HTTP 首页检查（本机回环地址）")

            stage = "浏览器检查网页状态"
            before = snapshot(source_repository)
            page_errors: list[str] = []
            with sync_playwright() as playwright:
                browser = playwright.chromium.launch()
                page = browser.new_page(viewport={"width": 1440, "height": 1000}, accept_downloads=True)
                page.on("pageerror", lambda error: page_errors.append(str(error)))
                page.goto(base_url, wait_until="networkidle")
                page.locator("#working-tree-patch-status").get_by_text("个状态条目").wait_for()
                untracked_notice = page.locator("#working-tree-patch-untracked")
                if f"未跟踪（不会进入补丁）：{UNTRACKED}" not in untracked_notice.inner_text():
                    raise AssertionError("页面未明确告警未跟踪文件不会进入补丁")
                acceptance.log("PASS 浏览器加载真实页面并看到未跟踪文件排除告警")

                section = page.locator("section.result").filter(
                    has=page.get_by_role("heading", name="工作树补丁")
                )
                source_select = page.locator("#working-tree-patch-source")
                file_list = page.locator("#working-tree-patch-files")
                submit = page.get_by_role("button", name="预览所选补丁")
                screenshot = args.output_dir / "working-tree-patch-web.png"

                submit.click()
                page.locator("#working-tree-patch-status").get_by_text("请至少选择一个跟踪文件。").wait_for()
                if page.locator("#working-tree-patch-download").is_visible():
                    raise AssertionError("空选择不应显示补丁下载入口")
                if page.locator("#working-tree-patch-result").inner_text():
                    raise AssertionError("空选择不应显示补丁预览")
                acceptance.log("PASS 浏览器提交空选择时显示明确提示，且不显示预览或下载入口")

                for source, selected_path, excluded_path, expected_text, initial_excluded in [
                    (
                        "staged",
                        TRACKED_STAGED,
                        UNSELECTED_STAGED,
                        "暂存基线\n已选暂存内容\n",
                        "未选暂存基线\n",
                    ),
                    (
                        "unstaged",
                        TRACKED_UNSTAGED,
                        UNSELECTED_UNSTAGED,
                        "未暂存基线\n已选未暂存内容\n",
                        "未选未暂存基线\n",
                    ),
                ]:
                    stage = f"浏览器执行 {source} 选择、预览、下载及应用"
                    source_select.select_option(source)
                    selected_checkbox = file_list.locator(
                        f'input[type="checkbox"][value="{selected_path}"]'
                    )
                    selected_checkbox.wait_for(state="visible")
                    excluded_checkbox = file_list.locator(
                        f'input[type="checkbox"][value="{excluded_path}"]'
                    )
                    if excluded_checkbox.count() != 1 or excluded_checkbox.is_checked():
                        raise AssertionError(f"{source} 未选文件应可见且保持未勾选")
                    selected_checkbox.check()
                    submit.click()
                    page.locator("#working-tree-patch-status").get_by_text("预览完成").wait_for()
                    result_text = page.locator("#working-tree-patch-result").inner_text()
                    if selected_path not in result_text or excluded_path in result_text:
                        raise AssertionError(f"{source} 预览内容未按选择隔离")
                    patch_text = page.locator("#working-tree-patch-result pre").inner_text()
                    if "diff --git " not in patch_text:
                        raise AssertionError(f"{source} 预览未显示选中补丁")

                    if source == "staged":
                        section.screenshot(path=str(screenshot))
                        acceptance.log("PASS staged 页面已真实选择、预览；截图保存为 artifacts/working-tree-patch-web.png")

                    download_link = page.locator("#working-tree-patch-download")
                    if not download_link.is_visible():
                        raise AssertionError(f"{source} 预览后没有下载入口")
                    download_url = download_link.get_attribute("href")
                    download_response = page.evaluate(
                        """async url => {
                          const response = await fetch(url);
                          return {
                            status: response.status,
                            contentType: response.headers.get('content-type'),
                            cacheControl: response.headers.get('cache-control'),
                            body: await response.text()
                          };
                        }""",
                        download_url,
                    )
                    if download_response["status"] != 200:
                        raise AssertionError(f"{source} 下载响应状态不是 200")
                    if download_response["contentType"] != "text/x-diff; charset=utf-8":
                        raise AssertionError(f"{source} 下载 Content-Type 不正确")
                    if download_response["cacheControl"] != "no-store":
                        raise AssertionError(f"{source} 下载缺少 no-store")
                    if download_response["body"] != patch_text:
                        raise AssertionError(f"{source} 下载响应与页面预览不一致")
                    with page.expect_download(timeout=15000) as pending_download:
                        download_link.click()
                    download = pending_download.value
                    downloaded_patch = temporary_dir / f"{source}.patch"
                    download.save_as(str(downloaded_patch))
                    if downloaded_patch.read_text(encoding="utf-8") != patch_text:
                        raise AssertionError(f"{source} 下载内容与页面预览不一致")
                    acceptance.log(f"PASS 浏览器完成 {source} 预览和实际下载；响应头及预览内容一致")
                    verify_download_and_apply(
                        acceptance,
                        source,
                        selected_path,
                        excluded_path,
                        initial_excluded,
                        expected_text,
                        downloaded_patch,
                        base_commit,
                        source_repository,
                        temporary_dir,
                    )

                browser.close()
            if page_errors:
                raise AssertionError("浏览器发生 JavaScript 页面错误")
            stage = "验证网页操作期间源仓库只读"
            after = snapshot(source_repository)
            if before != after:
                raise AssertionError("网页验收期间源仓库 HEAD、索引、状态或差异快照改变")
            acceptance.log("PASS 网页预览及下载前后源仓库 HEAD、索引字节、状态、暂存/未暂存差异均一致")
            acceptance.log("PASS 浏览器无 JavaScript 页面错误")
        acceptance.log("最终结果：GREEN；真实网页选择、预览、下载和补丁应用验收全部通过")
        return 0
    except Exception as error:
        acceptance.log(f"失败阶段：{stage}")
        if isinstance(error, AssertionError) and str(error):
            acceptance.log(f"失败原因：{error}")
        acceptance.log(f"最终结果：FAIL；{type(error).__name__}（本机路径已脱敏）")
        return 1
    finally:
        if server is not None:
            server.terminate()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait(timeout=5)
            acceptance.log("网页验收服务器已停止")
        if server_output is not None:
            server_output.close()
        acceptance.close()


if __name__ == "__main__":
    raise SystemExit(main())
