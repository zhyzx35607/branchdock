#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-stash-files.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
binary="$temporary_dir/branchdock"
exports="$temporary_dir/exports"
expected="$temporary_dir/expected"
artifact_dir="${SMOKE_ARTIFACT_DIR:-$repo_root/artifacts}"
shared_file='资料夹/会议 记录.txt'
untracked_file='资料夹/未跟踪 原始.bin'
local_untracked='本地 临时文件.txt'

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

fail() {
  printf '暂存文件冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

for command_name in go git python3; do
  command -v "$command_name" >/dev/null 2>&1 || fail "缺少必需命令：$command_name"
done

if ! python3 -c 'import playwright.sync_api' >/dev/null 2>&1; then
  fail '缺少 Playwright Python 包；请按项目说明预先安装，脚本不会安装依赖'
fi

export GIT_AUTHOR_NAME='Branchdock Smoke Test'
export GIT_AUTHOR_EMAIL='branchdock-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export LC_ALL=C
export LANG=C.UTF-8

capture_repository_state() {
  local destination="$1"
  mkdir -p "$destination"
  git -C "$fixture_repo" symbolic-ref --quiet HEAD > "$destination/current-ref"
  git -C "$fixture_repo" rev-parse HEAD > "$destination/head"
  git -C "$fixture_repo" status --porcelain=v1 --untracked-files=all > "$destination/status"
  git -C "$fixture_repo" diff --binary --full-index > "$destination/worktree.diff"
  git -C "$fixture_repo" diff --cached --binary --full-index > "$destination/index.diff"
  git -C "$fixture_repo" stash list --format='%gd %H %gs' > "$destination/stashes"
  sha256sum "$fixture_repo/$local_untracked" > "$destination/local-untracked.sha256"
}

mkdir -p "$fixture_repo/资料夹" "$exports" "$expected" "$artifact_dir"
git init --quiet --initial-branch=main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null

printf '基线内容\n' > "$fixture_repo/$shared_file"
git -C "$fixture_repo" add -- "$shared_file"
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立暂存文件基线'

printf '第一条暂存：暂存区版本\n关键词：会议记录\n' > "$fixture_repo/$shared_file"
git -C "$fixture_repo" add -- "$shared_file"
printf '第一条暂存：工作区版本\n关键词：会议记录\n' > "$fixture_repo/$shared_file"
git -C "$fixture_repo" stash push --quiet --include-untracked -m '第一条：同一路径双版本'
stash_one_oid="$(git -C "$fixture_repo" rev-parse 'stash@{0}')"

printf '第二条暂存：独立工作区版本\n关键词：会议记录\n' > "$fixture_repo/$shared_file"
git -C "$fixture_repo" stash push --quiet --include-untracked -m '第二条：同一路径另一版本'
stash_two_oid="$(git -C "$fixture_repo" rev-parse 'stash@{0}')"

printf '第三条暂存：含未跟踪文件\n关键词：会议记录\n' > "$fixture_repo/$shared_file"
printf '\000\377\001stash-bytes\n\200\xfe\000' > "$fixture_repo/$untracked_file"
git -C "$fixture_repo" stash push --quiet --include-untracked -m '第三条：未跟踪二进制'
stash_three_oid="$(git -C "$fixture_repo" rev-parse 'stash@{0}')"

printf '当前工作区的暂存版本\n' > "$fixture_repo/$shared_file"
git -C "$fixture_repo" add -- "$shared_file"
printf '当前工作区的未暂存版本\n' > "$fixture_repo/$shared_file"
printf '保留在本地的未跟踪内容\n' > "$fixture_repo/$local_untracked"

git -C "$fixture_repo" show "$stash_one_oid^2:$shared_file" > "$expected/index.txt"
git -C "$fixture_repo" show "$stash_one_oid:$shared_file" > "$expected/worktree.txt"
git -C "$fixture_repo" show "$stash_two_oid:$shared_file" > "$expected/second-worktree.txt"
git -C "$fixture_repo" show "$stash_three_oid^3:$untracked_file" > "$expected/untracked.bin"

printf '构建 Branchdock CLI 并验证真实暂存数据……\n'
go build -o "$binary" .

before_cli="$temporary_dir/state-before-cli"
after_cli="$temporary_dir/state-after-cli"
capture_repository_state "$before_cli"

if ! "$binary" stash files --repo "$fixture_repo" --query '会议 记录' --json > "$temporary_dir/search.json" 2> "$temporary_dir/cli.stderr"; then
  fail 'stash files 搜索命令失败'
fi
python3 - "$temporary_dir/search.json" "$shared_file" "$stash_one_oid" <<'PY'
import json
import sys

with open(sys.argv[1], encoding="utf-8") as stream:
    matches = json.load(stream)
path, oid = sys.argv[2:]
assert isinstance(matches, list) and matches, "搜索结果不是非空 JSON 数组"
entries = [match for match in matches if match.get("path") == path]
assert entries, "搜索结果没有中文空格路径"
versions = {(match.get("oid"), match.get("version")) for match in entries}
assert (oid, "index") in versions, "没有找到第一条暂存的 index 版本"
assert (oid, "worktree") in versions, "没有找到第一条暂存的 worktree 版本"
PY

if ! "$binary" stash diff-file --repo "$fixture_repo" --ref "$stash_one_oid" --file "$shared_file" --version index --json > "$temporary_dir/index-diff.json" 2> "$temporary_dir/cli.stderr"; then
  fail 'stash diff-file 比较暂存区版本失败'
fi
python3 - "$temporary_dir/index-diff.json" "$fixture_repo/$shared_file" <<'PY'
import json
import sys

with open(sys.argv[1], encoding="utf-8") as stream:
    result = json.load(stream)
with open(sys.argv[2], encoding="utf-8") as stream:
    current = stream.read()
serialized = json.dumps(result, ensure_ascii=False)
assert "第一条暂存：暂存区版本" in serialized, "差异结果缺少暂存区内容"
assert "当前工作区的未暂存版本" in serialized or current in serialized, "差异结果缺少当前工作区内容"
PY

"$binary" stash export-file --repo "$fixture_repo" --ref "$stash_one_oid" --file "$shared_file" --version index --out "$exports/会议记录-暂存区.txt" > /dev/null 2> "$temporary_dir/cli.stderr" || fail '导出 index 版本失败'
"$binary" stash export-file --repo "$fixture_repo" --ref "$stash_one_oid" --file "$shared_file" --version worktree --out "$exports/会议记录-工作区.txt" > /dev/null 2> "$temporary_dir/cli.stderr" || fail '导出 worktree 版本失败'
"$binary" stash export-file --repo "$fixture_repo" --ref "$stash_two_oid" --file "$shared_file" --version worktree --out "$exports/会议记录-第二条.txt" > /dev/null 2> "$temporary_dir/cli.stderr" || fail '导出第二条暂存版本失败'
"$binary" stash export-file --repo "$fixture_repo" --ref "$stash_three_oid" --file "$untracked_file" --version untracked --out "$exports/未跟踪二进制.bin" > /dev/null 2> "$temporary_dir/cli.stderr" || fail '导出 -u 未跟踪文件失败'
cmp "$expected/index.txt" "$exports/会议记录-暂存区.txt" || fail '导出的 index 版本字节不匹配'
cmp "$expected/worktree.txt" "$exports/会议记录-工作区.txt" || fail '导出的 worktree 版本字节不匹配'
cmp "$expected/second-worktree.txt" "$exports/会议记录-第二条.txt" || fail '导出的第二条暂存字节不匹配'
cmp "$expected/untracked.bin" "$exports/未跟踪二进制.bin" || fail '导出的未跟踪二进制字节不匹配'

printf '目标已存在时不得覆盖：原始内容\n' > "$exports/不可覆盖.txt"
cp "$exports/不可覆盖.txt" "$expected/不可覆盖.txt"
if "$binary" stash export-file --repo "$fixture_repo" --ref "$stash_one_oid" --file "$shared_file" --version worktree --out "$exports/不可覆盖.txt" > /dev/null 2> "$temporary_dir/overwrite.stderr"; then
  fail 'export-file 意外覆盖了已存在的文件'
fi
cmp "$expected/不可覆盖.txt" "$exports/不可覆盖.txt" || fail '拒绝覆盖时更改了目标文件内容'

capture_repository_state "$after_cli"
diff -ru "$before_cli" "$after_cli" > /dev/null || fail 'CLI 操作更改了 HEAD、状态、差异、暂存列表或本地未跟踪文件'

printf 'Playwright 将验证网页搜索、版本预览与下载……\n'
before_web="$temporary_dir/state-before-web"
capture_repository_state "$before_web"
python3 - "$binary" "$fixture_repo" "$artifact_dir" "$exports" "$expected" "$shared_file" "$stash_one_oid" "$temporary_dir" <<'PY'
import os
import re
import subprocess
import sys
import time
from pathlib import Path

from playwright.sync_api import Error as PlaywrightError
from playwright.sync_api import sync_playwright

binary, repository, artifact_dir, exports, expected, shared_file, stash_oid, temporary_dir = sys.argv[1:]
repository_path = Path(repository)
artifact_path = Path(artifact_dir)
exports_path = Path(exports)
expected_path = Path(expected)
stderr_path = Path(temporary_dir) / "branchdock-stash-files-server.stderr"
stderr_stream = open(stderr_path, "wb")
server = subprocess.Popen(
    [binary, "serve", "--repo", repository, "--addr", "127.0.0.1:0"],
    stdout=subprocess.PIPE,
    stderr=stderr_stream,
    bufsize=0,
)
server_output = bytearray()
base_url = None
console_errors = []
page_errors = []
server_errors = []

def close_server():
    if server.poll() is None:
        server.terminate()
        try:
            server.wait(timeout=5)
        except subprocess.TimeoutExpired:
            server.kill()
            server.wait(timeout=5)
    if server.stdout:
        server.stdout.close()
    stderr_stream.close()

try:
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        if server.poll() is not None:
            raise RuntimeError("本地网页服务提前退出")
        chunk = os.read(server.stdout.fileno(), 4096)
        if chunk:
            server_output.extend(chunk)
            found = re.search(rb"http://127\.0\.0\.1:\d+", server_output)
            if found:
                base_url = found.group(0).decode("ascii")
                break
        else:
            time.sleep(0.05)
    if base_url is None:
        raise RuntimeError("本地网页服务未在时限内启动")

    with sync_playwright() as playwright:
        browser = None
        try:
            try:
                browser = playwright.chromium.launch(headless=True)
            except PlaywrightError as error:
                if "Executable doesn't exist" in str(error) or "browserType.launch" in str(error):
                    raise RuntimeError("未找到已安装的 Playwright Chromium；脚本不会安装浏览器") from None
                raise RuntimeError("Playwright Chromium 启动失败") from None
            page = browser.new_page(viewport={"width": 1440, "height": 1000}, accept_downloads=True)
            page.on("console", lambda message: console_errors.append(message.text) if message.type == "error" else None)
            page.on("pageerror", lambda error: page_errors.append(str(error)))
            page.on("response", lambda response: server_errors.append(response.url.split("?", 1)[0]) if response.status >= 500 else None)
            response = page.goto(base_url, wait_until="networkidle", timeout=20000)
            if response is None or response.status >= 400:
                raise RuntimeError("网页首页加载失败")

            page.get_by_role("button", name="查找暂存文件").first.click(timeout=10000)
            form = page.locator("#stash-file-search")
            form.wait_for(state="visible", timeout=10000)
            form.locator('input[name="query"]').fill("会议 记录")
            form.get_by_role("button", name="查找").click()
            results = page.locator("#stash-file-results")
            results.locator("[data-stash-file-group]").first.wait_for(state="visible", timeout=20000)
            result_text = results.inner_text()
            if shared_file not in result_text:
                raise RuntimeError("网页搜索结果缺少目标相对路径")
            if repository in result_text:
                raise RuntimeError("网页搜索结果包含临时仓库绝对路径")
            search_screenshot = artifact_path / "stash-files-search.png"
            results.screenshot(path=str(search_screenshot), animations="disabled")

            cards = results.locator("[data-stash-file-group]")
            selected_card = None
            for index in range(cards.count()):
                card = cards.nth(index)
                text = card.inner_text()
                if "index" in text.lower() or "暂存区" in text:
                    selected_card = card
                    break
            if selected_card is None:
                selected_card = cards.first
            version_select = selected_card.locator("[data-stash-file-version]")
            if version_select.count():
                options = version_select.locator("option").all_text_contents()
                index_option = next((option for option in options if "index" in option.lower() or "暂存区" in option), None)
                if index_option:
                    version_select.select_option(label=index_option)
            preview_button = selected_card.locator("[data-stash-file-preview]")
            preview_button.click()
            preview = page.locator("#stash-file-preview")
            preview.locator("pre").wait_for(state="visible", timeout=20000)
            preview_text = preview.inner_text()
            if "第一条暂存：暂存区版本" not in preview_text and "第一条暂存区版本" not in preview_text:
                raise RuntimeError("网页文件差异预览没有显示所选 index 版本")
            if "当前工作区的未暂存版本" not in preview_text:
                raise RuntimeError("网页文件差异预览没有显示当前工作区内容")
            preview_screenshot = artifact_path / "stash-files-preview.png"
            preview.screenshot(path=str(preview_screenshot), animations="disabled")

            download_link = selected_card.locator("[data-stash-file-download]")
            if download_link.count() == 0:
                raise RuntimeError("搜索结果没有文件下载操作")
            with page.expect_download(timeout=20000) as download_info:
                download_link.click()
            download = download_info.value
            download_path = exports_path / "网页下载-会议记录-暂存区.txt"
            download.save_as(str(download_path))
            if not download_path.is_file() or download_path.read_bytes() != (expected_path / "index.txt").read_bytes():
                raise RuntimeError("网页下载内容与 Git 暂存区对象字节不一致")

            if console_errors or page_errors or server_errors:
                raise RuntimeError("浏览器产生 console.error、pageerror 或 HTTP 5xx")
        finally:
            if browser is not None:
                browser.close()
finally:
    close_server()

print("Playwright 搜索、预览、下载与字节校验通过")
print("截图：stash-files-search.png、stash-files-preview.png")
PY

after_web="$temporary_dir/state-after-web"
capture_repository_state "$after_web"
diff -ru "$before_web" "$after_web" > /dev/null || fail '网页操作更改了 HEAD、状态、差异、暂存列表或本地未跟踪文件'

printf '暂存文件 CLI 与 Playwright 冒烟测试通过。截图位于：%s\n' "${artifact_dir#"$repo_root"/}"
