#!/bin/sh
set -eu

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-branch-status-overview.XXXXXX")"
trap 'rm -rf "$temporary_dir"' 0

if ! python3 -c 'from playwright.sync_api import sync_playwright' >/dev/null 2>&1; then
  printf '缺少 Playwright Python 包；请先安装项目浏览器冒烟测试依赖。\n' >&2
  exit 2
fi

export GIT_AUTHOR_NAME='Branchdock Branch Status Smoke'
export GIT_AUTHOR_EMAIL='branch-status-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export GIT_OPTIONAL_LOCKS=0
export LC_ALL=C.UTF-8
export TZ=UTC

SMOKE_REPO_ROOT="$repo_root" SMOKE_TEMPORARY_DIR="$temporary_dir" python3 - <<'PY'
from __future__ import annotations

import json
import os
from pathlib import Path
import re
import socket
import stat
import subprocess
import sys
import time
from urllib.parse import urlencode
from urllib.request import urlopen

from playwright.sync_api import Error as PlaywrightError
from playwright.sync_api import expect, sync_playwright


root = Path(os.environ["SMOKE_REPO_ROOT"]).resolve()
temporary = Path(os.environ["SMOKE_TEMPORARY_DIR"]).resolve()
repository = temporary / "fixture repository"
binary = temporary / "branchdock"
server_log = temporary / "server.log"
server = None
browser = None


def run(arguments: list[str | Path], *, cwd: Path | None = None, env=None, check=True):
    result = subprocess.run(
        [str(argument) for argument in arguments],
        cwd=cwd,
        env=env or os.environ.copy(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
        timeout=60,
    )
    if check and result.returncode:
        raise RuntimeError(
            f"命令失败（退出码 {result.returncode}）："
            f"{' '.join(str(argument) for argument in arguments)}\n"
            f"{result.stderr.decode('utf-8', errors='replace')}"
        )
    return result


def git(*arguments: str, check=True) -> bytes:
    return run(["git", "--no-optional-locks", "-C", repository, *arguments], check=check).stdout


def git_text(*arguments: str) -> str:
    return git(*arguments).decode("utf-8").strip()


def commit(message: str, hour: int) -> None:
    environment = os.environ.copy()
    commit_date = f"2026-12-14T{hour:02d}:00:00+00:00"
    environment["GIT_AUTHOR_DATE"] = commit_date
    environment["GIT_COMMITTER_DATE"] = commit_date
    run(["git", "-C", repository, "commit", "--quiet", "-m", message], env=environment)


def create_fixture() -> tuple[str, str]:
    repository.mkdir(parents=True)
    run(["git", "init", "--quiet", "--initial-branch=main", repository])
    git("config", "user.name", os.environ["GIT_AUTHOR_NAME"])
    git("config", "user.email", os.environ["GIT_AUTHOR_EMAIL"])
    git("config", "core.hooksPath", "/dev/null")

    for filename in ("staged.txt", "unstaged.txt", "removed.txt"):
        (repository / filename).write_text("基线内容\n", encoding="utf-8")
    git("add", "staged.txt", "unstaged.txt", "removed.txt")
    commit("冒烟演练：建立共同基线", 9)
    base = git_text("rev-parse", "HEAD")

    run(["git", "-C", repository, "switch", "--quiet", "--create", "feature", base])
    (repository / "feature.txt").write_text("功能分支内容\n", encoding="utf-8")
    git("add", "feature.txt")
    commit("冒烟演练：功能分支最近提交", 10)
    feature_commit = git_text("rev-parse", "HEAD")

    run(["git", "-C", repository, "switch", "--quiet", "main"])
    (repository / "main.txt").write_text("主线内容\n", encoding="utf-8")
    git("add", "main.txt")
    commit("冒烟演练：主线最近提交", 11)
    main_commit = git_text("rev-parse", "HEAD")

    staged = repository / "staged.txt"
    staged.write_text("已暂存版本\n", encoding="utf-8")
    git("add", staged.name)
    staged.write_text("工作区版本\n", encoding="utf-8")
    (repository / "unstaged.txt").write_text("未暂存版本\n", encoding="utf-8")
    (repository / "removed.txt").unlink()
    (repository / "untracked.txt").write_text("未跟踪内容\n", encoding="utf-8")
    return main_commit, feature_commit


def tree_snapshot() -> dict[str, tuple[object, ...]]:
    entries: dict[str, tuple[object, ...]] = {}
    for current, directories, filenames in os.walk(repository, topdown=True, followlinks=False):
        current_path = Path(current)
        if current_path == repository:
            directories[:] = [name for name in directories if name != ".git"]
        for name in sorted(directories + filenames):
            path = current_path / name
            relative = str(path.relative_to(repository))
            metadata = path.lstat()
            mode = stat.S_IMODE(metadata.st_mode)
            if stat.S_ISLNK(metadata.st_mode):
                entries[relative] = ("symlink", mode, os.readlink(path))
            elif stat.S_ISREG(metadata.st_mode):
                entries[relative] = ("file", mode, path.read_bytes())
            elif stat.S_ISDIR(metadata.st_mode):
                entries[relative] = ("directory", mode)
            else:
                entries[relative] = ("other", mode)
    return entries


def repository_snapshot() -> dict[str, object]:
    index_path = Path(git_text("rev-parse", "--git-path", "index"))
    if not index_path.is_absolute():
        index_path = repository / index_path
    index_metadata = index_path.stat()
    index_bytes = index_path.read_bytes()
    state: dict[str, object] = {
        "head_file": (repository / ".git" / "HEAD").read_bytes(),
        "head": git("rev-parse", "HEAD"),
        "references": git("for-each-ref", "--sort=refname", "--format=%(refname)%00%(objectname)%00%(symref)"),
        "status": git("status", "--porcelain=v2", "-z", "--untracked-files=all"),
        "staged_diff": git("diff", "--cached", "--binary", "--no-ext-diff"),
        "unstaged_diff": git("diff", "--binary", "--no-ext-diff"),
        "index_bytes": index_bytes,
        "index_mtime_ns": index_metadata.st_mtime_ns,
        "working_tree": tree_snapshot(),
    }
    if index_path.read_bytes() != index_bytes:
        raise AssertionError("生成仓库快照时 Git 刷新了索引")
    return state


def extract_rows(payload):
    if isinstance(payload, list):
        return payload
    if isinstance(payload, dict):
        for key in ("branches", "statuses", "items"):
            rows = payload.get(key)
            if isinstance(rows, list):
                return rows
    raise AssertionError(f"分支状态 API 返回了意外 JSON 结构：{json.dumps(payload, ensure_ascii=False)}")


def assert_api(base_url: str, main_commit: str, feature_commit: str) -> None:
    endpoint = base_url + "/api/branches/status?" + urlencode({"target": "main"})
    with urlopen(endpoint, timeout=10) as response:
        if response.status != 200:
            raise AssertionError(f"分支状态 API 返回 HTTP {response.status}")
        payload = json.loads(response.read().decode("utf-8"))

    rows = extract_rows(payload)
    by_branch = {row.get("branch"): row for row in rows if isinstance(row, dict)}
    if set(by_branch) != {"feature", "main"}:
        raise AssertionError(f"API 本地分支列表不符合 fixture：{sorted(by_branch)}")

    feature = by_branch["feature"]
    expected_feature = {
        "target": "main",
        "ahead": 1,
        "behind": 1,
        "changes": 0,
        "dirty": False,
        "last_commit": feature_commit,
        "last_commit_message": "冒烟演练：功能分支最近提交",
    }
    for field, expected in expected_feature.items():
        if feature.get(field) != expected:
            raise AssertionError(f"feature.{field} 应为 {expected!r}，实际为 {feature.get(field)!r}")

    main = by_branch["main"]
    expected_main = {
        "target": "main",
        "ahead": 0,
        "behind": 0,
        "changes": 4,
        "dirty": True,
        "last_commit": main_commit,
        "last_commit_message": "冒烟演练：主线最近提交",
    }
    for field, expected in expected_main.items():
        if main.get(field) != expected:
            raise AssertionError(f"main.{field} 应为 {expected!r}，实际为 {main.get(field)!r}")
    if not main.get("last_commit_time"):
        raise AssertionError("main 缺少最近提交时间")


def start_server() -> str:
    global server
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    address = f"127.0.0.1:{port}"
    log_stream = server_log.open("wb")
    server = subprocess.Popen(
        [str(binary), "web", "--root", str(repository), "--addr", address],
        cwd=root,
        env=os.environ.copy(),
        stdout=log_stream,
        stderr=subprocess.STDOUT,
    )
    log_stream.close()
    deadline = time.monotonic() + 20
    pattern = re.compile(r"工作区搜索网页已启动：(http://\S+)")
    while time.monotonic() < deadline:
        if server.poll() is not None:
            raise RuntimeError(f"网页服务提前退出：{server_log.read_text(encoding='utf-8', errors='replace')}")
        output = server_log.read_text(encoding="utf-8", errors="replace")
        match = pattern.search(output)
        if match:
            return match.group(1)
        time.sleep(0.1)
    raise RuntimeError(f"等待网页服务启动超时：{server_log.read_text(encoding='utf-8', errors='replace')}")


def stop_server() -> None:
    global server
    if server is None:
        return
    if server.poll() is None:
        server.terminate()
        try:
            server.wait(timeout=5)
        except subprocess.TimeoutExpired:
            server.kill()
            server.wait(timeout=5)
    server = None


try:
    print("构建 cmd/branchdock 网页 CLI……", flush=True)
    run(["go", "build", "-o", binary, "./cmd/branchdock"], cwd=root)
    main_commit, feature_commit = create_fixture()
    before = repository_snapshot()

    cli_result = run([binary, "branch-status", "--repo", repository, "--target", "main", "--json"])
    cli_statuses = json.loads(cli_result.stdout.decode("utf-8"))
    cli_by_branch = {status["branch"]: status for status in cli_statuses}
    if set(cli_by_branch) != {"feature", "main"}:
        raise AssertionError(f"CLI 本地分支列表不符合 fixture：{sorted(cli_by_branch)}")
    for branch, expected in {
        "feature": (1, 1, 0, "冒烟演练：功能分支最近提交", feature_commit),
        "main": (0, 0, 4, "冒烟演练：主线最近提交", main_commit),
    }.items():
        status = cli_by_branch[branch]
        actual = (
            status["ahead"],
            status["behind"],
            status["changes"],
            status["last_commit_message"],
            status["last_commit"],
        )
        if actual != expected:
            raise AssertionError(f"CLI {branch} 状态应为 {expected!r}，实际为 {actual!r}")
        if not status["last_commit_time"]:
            raise AssertionError(f"CLI {branch} 缺少最近提交时间")
    cli_text = run([binary, "branch-status", "--repo", repository, "--target", "main"]).stdout.decode("utf-8")
    if "工作区改动数" not in cli_text or "提交时间" not in cli_text:
        raise AssertionError(f"CLI 文本表格缺少状态列：{cli_text}")
    after_cli = repository_snapshot()
    if before != after_cli:
        raise AssertionError("CLI 分支状态查询改变了仓库 HEAD、引用、索引或工作树")
    print("✓ CLI 显示领先/落后、工作区改动和最近提交信息，查询保持只读。", flush=True)

    base_url = start_server()
    print(f"✓ 根 CLI 网页服务已启动：{base_url}", flush=True)
    assert_api(base_url, main_commit, feature_commit)
    after_api = repository_snapshot()
    if before != after_api:
        raise AssertionError("分支状态 HTTP API 改变了仓库 HEAD、引用、索引或工作树")
    print("✓ HTTP API 正确报告 main/feature 的 ahead/behind、改动数和最近提交。", flush=True)

    page_errors: list[str] = []
    console_errors: list[str] = []
    server_errors: list[str] = []
    with sync_playwright() as playwright:
        try:
            browser = playwright.chromium.launch(headless=True)
        except PlaywrightError as error:
            if "Executable doesn't exist" in str(error):
                raise RuntimeError("未找到已安装的 Playwright Chromium；脚本不会安装浏览器") from None
            raise
        context = browser.new_context(viewport={"width": 1440, "height": 1000})
        page = context.new_page()
        page.on("pageerror", lambda error: page_errors.append(str(error)))
        page.on("console", lambda message: console_errors.append(message.text) if message.type == "error" else None)
        page.on("response", lambda response: server_errors.append(f"HTTP {response.status} {response.url}") if response.status >= 500 else None)

        response = page.goto(base_url, wait_until="networkidle", timeout=20000)
        if response is None or response.status != 200:
            raise AssertionError("网页首页没有成功加载")
        section = page.locator("section.branch-status").filter(
            has=page.get_by_role("heading", name="本地分支状态")
        ).first
        expect(section).to_be_visible(timeout=10000)
        target_select = section.locator("#branch-status-target")
        expect(target_select.locator('option[value="main"]')).to_be_attached(timeout=10000)
        expect(target_select.locator('option[value="feature"]')).to_be_attached(timeout=10000)
        target_select.select_option("main")
        refresh = section.locator("#branch-status-refresh")
        expect(refresh).to_be_enabled(timeout=10000)
        refresh.click()
        feature_row = page.locator("#branch-status-rows tr").filter(has_text="feature")
        expect(feature_row).to_contain_text("冒烟演练：功能分支最近提交", timeout=15000)
        expect(feature_row.locator("td").nth(1)).to_have_text("1", timeout=10000)
        expect(feature_row.locator("td").nth(2)).to_have_text("1", timeout=10000)
        main_row = page.locator("#branch-status-rows tr").filter(has_text="main")
        expect(main_row).to_contain_text("冒烟演练：主线最近提交", timeout=15000)
        expect(main_row).to_contain_text("4 个文件 · 有改动", timeout=10000)
        expect(section).to_contain_text("领先目标", timeout=10000)
        expect(section).to_contain_text("落后目标", timeout=10000)
        if page_errors:
            raise AssertionError("网页 JavaScript 报错：" + "; ".join(page_errors))
        if console_errors:
            raise AssertionError("浏览器控制台错误：" + "; ".join(console_errors))
        if server_errors:
            raise AssertionError("网页请求返回 5xx：" + "; ".join(server_errors))
        context.close()
        browser.close()
        browser = None
    print("✓ 网页状态概览展示分支提交与 ahead/behind、工作区改动信息。", flush=True)

    after_ui = repository_snapshot()
    if before != after_ui:
        raise AssertionError("读取分支状态网页改变了仓库 HEAD、引用、索引或工作树")
    print("✓ HTTP API 与网页查询前后仓库状态完全不变。", flush=True)
    print("分支状态概览冒烟测试通过。", flush=True)
finally:
    if browser is not None:
        browser.close()
    stop_server()
PY
