#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-branch-diff-web.XXXXXX")"
trap 'rm -rf "$temporary_dir"' EXIT

export GOCACHE="$temporary_dir/go-cache"
export GIT_AUTHOR_NAME='Branchdock Branch Diff Web Smoke'
export GIT_AUTHOR_EMAIL='branch-diff-web-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export GIT_OPTIONAL_LOCKS=0
export GIT_NO_LAZY_FETCH=1
export LC_ALL=C.UTF-8
export TZ=UTC

python3 - "$repo_root" "$temporary_dir" <<'PY'
from __future__ import annotations

import os
import selectors
import socket
import stat
import subprocess
import sys
import time
from pathlib import Path
from urllib.parse import urlencode


root = Path(sys.argv[1]).resolve()
temporary = Path(sys.argv[2]).resolve()
repository = temporary / "fixture repository"
binary = temporary / "branchdock"
server_log = temporary / "web-server.log"
report_path = temporary / "branch-diff.md"
server: subprocess.Popen[bytes] | None = None
browser = None
page = None
console_errors: list[str] = []
page_errors: list[str] = []
server_errors: list[str] = []


def run(
    arguments: list[str | Path],
    *,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
    check: bool = True,
    timeout: float = 30,
) -> subprocess.CompletedProcess[bytes]:
    result = subprocess.run(
        [str(argument) for argument in arguments],
        cwd=cwd,
        env=env or os.environ.copy(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
        timeout=timeout,
    )
    if check and result.returncode:
        raise RuntimeError(
            f"命令失败（退出码 {result.returncode}）："
            f"{' '.join(str(argument) for argument in arguments)}\n"
            f"{result.stderr.decode('utf-8', errors='replace')}"
        )
    return result


def git(*arguments: str, check: bool = True) -> bytes:
    return run(["git", "--no-optional-locks", "-C", repository, *arguments], check=check).stdout


def git_text(*arguments: str) -> str:
    return git(*arguments).decode("utf-8").strip()


def commit(message: str, hour: int) -> None:
    environment = os.environ.copy()
    commit_date = f"2026-12-14T{hour:02d}:00:00+00:00"
    environment["GIT_AUTHOR_DATE"] = commit_date
    environment["GIT_COMMITTER_DATE"] = commit_date
    run(["git", "-C", repository, "commit", "--quiet", "-m", message], env=environment)


def create_fixture() -> None:
    repository.mkdir(parents=True)
    run(["git", "init", "--quiet", "--initial-branch=main", repository])
    git("config", "user.name", os.environ["GIT_AUTHOR_NAME"])
    git("config", "user.email", os.environ["GIT_AUTHOR_EMAIL"])
    git("config", "core.hooksPath", "/dev/null")

    (repository / "shared.txt").write_text("共同基线内容\n", encoding="utf-8")
    (repository / "obsolete.txt").write_text("即将删除的内容\n", encoding="utf-8")
    for name in ("staged-sentinel.txt", "unstaged-sentinel.txt"):
        (repository / name).write_text("已提交基线\n", encoding="utf-8")
    git("add", "shared.txt", "obsolete.txt", "staged-sentinel.txt", "unstaged-sentinel.txt")
    commit("冒烟演练：建立共同基线", 9)

    run(["git", "-C", repository, "switch", "--quiet", "--create", "feature"])
    (repository / "shared.txt").write_text("目标分支共享内容\n", encoding="utf-8")
    (repository / "feature-only.txt").write_text("目标分支新增内容\n", encoding="utf-8")
    git("add", "shared.txt", "feature-only.txt")
    commit("冒烟演练：更新分支文件", 10)
    git("rm", "--quiet", "obsolete.txt")
    commit("冒烟演练：删除过期文件", 11)

    run(["git", "-C", repository, "switch", "--quiet", "main"])
    (repository / "main-only.txt").write_text("仅主线包含\n", encoding="utf-8")
    git("add", "main-only.txt")
    commit("冒烟演练：推进主线", 12)

    run(["git", "-C", repository, "switch", "--quiet", "--orphan", "unrelated"])
    git("rm", "--quiet", "--ignore-unmatch", "-rf", "--", ".")
    run(["git", "-C", repository, "clean", "--quiet", "-fd"])
    (repository / "unrelated.txt").write_text("无共同基线\n", encoding="utf-8")
    git("add", "unrelated.txt")
    commit("冒烟演练：建立无关历史", 13)
    run(["git", "-C", repository, "switch", "--quiet", "main"])

    staged = repository / "staged-sentinel.txt"
    staged.write_text("暂存哨兵：索引版本\n", encoding="utf-8")
    git("add", staged.name)
    staged.write_text("暂存哨兵：工作区版本\n", encoding="utf-8")
    (repository / "unstaged-sentinel.txt").write_text("未暂存哨兵：工作区版本\n", encoding="utf-8")
    (repository / "untracked-sentinel.txt").write_text("未跟踪哨兵\n", encoding="utf-8")


def working_tree_snapshot() -> dict[str, tuple[object, ...]]:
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


def repository_state() -> dict[str, object]:
    index_path = Path(git_text("rev-parse", "--git-path", "index"))
    if not index_path.is_absolute():
        index_path = repository / index_path
    index_metadata = index_path.stat()
    index_bytes = index_path.read_bytes()
    state: dict[str, object] = {
        "index_bytes": index_bytes,
        "index_mtime_ns": index_metadata.st_mtime_ns,
        "head_file": (repository / ".git" / "HEAD").read_bytes(),
        "head": git("rev-parse", "HEAD"),
        "references": git(
            "for-each-ref",
            "--sort=refname",
            "--format=%(refname)%00%(objectname)%00%(symref)",
        ),
        "status": git("status", "--porcelain=v2", "-z", "--untracked-files=all"),
        "staged_diff": git("diff", "--cached", "--binary", "--no-ext-diff"),
        "unstaged_diff": git("diff", "--binary", "--no-ext-diff"),
        "working_tree": working_tree_snapshot(),
    }
    if index_path.read_bytes() != index_bytes:
        raise AssertionError("状态快照命令刷新了 Git 索引")
    return state


def assert_error_response(request, base_url: str, endpoint: str, expected: str) -> None:
    response = request.get(f"{base_url}{endpoint}")
    if response.status != 400:
        raise AssertionError(f"预期 HTTP 400，实际为 HTTP {response.status}：{endpoint}")
    try:
        body = response.json()
    except Exception as error:
        raise AssertionError(f"错误响应不是 JSON：{endpoint}") from error
    message = body.get("error", "") if isinstance(body, dict) else ""
    if expected not in message:
        raise AssertionError(f"错误响应缺少预期中文内容 {expected!r}：{message!r}")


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
    if server.stdout:
        server.stdout.close()
    server = None


def run_smoke() -> None:
    global browser, page, server

    create_fixture()
    print("✓ 已建立 main、feature、无共同基线分支和脏工作区哨兵。", flush=True)

    build = run(["go", "build", "-o", binary, "./cmd/branchdock"], cwd=root, timeout=180)
    if build.returncode:
        raise RuntimeError("构建 Branchdock CLI 失败：\n" + build.stderr.decode("utf-8", errors="replace"))
    print("✓ 已从当前源码构建网页服务。", flush=True)

    before = repository_state()
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    server_address = f"127.0.0.1:{port}"
    log_stream = server_log.open("wb")
    server = subprocess.Popen(
        [str(binary), "web", "--root", str(repository), "--addr", server_address],
        stdout=subprocess.PIPE,
        stderr=log_stream,
        env=os.environ.copy(),
    )
    output = bytearray()
    selector = selectors.DefaultSelector()
    try:
        assert server.stdout is not None
        selector.register(server.stdout, selectors.EVENT_READ)
        deadline = time.monotonic() + 20
        base_url = f"http://{server_address}"
        while time.monotonic() < deadline:
            if server.poll() is not None:
                raise RuntimeError(f"网页服务提前退出：{server_log.read_text(encoding='utf-8', errors='replace')}")
            events = selector.select(timeout=0.2)
            for key, _ in events:
                chunk = os.read(key.fd, 4096)
                if chunk:
                    output.extend(chunk)
                    if base_url.encode("ascii") in output:
                        break
            if base_url.encode("ascii") in output:
                break
        else:
            raise RuntimeError("网页服务未能及时启动")
    finally:
        selector.close()
        log_stream.close()
    print("✓ 网页服务已在本机启动。", flush=True)

    try:
        from playwright.sync_api import Error as PlaywrightError
        from playwright.sync_api import sync_playwright
    except ImportError:
        raise RuntimeError("缺少 Playwright Python 包；脚本不会安装依赖") from None

    with sync_playwright() as playwright:
        try:
            browser = playwright.chromium.launch(headless=True)
        except PlaywrightError as error:
            if "Executable doesn't exist" in str(error):
                raise RuntimeError("未找到已安装的 Playwright Chromium；脚本不会安装浏览器") from None
            raise RuntimeError(f"Playwright Chromium 启动失败：{error}") from None

        context = browser.new_context(viewport={"width": 1440, "height": 1000}, accept_downloads=True)
        try:
            assert_error_response(
                context.request,
                base_url,
                "/api/worktrees/branch-diff?" + urlencode({"base": "main", "target": "missing-branch"}),
                "目标分支不存在或无效",
            )
            assert_error_response(
                context.request,
                base_url,
                "/api/worktrees/branch-diff?" + urlencode({"base": "main", "target": "unrelated"}),
                "两个分支没有共同基线，无法生成差异",
            )
            print("✓ 两种预期错误均返回 HTTP 400 和中文错误信息。", flush=True)

            page = context.new_page()
            page.on("console", lambda message: console_errors.append(message.text) if message.type == "error" else None)
            page.on("pageerror", lambda error: page_errors.append(str(error)))
            page.on(
                "response",
                lambda response: server_errors.append(f"HTTP {response.status} {response.url}")
                if response.status >= 500
                else None,
            )

            response = page.goto(f"http://127.0.0.1:{port}", wait_until="networkidle", timeout=20000)
            if response is None or response.status != 200:
                raise AssertionError("网页首页没有成功加载")

            form = page.locator("#branch-diff-form")
            form.wait_for(state="visible", timeout=10000)
            base_select = form.locator('select[name="base"]')
            target_select = form.locator('select[name="target"]')
            for selector in (base_select, target_select):
                selector.locator('option[value="main"]').wait_for(state="attached", timeout=10000)
                selector.locator('option[value="feature"]').wait_for(state="attached", timeout=10000)
            base_select.select_option("main")
            target_select.select_option("feature")
            form.get_by_role("button", name="比较分支").click()

            result = page.locator("#branch-diff-result")
            result.locator(".branch-diff-summary").wait_for(state="visible", timeout=20000)
            summary = result.locator(".branch-diff-summary").inner_text()
            if "main ← feature" not in summary or "共同祖先：" not in summary:
                raise AssertionError(f"网页比较摘要缺少分支方向或共同祖先：{summary}")
            if "冒烟演练：更新分支文件" not in result.inner_text():
                raise AssertionError("目标分支提交没有显示在网页结果中")

            file_detail = result.locator("details.branch-diff-file").filter(has_text="shared.txt").first
            file_detail.locator("summary").click()
            if "-共同基线内容" not in file_detail.locator("pre").inner_text():
                raise AssertionError("展开的单文件差异缺少基线内容")
            if "+目标分支共享内容" not in file_detail.locator("pre").inner_text():
                raise AssertionError("展开的单文件差异缺少目标分支内容")

            full_patch = result.locator("details.branch-diff-patch")
            full_patch.locator("summary").click()
            full_patch_text = full_patch.locator("pre").inner_text()
            for expected in (
                "diff --git a/shared.txt b/shared.txt",
                "+目标分支共享内容",
                "diff --git a/feature-only.txt b/feature-only.txt",
                "diff --git a/obsolete.txt b/obsolete.txt",
            ):
                if expected not in full_patch_text:
                    raise AssertionError(f"完整补丁缺少预期内容：{expected}")

            download_link = page.locator("#branch-diff-markdown")
            if not download_link.is_visible():
                raise AssertionError("比较完成后 Markdown 下载链接仍隐藏")
            with page.expect_download(timeout=15000) as pending_download:
                download_link.click()
            download = pending_download.value
            download.save_as(str(report_path))
            markdown_bytes = report_path.read_bytes()
            markdown = markdown_bytes.decode("utf-8", errors="strict")
            for expected in (
                "# 分支差异报告",
                "基准分支：`main`",
                "目标分支：`feature`",
                "冒烟演练：更新分支文件",
                "shared.txt",
                "+目标分支共享内容",
            ):
                if expected not in markdown:
                    raise AssertionError(f"下载的 Markdown 报告缺少预期内容：{expected}")
            print("✓ 浏览器展示提交与补丁，并下载了有效 UTF-8 Markdown。", flush=True)
        finally:
            context.close()
            browser.close()
            browser = None

    stop_server()
    after = repository_state()
    changed = [key for key in before if before[key] != after[key]]
    if changed:
        raise AssertionError("网页验收改变了 Git 仓库状态：" + ", ".join(changed))
    if not (repository / "staged-sentinel.txt").exists():
        raise AssertionError("网页验收丢失了暂存哨兵")
    if not (repository / "unstaged-sentinel.txt").exists():
        raise AssertionError("网页验收丢失了未暂存哨兵")
    if not (repository / "untracked-sentinel.txt").exists():
        raise AssertionError("网页验收丢失了未跟踪哨兵")

    if console_errors or page_errors or server_errors:
        raise AssertionError(
            "浏览器或服务记录了错误："
            f"console.error={console_errors!r}, pageerror={page_errors!r}, HTTP 5xx={server_errors!r}"
        )
    if server is not None and server.poll() is None:
        raise AssertionError("网页服务清理后仍在运行")

    print("✓ 页面无 console.error、pageerror 或 HTTP 5xx。", flush=True)
    print("✓ HEAD、分支引用、索引字节/时间戳、暂存/未暂存差异和工作区文件保持不变。", flush=True)
    print("Branch diff web smoke test passed.", flush=True)


try:
    run_smoke()
finally:
    if browser is not None:
        browser.close()
    stop_server()
PY
