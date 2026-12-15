#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd -P "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-commit-patch-export.XXXXXX")"
source_repo="$temporary_dir/source repo"
cli_receiver="$temporary_dir/CLI receiver"
http_receiver="$temporary_dir/HTTP receiver"
binary="$temporary_dir/branchdock"
cli_patch="$temporary_dir/cli.patch"
http_patch="$temporary_dir/http.patch"
browser_patch="$temporary_dir/browser.patch"
artifact_dir="$repo_root/artifacts/commit-patch-export"
detail_screenshot="$artifact_dir/commit-detail.png"
server_log="$temporary_dir/web.log"
commit_message="$temporary_dir/commit-message.txt"
relative_file='资料 folder/接口说明.txt'
server_pid=""

cleanup() {
  if [[ -n "$server_pid" ]]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

fail() {
  printf '提交补丁导出冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

for command_name in go git python3 mktemp; do
  command -v "$command_name" >/dev/null 2>&1 || fail "missing required command: $command_name"
done
python3 -c 'import playwright.sync_api' >/dev/null 2>&1 || \
  fail '缺少 Playwright Python 包；请预先安装，脚本不会安装依赖'
mkdir -p "$artifact_dir"

export GIT_AUTHOR_NAME='Branchdock Smoke Test'
export GIT_AUTHOR_EMAIL='branchdock-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export LC_ALL=C.UTF-8

configure_repository() {
  local repository="$1"
  git -C "$repository" config user.name "$GIT_AUTHOR_NAME"
  git -C "$repository" config user.email "$GIT_AUTHOR_EMAIL"
  git -C "$repository" config core.hooksPath /dev/null
}

capture_source_state() {
  local destination="$1"
  mkdir -p "$destination"
  git -C "$source_repo" symbolic-ref --quiet HEAD > "$destination/branch"
  git -C "$source_repo" rev-parse HEAD > "$destination/head"
  git -C "$source_repo" status --porcelain=v2 --untracked-files=all > "$destination/status"
  git -C "$source_repo" for-each-ref --sort=refname \
    --format='%(refname) %(objectname)' refs/heads > "$destination/branches"
}

printf '正在构建 Branchdock 命令行程序……\n'
(cd "$repo_root" && go build -o "$binary" ./cmd/branchdock)

git init --quiet --initial-branch=main "$source_repo"
configure_repository "$source_repo"
printf 'base line\n' > "$source_repo/base.txt"
git -C "$source_repo" add -- base.txt
git -C "$source_repo" commit --quiet -m '建立提交补丁导出基线'
base_commit="$(git -C "$source_repo" rev-parse HEAD)"

git clone --quiet "$source_repo" "$cli_receiver"
git clone --quiet "$source_repo" "$http_receiver"
configure_repository "$cli_receiver"
configure_repository "$http_receiver"
[[ "$(git -C "$cli_receiver" rev-parse HEAD)" == "$base_commit" ]] || fail 'CLI receiver does not share the source baseline'
[[ "$(git -C "$http_receiver" rev-parse HEAD)" == "$base_commit" ]] || fail 'HTTP receiver does not share the source baseline'

mkdir -p "$source_repo/$(dirname "$relative_file")"
printf '第一行：源提交中的中文路径内容。\n第二行：补丁应完整保留。\n' > "$source_repo/$relative_file"
git -C "$source_repo" add -- "$relative_file"
cat > "$commit_message" <<'EOF'
提交补丁导出：支持中文路径

第一段说明：提交说明必须保留多行。
第二段说明：命令行与网页补丁应完全一致。
EOF
git -C "$source_repo" commit --quiet --file "$commit_message"
target_commit="$(git -C "$source_repo" rev-parse HEAD)"

git -C "$source_repo" switch --quiet --create merge-side "$base_commit"
printf 'side branch line\n' > "$source_repo/side-branch.txt"
git -C "$source_repo" add -- side-branch.txt
git -C "$source_repo" commit --quiet -m '创建合并提交烟测分支'
git -C "$source_repo" switch --quiet main
git -C "$source_repo" merge --quiet --no-ff --no-edit merge-side
merge_commit="$(git -C "$source_repo" rev-parse HEAD)"
[[ "$(git -C "$source_repo" rev-list --parents -n 1 "$merge_commit" | wc -w | tr -d ' ')" -eq 3 ]] || \
  fail 'merge fixture is not a two-parent merge commit'

before_state="$temporary_dir/source-state-before"
after_state="$temporary_dir/source-state-after"
capture_source_state "$before_state"

printf '通过命令行导出普通提交……\n'
if ! "$binary" commit-patch --root "$source_repo" --commit "$target_commit" --output "$cli_patch" \
  > "$temporary_dir/cli-output.txt" 2>&1; then
  cat "$temporary_dir/cli-output.txt" >&2
  fail 'commit-patch CLI command failed'
fi
[[ -s "$cli_patch" ]] || fail 'CLI did not write a non-empty patch'

printf '在临时本机端口启动网页服务……\n'
server_port="$(python3 -c 'import socket; listener = socket.socket(); listener.bind(("127.0.0.1", 0)); print(listener.getsockname()[1]); listener.close()')"
server_url="http://127.0.0.1:$server_port"
"$binary" web --root "$source_repo" --addr "127.0.0.1:$server_port" > "$server_log" 2>&1 &
server_pid=$!
for _ in $(seq 1 100); do
  if ! kill -0 "$server_pid" 2>/dev/null; then
    cat "$server_log" >&2
    fail '网页服务尚未就绪便已退出'
  fi
  if python3 - "$server_url" <<'PY' >/dev/null 2>&1
import sys
import urllib.request

try:
    with urllib.request.urlopen(sys.argv[1] + "/", timeout=1) as response:
        raise SystemExit(0 if response.status == 200 else 1)
except Exception:
    raise SystemExit(1)
PY
  then
    break
  fi
  sleep 0.1
done
if ! python3 - "$server_url" <<'PY' >/dev/null 2>&1
import sys
import urllib.request

try:
    with urllib.request.urlopen(sys.argv[1] + "/", timeout=1) as response:
        raise SystemExit(0 if response.status == 200 else 1)
except Exception:
    raise SystemExit(1)
PY
then
  cat "$server_log" >&2
  fail '等待网页服务就绪超时'
fi

printf '通过 HTTP 获取提交详情与补丁……\n'
SMOKE_SERVER_URL="$server_url" \
SMOKE_COMMIT="$target_commit" \
SMOKE_HTTP_PATCH="$http_patch" \
SMOKE_COMMIT_SUBJECT='提交补丁导出：支持中文路径' \
SMOKE_MESSAGE_LINE_ONE='第一段说明：提交说明必须保留多行。' \
SMOKE_MESSAGE_LINE_TWO='第二段说明：命令行与网页补丁应完全一致。' \
SMOKE_RELATIVE_FILE="$relative_file" \
python3 - <<'PY'
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request

base_url = os.environ["SMOKE_SERVER_URL"]
commit = os.environ["SMOKE_COMMIT"]
query = urllib.parse.urlencode({"commit": commit})


def get(path):
    request = urllib.request.Request(base_url + path, headers={"Accept": "application/json"})
    try:
        with urllib.request.urlopen(request, timeout=10) as response:
            if response.status != 200:
                raise SystemExit(f"HTTP {path} returned {response.status}")
            return response.read()
    except urllib.error.URLError as error:
        raise SystemExit(f"HTTP {path} failed: {error}") from error


details_bytes = get("/api/worktrees/commit?" + query)
try:
    details = json.loads(details_bytes)
except (UnicodeDecodeError, json.JSONDecodeError) as error:
    raise SystemExit(f"commit details endpoint did not return JSON: {error}") from error


def string_values(value):
    if isinstance(value, str):
        yield value
    elif isinstance(value, dict):
        for nested in value.values():
            yield from string_values(nested)
    elif isinstance(value, list):
        for nested in value:
            yield from string_values(nested)


details_text = "\n".join(string_values(details))
expected_details = (
    commit[:12],
    os.environ["SMOKE_COMMIT_SUBJECT"],
    os.environ["SMOKE_MESSAGE_LINE_ONE"],
    os.environ["SMOKE_MESSAGE_LINE_TWO"],
    os.environ["SMOKE_RELATIVE_FILE"],
)
for expected in expected_details:
    if expected not in details_text:
        raise SystemExit(f"commit details JSON omitted expected value: {expected}")

patch = get("/api/worktrees/commit/patch?" + query)
if not patch:
    raise SystemExit("patch download endpoint returned an empty patch")
with open(os.environ["SMOKE_HTTP_PATCH"], "wb") as output:
    output.write(patch)
PY

printf '通过 Playwright 比较分支、查看详情并下载补丁……\n'
SMOKE_SERVER_URL="$server_url" \
SMOKE_COMMIT="$target_commit" \
SMOKE_COMMIT_SUBJECT='提交补丁导出：支持中文路径' \
SMOKE_MESSAGE_LINE_ONE='第一段说明：提交说明必须保留多行。' \
SMOKE_MESSAGE_LINE_TWO='第二段说明：命令行与网页补丁应完全一致。' \
SMOKE_RELATIVE_FILE="$relative_file" \
SMOKE_CLI_PATCH="$cli_patch" \
SMOKE_HTTP_PATCH="$http_patch" \
SMOKE_BROWSER_PATCH="$browser_patch" \
SMOKE_DETAIL_SCREENSHOT="$detail_screenshot" \
SMOKE_PRIVATE_PATH="$source_repo" \
python3 - <<'PY'
import os
from pathlib import Path
from urllib.parse import parse_qs, urlparse

from playwright.sync_api import Error as PlaywrightError
from playwright.sync_api import expect, sync_playwright


base_url = os.environ["SMOKE_SERVER_URL"]
commit = os.environ["SMOKE_COMMIT"]
subject = os.environ["SMOKE_COMMIT_SUBJECT"]
message_lines = (
    os.environ["SMOKE_MESSAGE_LINE_ONE"],
    os.environ["SMOKE_MESSAGE_LINE_TWO"],
)
relative_file = os.environ["SMOKE_RELATIVE_FILE"]
detail_screenshot = Path(os.environ["SMOKE_DETAIL_SCREENSHOT"])

with sync_playwright() as playwright:
    try:
        browser = playwright.chromium.launch(headless=True)
    except PlaywrightError as error:
        if "Executable doesn't exist" in str(error):
            raise SystemExit("未找到已安装的 Playwright Chromium；脚本不会安装浏览器") from None
        raise SystemExit(f"Playwright Chromium 启动失败：{error}") from None

    context = browser.new_context(
        viewport={"width": 1440, "height": 1000},
        accept_downloads=True,
    )
    try:
        page = context.new_page()
        response = page.goto(base_url + "/", wait_until="networkidle", timeout=20000)
        if response is None or response.status != 200:
            raise AssertionError("网页首页没有成功加载")

        form = page.locator("#branch-diff-form")
        base_select = form.locator('select[name="base"]')
        target_select = form.locator('select[name="target"]')
        expect(base_select.locator('option[value="merge-side"]')).to_be_attached()
        expect(target_select.locator('option[value="main"]')).to_be_attached()
        base_select.select_option("merge-side")
        target_select.select_option("main")
        form.get_by_role("button", name="比较分支").click()
        expect(page.locator("#branch-diff-status")).to_have_text("比较完成。", timeout=10000)

        target_commit_row = page.locator(".branch-diff-commit-row").filter(has_text=subject)
        expect(target_commit_row).to_have_count(1)
        target_commit_row.get_by_role("button", name="查看详情").click()

        detail = page.locator("#commit-detail")
        expect(detail).to_be_visible()
        expect(page.locator("#commit-detail-status")).to_have_text("提交详情已加载。", timeout=10000)
        detail_text = detail.inner_text()
        for expected in (commit, subject, *message_lines, relative_file):
            if expected not in detail_text:
                raise AssertionError(f"提交详情面板未显示预期内容：{expected}")
        if os.environ["SMOKE_PRIVATE_PATH"] in detail_text:
            raise AssertionError("提交详情面板泄露了临时仓库绝对路径")

        with page.expect_download() as download_info:
            page.get_by_role("link", name="下载 Git format-patch").click()
        download = download_info.value
        download.save_as(os.environ["SMOKE_BROWSER_PATCH"])

        patch_link = page.get_by_role("link", name="下载 Git format-patch")
        patch_query = parse_qs(urlparse(patch_link.get_attribute("href")).query)
        if patch_query.get("hash") != [commit]:
            raise AssertionError("浏览器补丁下载链接未指向所选普通提交")

        cli_patch = Path(os.environ["SMOKE_CLI_PATCH"]).read_bytes()
        http_patch = Path(os.environ["SMOKE_HTTP_PATCH"]).read_bytes()
        browser_patch = Path(os.environ["SMOKE_BROWSER_PATCH"]).read_bytes()
        if not browser_patch:
            raise AssertionError("浏览器下载的补丁为空")
        if browser_patch != cli_patch or browser_patch != http_patch:
            raise AssertionError("浏览器下载、CLI 与 HTTP 补丁字节不一致")

        detail.screenshot(path=str(detail_screenshot))
    finally:
        context.close()
        browser.close()

if not detail_screenshot.is_file() or detail_screenshot.stat().st_size == 0:
    raise SystemExit("未能保存提交详情面板截图")
print("Playwright 分支比较、提交详情、补丁下载与字节校验通过")
PY

if ! cmp -s "$cli_patch" "$http_patch"; then
  fail '命令行与网页导出的补丁内容不一致'
fi

printf '分别使用 git am 应用导出的补丁……\n'
git -C "$cli_receiver" am --quiet "$cli_patch"
git -C "$http_receiver" am --quiet "$http_patch"

for receiver in "$cli_receiver" "$http_receiver"; do
  [[ "$(git -C "$receiver" rev-parse HEAD^)" == "$base_commit" ]] || \
    fail "patch application in '$receiver' did not preserve the common baseline parent"
  cmp "$source_repo/$relative_file" "$receiver/$relative_file" || \
    fail "patch application in '$receiver' produced different file contents"
  git -C "$receiver" show -s --format=%B HEAD > "$temporary_dir/receiver-message.txt"
  git -C "$source_repo" show -s --format=%B "$target_commit" > "$temporary_dir/source-message.txt"
  if ! cmp -s "$temporary_dir/source-message.txt" "$temporary_dir/receiver-message.txt"; then
    diff -u "$temporary_dir/source-message.txt" "$temporary_dir/receiver-message.txt" >&2 || true
    fail "patch application in '$receiver' did not preserve the full multi-line commit message"
  fi
done

printf '验证合并提交会被拒绝……\n'
if "$binary" commit-patch --root "$source_repo" --commit "$merge_commit" \
  --output "$temporary_dir/merge.patch" > "$temporary_dir/merge-output.txt" 2>&1; then
  cat "$temporary_dir/merge-output.txt" >&2
  fail 'commit-patch 意外接受了合并提交'
fi
grep -Fq -- '合并提交' "$temporary_dir/merge-output.txt" || {
  cat "$temporary_dir/merge-output.txt" >&2
  fail 'commit-patch 拒绝合并提交的原因不符合预期'
}
[[ ! -s "$temporary_dir/merge.patch" ]] || fail '拒绝合并提交后仍生成了非空补丁文件'

capture_source_state "$after_state"
if ! diff -ru "$before_state" "$after_state"; then
  fail '命令行或网页导出改变了源仓库分支、HEAD、分支引用或工作区状态'
fi

printf '通过：命令行、HTTP 与浏览器补丁内容一致，可由 git am 应用，保留中文路径和多行提交说明，拒绝合并提交，且源仓库状态未改变。\n'
printf '提交详情截图：%s\n' "${detail_screenshot#"$repo_root"/}"
