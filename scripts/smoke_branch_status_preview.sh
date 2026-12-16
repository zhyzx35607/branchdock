#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
artifact_dir="${SMOKE_ARTIFACT_DIR:-${temporary_root%/}/branchdock-branch-status-preview}"
mkdir -p "$artifact_dir"
fixture_dir="$(mktemp -d "${artifact_dir%/}/fixture.XXXXXX")"
trap 'rm -rf "$fixture_dir"' EXIT

for command_name in go git python3; do
  if ! command -v "$command_name" >/dev/null 2>&1; then
    printf '缺少必需命令：%s\n' "$command_name" >&2
    exit 1
  fi
done
if ! python3 -c 'import playwright.sync_api' >/dev/null 2>&1; then
  printf '缺少 Playwright Python 包；脚本不会安装依赖。\n' >&2
  exit 1
fi

export GOCACHE="$fixture_dir/go-cache"
export GIT_AUTHOR_NAME='Branchdock Branch Status Preview Smoke'
export GIT_AUTHOR_EMAIL='branch-status-preview@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export GIT_OPTIONAL_LOCKS=0
export GIT_NO_LAZY_FETCH=1
export LC_ALL=C.UTF-8
export LANG=C.UTF-8
export TZ=UTC

python3 - "$repo_root" "$fixture_dir" "$artifact_dir" <<'PY'
from __future__ import annotations

import hashlib
import json
import os
import selectors
import socket
import stat
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any

root = Path(sys.argv[1]).resolve()
fixture = Path(sys.argv[2]).resolve()
artifacts = Path(sys.argv[3]).resolve()
repository = fixture / "main repository"
feature_worktree = fixture / "linked feature worktree"
binary = fixture / "branchdock"
raw_server_log = fixture / "server.raw.log"
server: subprocess.Popen[bytes] | None = None
server_log_stream = None
browser = None
console_errors: list[str] = []
page_errors: list[str] = []
server_errors: list[str] = []
progress: list[str] = []

sentinels = (
    b"PRIVATE_BRANCH_STATUS_SENTINEL_MAIN_STAGED_9d2c",
    b"PRIVATE_BRANCH_STATUS_SENTINEL_MAIN_WORKTREE_1f8a",
    b"PRIVATE_BRANCH_STATUS_SENTINEL_MAIN_UNTRACKED_7b31",
    b"PRIVATE_BRANCH_STATUS_SENTINEL_FEATURE_STAGED_2c90",
    b"PRIVATE_BRANCH_STATUS_SENTINEL_FEATURE_WORKTREE_4a17",
    b"PRIVATE_BRANCH_STATUS_SENTINEL_FEATURE_UNTRACKED_6e05",
)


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


def git(worktree: Path, *arguments: str) -> bytes:
    return run(["git", "--no-optional-locks", "-C", worktree, *arguments]).stdout


def git_text(worktree: Path, *arguments: str) -> str:
    return git(worktree, *arguments).decode("utf-8").strip()


def write_file(path: Path, data: bytes | str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data.encode("utf-8") if isinstance(data, str) else data)


def commit(worktree: Path, message: str, hour: int) -> None:
    environment = os.environ.copy()
    commit_date = f"2026-12-15T{hour:02d}:00:00+00:00"
    environment["GIT_AUTHOR_DATE"] = commit_date
    environment["GIT_COMMITTER_DATE"] = commit_date
    run(["git", "-C", worktree, "commit", "--quiet", "-m", message], env=environment)


def create_fixture() -> None:
    repository.mkdir(parents=True)
    run(["git", "init", "--quiet", "--initial-branch=main", repository])
    run(["git", "-C", repository, "config", "user.name", os.environ["GIT_AUTHOR_NAME"]])
    run(["git", "-C", repository, "config", "user.email", os.environ["GIT_AUTHOR_EMAIL"]])
    run(["git", "-C", repository, "config", "core.hooksPath", "/dev/null"])

    write_file(repository / "notes.txt", "Shared base text.\n")
    write_file(repository / "old-name.txt", "This file will be renamed on feature.\n")
    write_file(repository / "image.bin", b"\x00\x10\x80base-binary\xff\n")
    write_file(repository / "local-state.txt", "Committed local-state baseline.\n")
    run(["git", "-C", repository, "add", "."])
    commit(repository, "Smoke: establish shared main baseline", 9)

    run(["git", "-C", repository, "worktree", "add", "--quiet", "-b", "feature", feature_worktree, "main"])
    write_file(feature_worktree / "notes.txt", "Feature branch updates this readable text.\n")
    run(["git", "-C", feature_worktree, "mv", "old-name.txt", "renamed-file.txt"])
    write_file(feature_worktree / "image.bin", b"\x00\x11\x80feature-binary\xfe\x00")
    write_file(feature_worktree / "feature-only.txt", "A new text file on feature.\n")
    run(["git", "-C", feature_worktree, "add", "."])
    commit(feature_worktree, "Smoke: add text, rename and binary changes", 10)

    staged_main = repository / "local-state.txt"
    write_file(staged_main, "PRIVATE_BRANCH_STATUS_SENTINEL_MAIN_STAGED_9d2c\n")
    run(["git", "-C", repository, "add", "local-state.txt"])
    write_file(staged_main, "PRIVATE_BRANCH_STATUS_SENTINEL_MAIN_WORKTREE_1f8a\n")
    write_file(repository / "untracked-local.txt", "PRIVATE_BRANCH_STATUS_SENTINEL_MAIN_UNTRACKED_7b31\n")

    staged_feature = feature_worktree / "local-state.txt"
    write_file(staged_feature, "PRIVATE_BRANCH_STATUS_SENTINEL_FEATURE_STAGED_2c90\n")
    run(["git", "-C", feature_worktree, "add", "local-state.txt"])
    write_file(staged_feature, "PRIVATE_BRANCH_STATUS_SENTINEL_FEATURE_WORKTREE_4a17\n")
    write_file(feature_worktree / "untracked-local.txt", "PRIVATE_BRANCH_STATUS_SENTINEL_FEATURE_UNTRACKED_6e05\n")


def tree_snapshot(worktree: Path) -> dict[str, tuple[Any, ...]]:
    entries: dict[str, tuple[Any, ...]] = {}
    root_metadata = worktree.stat()
    entries["."] = ("directory", stat.S_IMODE(root_metadata.st_mode), root_metadata.st_mtime_ns)
    for current, directories, filenames in os.walk(worktree, topdown=True, followlinks=False):
        current_path = Path(current)
        directories[:] = sorted(name for name in directories if not (current_path == worktree and name == ".git"))
        filenames = sorted(name for name in filenames if not (current_path == worktree and name == ".git"))
        for name in directories + filenames:
            path = current_path / name
            relative = path.relative_to(worktree).as_posix()
            metadata = path.lstat()
            mode = stat.S_IMODE(metadata.st_mode)
            if stat.S_ISLNK(metadata.st_mode):
                entries[relative] = ("symlink", mode, metadata.st_mtime_ns, os.readlink(path))
            elif stat.S_ISREG(metadata.st_mode):
                entries[relative] = ("file", mode, metadata.st_mtime_ns, path.read_bytes())
            elif stat.S_ISDIR(metadata.st_mode):
                entries[relative] = ("directory", mode, metadata.st_mtime_ns)
            else:
                entries[relative] = ("other", mode, metadata.st_mtime_ns, metadata.st_size)
    return entries


def worktree_snapshot(worktree: Path) -> dict[str, Any]:
    git_dir = Path(git_text(worktree, "rev-parse", "--absolute-git-dir"))
    index_name = Path(git_text(worktree, "rev-parse", "--git-path", "index"))
    index_path = index_name if index_name.is_absolute() else git_dir / index_name
    index_info = index_path.stat()
    index_data = index_path.read_bytes()
    head_path = git_dir / "HEAD"
    return {
        "head_file": head_path.read_bytes(),
        "head": git(worktree, "rev-parse", "HEAD"),
        "branch": git(worktree, "symbolic-ref", "--quiet", "HEAD"),
        "index_bytes": index_data,
        "index_mtime_ns": index_info.st_mtime_ns,
        "index_mode": stat.S_IMODE(index_info.st_mode),
        "references": git(
            worktree,
            "for-each-ref",
            "--sort=refname",
            "--format=%(refname)%00%(objectname)%00%(symref)",
        ),
        "status": git(worktree, "status", "--porcelain=v2", "-z", "--untracked-files=all"),
        "staged_diff": git(worktree, "diff", "--cached", "--binary", "--no-ext-diff"),
        "unstaged_diff": git(worktree, "diff", "--binary", "--no-ext-diff"),
        "working_tree": tree_snapshot(worktree),
    }


def repository_state() -> dict[str, Any]:
    state = {
        "main": worktree_snapshot(repository),
        "feature": worktree_snapshot(feature_worktree),
        "worktree_registration": git(repository, "worktree", "list", "--porcelain", "-z"),
    }
    for name, worktree in (("main", repository), ("feature", feature_worktree)):
        index_name = Path(git_text(worktree, "rev-parse", "--git-path", "index"))
        git_dir = Path(git_text(worktree, "rev-parse", "--absolute-git-dir"))
        index_path = index_name if index_name.is_absolute() else git_dir / index_name
        if index_path.read_bytes() != state[name]["index_bytes"]:
            raise AssertionError(f"读取{name}状态时 Git 索引内容发生变化")
    return state


def digest(value: bytes) -> str:
    return hashlib.sha256(value).hexdigest()


def safe_value(value: Any) -> Any:
    if isinstance(value, bytes):
        return {"sha256": digest(value), "size": len(value)}
    if isinstance(value, dict):
        return {str(key): safe_value(item) for key, item in sorted(value.items(), key=lambda pair: str(pair[0]))}
    if isinstance(value, tuple):
        if value and value[0] == "file":
            return {"kind": value[0], "mode": value[1], "mtime_ns": value[2], "size": len(value[3]), "sha256": digest(value[3])}
        if value and value[0] == "symlink":
            return {"kind": value[0], "mode": value[1], "mtime_ns": value[2], "target_sha256": digest(str(value[3]).encode())}
        if value and value[0] == "directory":
            return {"kind": value[0], "mode": value[1], "mtime_ns": value[2]}
        return [safe_value(item) for item in value]
    if isinstance(value, list):
        return [safe_value(item) for item in value]
    return value


def safe_text(value: str) -> str:
    rendered = value.replace(str(fixture), "<fixture>").replace(str(fixture).replace("/", "\\"), "<fixture>")
    for marker in sentinels:
        rendered = rendered.replace(marker.decode(), "<redacted>")
    return rendered


def write_snapshot(name: str, state: dict[str, Any]) -> None:
    path = artifacts / name
    path.write_text(json.dumps(safe_value(state), ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def stop_server() -> None:
    global server, server_log_stream
    if server is not None:
        if server.poll() is None:
            server.terminate()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait(timeout=5)
        server = None
    if server_log_stream is not None:
        server_log_stream.close()
        server_log_stream = None
    if raw_server_log.exists():
        server_text = raw_server_log.read_text(encoding="utf-8", errors="replace")
        (artifacts / "server.log").write_text(safe_text(server_text), encoding="utf-8")


def assert_artifacts_sanitized() -> None:
    forbidden = [str(fixture).encode(), str(fixture).replace("/", "\\").encode(), *sentinels]
    for path in artifacts.iterdir():
        if path.is_file() and path.name != "server.raw.log":
            content = path.read_bytes()
            for marker in forbidden:
                if marker and marker in content:
                    raise AssertionError(f"持久化产物包含临时路径或哨兵内容：{path.name}")


def start_server() -> str:
    global server, server_log_stream
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    address = f"127.0.0.1:{port}"
    server_log_stream = raw_server_log.open("wb")
    server = subprocess.Popen(
        [str(binary), "serve", "--repo", str(repository), "--addr", address],
        stdout=server_log_stream,
        stderr=subprocess.STDOUT,
        env=os.environ.copy(),
    )
    base_url = f"http://{address}"
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        if server.poll() is not None:
            raise RuntimeError("branchdock serve --repo 提前退出")
        try:
            with urllib.request.urlopen(base_url, timeout=1) as response:
                if response.status == 200:
                    return base_url
        except (urllib.error.URLError, TimeoutError, ConnectionError):
            time.sleep(0.1)
    raise RuntimeError("branchdock serve --repo 未能及时启动")


def run_smoke() -> None:
    global browser
    create_fixture()
    progress.append("已建立 main 与 linked feature worktree，含文本、重命名、二进制差异及本地哨兵。")

    build = run(["go", "build", "-o", binary, "./cmd/branchdock"], cwd=root, timeout=180)
    if build.returncode:
        raise RuntimeError("构建 Branchdock CLI 失败：\n" + build.stderr.decode("utf-8", errors="replace"))
    progress.append("已从当前源码构建 Branchdock CLI。")

    before = repository_state()
    write_snapshot("snapshot-before.json", before)
    base_url = start_server()
    progress.append("已通过 branchdock serve --repo 启动真实网页服务。")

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
        context = browser.new_context(viewport={"width": 1440, "height": 1000})
        try:
            page = context.new_page()
            page.on("console", lambda message: console_errors.append(message.text) if message.type == "error" else None)
            page.on("pageerror", lambda error: page_errors.append(str(error)))
            page.on(
                "response",
                lambda response: server_errors.append(f"HTTP {response.status}") if response.status >= 500 else None,
            )
            response = page.goto(base_url, wait_until="networkidle", timeout=20000)
            if response is None or response.status != 200:
                raise AssertionError("网页首页没有成功加载")

            page.locator("#branch-status-rows tr").filter(has_text="feature").wait_for(state="visible", timeout=20000)
            page.wait_for_function(
                "() => document.querySelector('#branch-status-message')?.textContent.includes('已按 main 比较')",
                timeout=20000,
            )
            feature_row = page.locator("#branch-status-rows tr").filter(has_text="feature").first
            feature_row.screenshot(path=str(artifacts / "feature-status-row.png"), animations="disabled")
            feature_row.get_by_role("button", name="查看改动").click()

            result = page.locator("#branch-diff-result")
            result.locator(".branch-diff-summary").wait_for(state="visible", timeout=20000)
            summary = result.locator(".branch-diff-summary").inner_text()
            if "main ← feature" not in summary or "共同祖先：" not in summary:
                raise AssertionError("feature 状态行比较没有显示 main ← feature 及共同祖先")
            if "Smoke: add text, rename and binary changes" not in result.inner_text():
                raise AssertionError("目标 feature 提交没有显示在预览中")

            details = result.locator("details.branch-diff-file")
            expected_files = ("notes.txt", "old-name.txt", "renamed-file.txt", "image.bin", "feature-only.txt")
            rendered = result.inner_text()
            for expected in expected_files:
                if expected not in rendered:
                    raise AssertionError(f"文件预览缺少预期路径：{expected}")
            if details.count() < 4:
                raise AssertionError(f"预览文件数过少：{details.count()}")

            text_detail = details.filter(has_text="notes.txt").first
            text_detail.locator("summary").click()
            text_patch = text_detail.locator("pre").inner_text()
            if "-Shared base text." not in text_patch or "+Feature branch updates this readable text." not in text_patch:
                raise AssertionError("展开的文本差异不含基线和 feature 内容")

            rename_detail = details.filter(has_text="renamed-file.txt").first
            rename_detail.locator("summary").click()
            if "old-name.txt" not in rename_detail.locator("summary").inner_text():
                raise AssertionError("重命名预览未同时显示旧路径和新路径")

            binary_detail = details.filter(has_text="image.bin").first
            binary_detail.locator("summary").click()
            if "二进制文件，没有可显示的文本差异。" not in binary_detail.inner_text():
                raise AssertionError("二进制文件预览缺少安全提示")

            page.locator("#branch-diff-result").scroll_into_view_if_needed()
            result.screenshot(path=str(artifacts / "feature-diff-preview.png"), animations="disabled")
            progress.append("Playwright 点击 feature 状态行，展开并验证文本、重命名、二进制预览。")

            main_row = page.locator("#branch-status-rows tr").filter(has_text="main").first
            main_row.get_by_role("button", name="查看改动").click()
            page.wait_for_function(
                """() => {
                  const result = document.querySelector('#branch-diff-result');
                  const status = document.querySelector('#branch-diff-status');
                  return result?.innerText.includes('没有变更文件。') && status?.textContent === '比较完成。';
                }""",
                timeout=20000,
            )
            main_summary = page.locator("#branch-diff-result .branch-diff-summary").inner_text()
            if "main ← main" not in main_summary:
                raise AssertionError("main 状态行比较方向不是 main ← main")
            if page.locator("#branch-diff-result details.branch-diff-file").count() != 0:
                raise AssertionError("main 与 main 比较结果错误地包含变更文件")
            page.locator("#branch-diff-result").scroll_into_view_if_needed()
            page.locator("#branch-diff-result").screenshot(path=str(artifacts / "main-empty-compare.png"), animations="disabled")
            progress.append("Playwright 点击 main 状态行，验证 main ← main 的空比较。")
        finally:
            context.close()
            browser.close()
            browser = None

    stop_server()
    after = repository_state()
    write_snapshot("snapshot-after.json", after)
    changed = [key for key in before if before[key] != after[key]]
    if changed:
        raise AssertionError("页面浏览改变仓库状态：" + ", ".join(changed))
    if console_errors or page_errors or server_errors:
        raise AssertionError(
            f"浏览器或服务记录错误：console.error={console_errors!r}, "
            f"pageerror={page_errors!r}, HTTP 5xx={server_errors!r}"
        )
    progress.append("main 与 linked feature 的 HEAD、branch refs、索引字节/时间戳、Git 状态及完整文件快照均未改变。")
    progress.append("快照仅记录相对路径、元数据与 SHA-256；截图裁切到状态行或差异结果区域。")


def main() -> int:
    error_text = ""
    try:
        run_smoke()
    except Exception as error:
        error_text = safe_text(f"失败：{type(error).__name__}: {error}")
    finally:
        if browser is not None:
            browser.close()
        stop_server()
        if error_text:
            progress.append(error_text)
        log = "\n".join(progress) + "\n"
        (artifacts / "smoke.log").write_text(safe_text(log), encoding="utf-8")
        try:
            assert_artifacts_sanitized()
        except Exception as error:
            error_text = safe_text(f"产物脱敏检查失败：{error}")
            (artifacts / "smoke.log").write_text(log + error_text + "\n", encoding="utf-8")
    if error_text:
        print(error_text, file=sys.stderr, flush=True)
        print(f"冒烟日志与已有产物：{artifacts}", file=sys.stderr, flush=True)
        return 1
    print("Branch status preview smoke test passed.", flush=True)
    for line in progress:
        print(f"✓ {line}", flush=True)
    print(f"脱敏截图：{artifacts / 'feature-diff-preview.png'}", flush=True)
    print(f"脱敏产物目录：{artifacts}", flush=True)
    return 0


raise SystemExit(main())
PY
