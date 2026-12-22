#!/usr/bin/env python3
"""用真实 Chromium 验证提交范围审阅报告可下载且可离线打开。"""

from __future__ import annotations

import argparse
import os
import shutil
import sys
from pathlib import Path
from urllib.parse import parse_qs, urlsplit


def require(condition: bool, message: str) -> None:
    if not condition:
        raise AssertionError(message)


def browser_executable() -> Path:
    candidates: list[str] = []
    configured = (os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH") or "").strip()
    if configured:
        candidates.append(configured)
    for command in ("google-chrome", "google-chrome-stable", "chromium", "chromium-browser"):
        discovered = shutil.which(command)
        if discovered:
            candidates.append(discovered)
    candidates.extend((
        "/usr/bin/google-chrome",
        "/usr/bin/google-chrome-stable",
        "/usr/bin/chromium",
        "/usr/bin/chromium-browser",
    ))
    for candidate in candidates:
        path = Path(candidate)
        if path.is_file() and path.stat().st_mode & 0o111:
            return path
    raise RuntimeError(
        "未找到真实 Chromium；请安装 Chrome 并设置 PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH，不能跳过浏览器冒烟测试"
    )


def parse_arguments() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--mode", choices=("online", "offline"), required=True)
    parser.add_argument("--base-url")
    parser.add_argument("--report-path", type=Path, required=True)
    parser.add_argument("--start", required=True)
    parser.add_argument("--end", required=True)
    parser.add_argument("--expected-subject", required=True)
    parser.add_argument("--expected-file", required=True)
    parser.add_argument("--expected-content", required=True)
    parser.add_argument("--expected-second-file", required=True)
    parser.add_argument("--expected-second-content", required=True)
    parser.add_argument("--excluded-file", required=True)
    parser.add_argument("--excluded-subject", required=True)
    parser.add_argument("--screenshot-path", type=Path)
    return parser.parse_args()


def import_playwright():
    try:
        from playwright.sync_api import expect, sync_playwright
    except ImportError as error:
        raise RuntimeError("未安装 Playwright；浏览器冒烟测试必须失败，不能跳过") from error
    return expect, sync_playwright


def check_browser_events(events: dict[str, list[str]]) -> None:
    require(not events["pageerror"], f"页面 JavaScript 异常：{events['pageerror']}")
    require(not events["console_error"], f"浏览器控制台错误：{events['console_error']}")
    require(not events["requestfailed"], f"浏览器请求失败：{events['requestfailed']}")
    require(not events["http_error"], f"浏览器 HTTP 错误响应：{events['http_error']}")


def attach_page_events(page, events: dict[str, list[str]]) -> None:
    page.on("pageerror", lambda error: events["pageerror"].append(str(error)))
    page.on(
        "console",
        lambda message: events["console_error"].append(message.text)
        if message.type == "error"
        else None,
    )
    page.on(
        "response",
        lambda response: events["http_error"].append(f"{response.status} {response.url}")
        if response.status >= 400
        else None,
    )
    page.on(
        "requestfailed",
        lambda request: events["requestfailed"].append(f"{request.url}: {request.failure}")
        if request.url.startswith(("http://", "https://"))
        else None,
    )


def run_online(args: argparse.Namespace, browser_path: Path, expect, sync_playwright) -> None:
    require(args.base_url, "在线阶段缺少 WebUI 地址")
    args.report_path.parent.mkdir(parents=True, exist_ok=True)
    if args.report_path.exists():
        args.report_path.unlink()
    events = {"pageerror": [], "console_error": [], "http_error": [], "requestfailed": []}
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=str(browser_path))
        try:
            print(f"真实浏览器：{browser_path}（Chromium {browser.version}）")
            context = browser.new_context(accept_downloads=True)
            page = context.new_page()
            attach_page_events(page, events)
            page.goto(args.base_url + "/", wait_until="networkidle", timeout=30_000)
            ref = page.locator("#commit-range-form select[name='ref']")
            start = page.locator("#commit-range-form select[name='start']")
            end = page.locator("#commit-range-form select[name='end']")
            review_button = page.locator("#commit-range-form button[type='submit']")
            ref.select_option("main")
            expect(start).to_be_enabled(timeout=10_000)
            expect(end).to_be_enabled(timeout=10_000)
            require(start.locator("option").count() >= 4, "提交选择器没有读取完整夹具")
            start.select_option(args.start)
            end.select_option(args.end)
            with page.expect_response(
                lambda response: urlsplit(response.url).path == "/api/worktrees/commit-range"
                and response.request.method == "GET",
                timeout=10_000,
            ) as pending_response:
                review_button.click()
            response = pending_response.value
            require(response.status == 200, f"提交范围 API 返回 HTTP {response.status}")
            payload = response.json()
            require([commit["hash"] for commit in payload.get("commits", [])] == [args.start, args.end], "在线评审提交范围不匹配")
            require(
                [file["path"] for file in payload.get("files", [])] == [args.expected_second_file, args.expected_file],
                "在线评审文件清单不匹配",
            )
            require(args.expected_content in payload.get("patch", ""), "在线评审补丁缺少恶意文本夹具")
            require(args.excluded_file not in payload.get("patch", ""), "在线评审补丁包含范围外文件")
            expect(page.locator("#commit-range-status")).to_have_text("提交范围评审完成。")
            result_text = page.locator("#commit-range-result").inner_text()
            require(args.expected_subject in result_text, "在线页面没有显示恶意提交主题文本")
            require(args.expected_file in result_text and args.expected_second_file in result_text, "在线页面没有显示文件目录")
            file_type = page.locator("#commit-range-form select[name='file_type']")
            with page.expect_response(
                lambda response: urlsplit(response.url).path == "/api/worktrees/commit-range"
                and response.request.method == "GET"
                and parse_qs(urlsplit(response.url).query).get("file_type") == ["docs"],
                timeout=10_000,
            ) as pending_filtered_response:
                file_type.select_option("docs")
            filtered_response = pending_filtered_response.value
            require(filtered_response.status == 200, f"文档类型筛选 API 返回 HTTP {filtered_response.status}")
            expect(page.locator("#commit-range-status")).to_have_text("提交范围评审完成。")
            filtered_files = page.locator("#commit-range-result details.branch-diff-file")
            require(filtered_files.count() == 1, "文档类型筛选没有只显示一个文件")
            filtered_text = page.locator("#commit-range-result").inner_text()
            require(args.expected_second_file in filtered_text, "文档类型筛选缺少文档文件")
            require(args.expected_file not in filtered_text, "文档类型筛选仍显示代码文件")
            with page.expect_response(
                lambda response: urlsplit(response.url).path == "/api/worktrees/commit-range"
                and response.request.method == "GET"
                and "file_type" not in parse_qs(urlsplit(response.url).query),
                timeout=10_000,
            ) as pending_cleared_response:
                page.locator("#commit-range-clear-filter").click()
            cleared_response = pending_cleared_response.value
            require(cleared_response.status == 200, f"清除类型筛选 API 返回 HTTP {cleared_response.status}")
            expect(page.locator("#commit-range-status")).to_have_text("提交范围评审完成。")
            require(page.locator("#commit-range-result details.branch-diff-file").count() == 2, "清除类型筛选没有恢复全部文件")
            result_text = page.locator("#commit-range-result").inner_text()
            require(args.expected_file in result_text and args.expected_second_file in result_text, "清除类型筛选后文件目录不完整")
            expect(page.locator("#commit-range-export")).to_be_enabled()
            with page.expect_download(timeout=10_000) as pending_download:
                page.locator("#commit-range-export").click()
            download = pending_download.value
            download.save_as(str(args.report_path))
            require(args.report_path.is_file(), "浏览器没有保存导出的 HTML 文件")
            report = args.report_path.read_text(encoding="utf-8")
            require("<script>" not in report, "导出报告包含未转义的 script 标签")
            require("&lt;script&gt;" in report and "&amp;" in report, "导出报告没有转义 HTML 特殊字符")
            require(args.expected_file in report and args.expected_second_file in report, "导出报告缺少文件目录")
            require(args.excluded_file not in report and args.excluded_subject not in report, "导出报告泄露范围外提交")
            check_browser_events(events)
            context.close()
        finally:
            browser.close()
    print(f"真实浏览器下载成功：{args.report_path.name}")


def run_offline(args: argparse.Namespace, browser_path: Path, expect, sync_playwright) -> None:
    require(args.report_path.is_file(), "离线阶段找不到真实浏览器下载的报告")
    report = args.report_path.read_text(encoding="utf-8")
    require("<script>" not in report, "离线报告原文包含未转义的 script 标签")
    require("&lt;script&gt;" in report and "&amp;" in report, "离线报告原文缺少转义内容")
    events = {"pageerror": [], "console_error": [], "http_error": [], "requestfailed": []}
    requests: list[str] = []
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, executable_path=str(browser_path))
        try:
            print(f"同一真实浏览器离线打开：{browser_path}")
            context = browser.new_context()
            page = context.new_page()
            attach_page_events(page, events)
            page.on("request", lambda request: requests.append(request.url))
            page.goto(args.report_path.resolve().as_uri(), wait_until="load", timeout=30_000)
            page.wait_for_timeout(100)
            require(page.url.startswith("file://"), f"离线页面 URL 不是 file://：{page.url}")
            expect(page).to_have_title("提交范围审阅报告")
            require(page.locator("h1").inner_text() == "提交范围审阅报告", "离线报告标题不匹配")
            body_text = page.locator("body").inner_text()
            for expected in (
                args.expected_subject,
                args.expected_file,
                args.expected_content,
                args.expected_second_file,
                args.expected_second_content,
            ):
                require(expected in body_text, f"离线报告缺少内容：{expected}")
            require(args.excluded_file not in body_text and args.excluded_subject not in body_text, "离线报告包含范围外内容")
            links = page.locator("nav a")
            require(links.count() == 2, "离线报告文件目录数量不匹配")
            require([links.nth(index).get_attribute("href") for index in range(2)] == ["#file-1", "#file-2"], "离线报告目录锚点不匹配")
            require(page.locator("section.file").count() == 2, "离线报告文件差异区块数量不匹配")
            require(page.locator("script").count() == 0, "恶意提交文本被解析成 script 节点")
            network_requests = [url for url in requests if url.startswith(("http://", "https://"))]
            require(not network_requests, f"离线页面产生网络请求：{network_requests}")
            check_browser_events(events)
            if args.screenshot_path is not None:
                args.screenshot_path.parent.mkdir(parents=True, exist_ok=True)
                page.screenshot(path=str(args.screenshot_path), full_page=True)
                print(f"离线报告实际截图已保存：{args.screenshot_path}")
            context.close()
        finally:
            browser.close()
    print("file:// 离线打开成功：标题、提交摘要、文件目录、差异内容和 HTML 转义均已验证，未产生 HTTP(S) 请求。")


def main() -> int:
    args = parse_arguments()
    try:
        browser_path = browser_executable()
        expect, sync_playwright = import_playwright()
        if args.mode == "online":
            run_online(args, browser_path, expect, sync_playwright)
        else:
            run_offline(args, browser_path, expect, sync_playwright)
    except Exception as error:
        print(f"真实浏览器验证失败：{error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
