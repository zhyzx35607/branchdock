#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd -P "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="$(realpath -m -- "${TMPDIR:-/tmp}")"
artifact_root="$(realpath -m -- "${SMOKE_ARTIFACT_DIR:-${TMPDIR:-/tmp}/branchdock-stash-restore-artifacts}")"

fail() {
  printf '暂存恢复冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

case "$temporary_root/" in
  "$repo_root/"*) fail 'TMPDIR 位于仓库内；请使用仓库外的临时目录' ;;
esac
case "$artifact_root/" in
  "$repo_root/"*) fail 'SMOKE_ARTIFACT_DIR 位于仓库内；请使用仓库外的产物目录' ;;
esac

temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-stash-restore.XXXXXX")"
mkdir -p "$artifact_root"
artifact_dir="$(mktemp -d "${artifact_root%/}/run.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo with spaces"
cli_worktree="$temporary_dir/CLI target worktree"
web_worktree="$temporary_dir/Web target worktree"
collision_worktree="$temporary_dir/Collision target worktree"
conflict_worktree="$temporary_dir/Conflict target worktree"
binary="$temporary_dir/branchdock"

cli_file='资料 folder/CLI staged file.txt'
web_file='资料 folder/Web restore file.txt'
local_file='本地预览 folder/keep local edits.txt'
collision_file='untracked collision folder/local file.txt'
conflict_file='conflict folder/shared file.txt'

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

for command_name in go git python3 realpath mktemp sha256sum find sort xargs awk grep dirname cmp cp cat; do
  command -v "$command_name" >/dev/null 2>&1 || fail "缺少必需命令：$command_name"
done

if ! python3 -c 'import playwright.sync_api' >/dev/null 2>&1; then
  fail '缺少 Playwright Python 包；请预先安装，脚本不会安装依赖'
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

capture_state() {
  local worktree="$1"
  local destination="$2"
  mkdir -p "$destination"
  git -C "$worktree" rev-parse HEAD > "$destination/head"
  git -C "$worktree" symbolic-ref --quiet --short HEAD > "$destination/branch" || printf 'DETACHED\n' > "$destination/branch"
  git -C "$worktree" status --porcelain=v2 --untracked-files=all > "$destination/status"
  git -C "$worktree" diff --binary --full-index > "$destination/worktree.diff"
  git -C "$worktree" diff --cached --binary --full-index > "$destination/index.diff"
  git -C "$worktree" ls-files --unmerged > "$destination/unmerged-index"
  (
    cd "$worktree"
    find . -path './.git' -prune -o -type f -print0 | sort -z | xargs -0 -r sha256sum --
  ) > "$destination/files.sha256"
  git -C "$fixture_repo" stash list --format='%gd %H %gs' > "$destination/stashes"
}

stash_ref_for_oid() {
  git -C "$fixture_repo" stash list --format='%gd %H' |
    awk -v selected="$1" '$2 == selected && ref == "" { ref = $1 } END { if (ref != "") print ref }'
}

assert_stash_present() {
  git -C "$fixture_repo" stash list --format='%H' | grep -Fx -- "$1" >/dev/null || fail "暂存 $1 未保留"
}

create_stash() {
  local message="$1"
  local path="$2"
  local staged_text="$3"
  local worktree_text="$4"
  printf '%s\n' "$staged_text" > "$fixture_repo/$path"
  git -C "$fixture_repo" add -- "$path"
  printf '%s\n' "$worktree_text" > "$fixture_repo/$path"
  git -C "$fixture_repo" stash push --quiet --include-untracked --message "$message"
  local oid
  oid="$(git -C "$fixture_repo" rev-parse 'stash@{0}')"
  printf '%s\n' "$oid"
}

mkdir -p \
  "$fixture_repo/$(dirname "$cli_file")" \
  "$fixture_repo/$(dirname "$local_file")" \
  "$fixture_repo/$(dirname "$collision_file")" \
  "$fixture_repo/$(dirname "$conflict_file")"
git init --quiet --initial-branch=main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null
printf 'CLI base\n' > "$fixture_repo/$cli_file"
printf 'Web base\n' > "$fixture_repo/$web_file"
printf 'local base\n' > "$fixture_repo/$local_file"
printf 'conflict base\n' > "$fixture_repo/$conflict_file"
git -C "$fixture_repo" add -- "$cli_file" "$web_file" "$local_file" "$conflict_file"
git -C "$fixture_repo" commit --quiet -m '冒烟夹具：基线提交'
base_commit="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" worktree add --quiet --detach "$cli_worktree" "$base_commit"
git -C "$fixture_repo" worktree add --quiet --detach "$web_worktree" "$base_commit"
git -C "$fixture_repo" worktree add --quiet --detach "$collision_worktree" "$base_commit"
git -C "$fixture_repo" worktree add --quiet --detach "$conflict_worktree" "$base_commit"

cli_stash_oid="$(create_stash 'Smoke CLI staged/worktree restore' "$cli_file" 'CLI staged version' 'CLI worktree version')"
web_stash_oid="$(create_stash 'Smoke browser staged/worktree restore' "$web_file" 'Browser staged version' 'Browser worktree version')"
mkdir -p "$fixture_repo/$(dirname "$collision_file")"
printf 'Stashed untracked source content\n' > "$fixture_repo/$collision_file"
git -C "$fixture_repo" stash push --quiet --include-untracked --message 'Smoke refuse untracked overwrite'
collision_stash_oid="$(git -C "$fixture_repo" rev-parse 'stash@{0}')"
printf 'Conflict stash version\n' > "$fixture_repo/$conflict_file"
git -C "$fixture_repo" stash push --quiet --message 'Smoke merge conflict'
conflict_stash_oid="$(git -C "$fixture_repo" rev-parse 'stash@{0}')"

mkdir -p "$collision_worktree/$(dirname "$collision_file")"
printf 'Local collision content must survive\n' > "$collision_worktree/$collision_file"
printf 'Local conflict worktree version\n' > "$conflict_worktree/$conflict_file"
git -C "$conflict_worktree" add -- "$conflict_file"
git -C "$conflict_worktree" commit --quiet -m '冒烟夹具：创建冲突目标改动'
printf 'Local unstaged preview version\n' > "$web_worktree/$local_file"

mkdir -p "$temporary_dir/expected"
git -C "$fixture_repo" show "$cli_stash_oid^2:$cli_file" > "$temporary_dir/expected/cli-index"
git -C "$fixture_repo" show "$cli_stash_oid:$cli_file" > "$temporary_dir/expected/cli-worktree"
git -C "$fixture_repo" show "$web_stash_oid^2:$web_file" > "$temporary_dir/expected/web-index"
git -C "$fixture_repo" show "$web_stash_oid:$web_file" > "$temporary_dir/expected/web-worktree"

printf '构建 Branchdock CLI；临时仓库和产物均位于仓库外……\n'
go build -o "$binary" .

if ! "$binary" stash list --repo "$fixture_repo" --diff > "$artifact_dir/cli-stash-list-diff.txt" 2>&1; then
  cat "$artifact_dir/cli-stash-list-diff.txt" >&2
  fail 'CLI 暂存列表差异预览失败'
fi
grep -F -- "$cli_file" "$artifact_dir/cli-stash-list-diff.txt" >/dev/null || fail 'CLI 暂存差异预览未列出目标文件'
grep -F -- 'CLI worktree version' "$artifact_dir/cli-stash-list-diff.txt" >/dev/null || fail 'CLI 暂存差异预览未显示暂存文件内容'

cli_ref="$(stash_ref_for_oid "$cli_stash_oid")"
[[ -n "$cli_ref" ]] || fail '无法按 OID 找到 CLI 暂存当前编号'
capture_state "$cli_worktree" "$artifact_dir/cli-before"
printf 'branchdock stash apply --repo "%s" --ref "%s" --path "%s" --yes\n' \
  "$fixture_repo" "$cli_ref" "$cli_worktree" > "$artifact_dir/cli-command.txt"
if ! "$binary" stash apply --repo "$fixture_repo" --ref "$cli_ref" --path "$cli_worktree" --yes \
  > "$artifact_dir/cli-output.txt" 2>&1; then
  cat "$artifact_dir/cli-output.txt" >&2
  fail 'CLI 成功恢复场景失败'
fi
capture_state "$cli_worktree" "$artifact_dir/cli-after"
cmp "$temporary_dir/expected/cli-index" <(git -C "$cli_worktree" show ":$cli_file") || fail 'CLI 未恢复暂存区版本'
cmp "$temporary_dir/expected/cli-worktree" "$cli_worktree/$cli_file" || fail 'CLI 未恢复工作区版本'
assert_stash_present "$cli_stash_oid"

collision_ref="$(stash_ref_for_oid "$collision_stash_oid")"
[[ -n "$collision_ref" ]] || fail '无法按 OID 找到覆盖拒绝暂存当前编号'
cp "$collision_worktree/$collision_file" "$temporary_dir/collision-before.txt"
capture_state "$collision_worktree" "$artifact_dir/collision-before"
printf 'branchdock stash apply --repo "%s" --ref "%s" --path "%s" --yes\n' \
  "$fixture_repo" "$collision_ref" "$collision_worktree" > "$artifact_dir/collision-command.txt"
set +e
"$binary" stash apply --repo "$fixture_repo" --ref "$collision_ref" --path "$collision_worktree" --yes \
  > "$artifact_dir/collision-output.txt" 2>&1
collision_exit=$?
set -e
printf '%s\n' "$collision_exit" > "$artifact_dir/collision-exit-code.txt"
(( collision_exit != 0 )) || fail 'CLI 对同名未跟踪文件未拒绝覆盖'
capture_state "$collision_worktree" "$artifact_dir/collision-after"
cmp "$temporary_dir/collision-before.txt" "$collision_worktree/$collision_file" || fail '覆盖拒绝时修改了目标未跟踪文件'
cmp "$artifact_dir/collision-before/status" "$artifact_dir/collision-after/status" || fail '覆盖拒绝时改变了目标工作区状态'
assert_stash_present "$collision_stash_oid"

capture_state "$web_worktree" "$artifact_dir/web-before"
capture_state "$conflict_worktree" "$artifact_dir/conflict-before"
printf '启动真实网页管理台并用 Playwright 选择、预览、应用暂存……\n'
SMOKE_BINARY="$binary" \
SMOKE_REPOSITORY="$fixture_repo" \
SMOKE_WEB_WORKTREE="$web_worktree" \
SMOKE_WEB_STASH_OID="$web_stash_oid" \
SMOKE_WEB_STASH_REF="$(stash_ref_for_oid "$web_stash_oid")" \
SMOKE_CONFLICT_WORKTREE="$conflict_worktree" \
SMOKE_CONFLICT_FILE="$conflict_file" \
SMOKE_CONFLICT_STASH_OID="$conflict_stash_oid" \
SMOKE_CONFLICT_STASH_REF="$(stash_ref_for_oid "$conflict_stash_oid")" \
SMOKE_ARTIFACT_DIR="$artifact_dir" \
python3 - <<'PY'
import os
import socket
import subprocess
import time
import urllib.error
import urllib.request

from playwright.sync_api import expect, sync_playwright


def fail(message):
    raise SystemExit(f"网页暂存恢复冒烟测试失败：{message}")


artifact_dir = os.environ["SMOKE_ARTIFACT_DIR"]
with socket.socket() as listener:
    listener.bind(("127.0.0.1", 0))
    port = listener.getsockname()[1]
url = f"http://127.0.0.1:{port}"
server_log_path = os.path.join(artifact_dir, "web-server.log")
actions_path = os.path.join(artifact_dir, "web-actions.txt")
server_log = open(server_log_path, "w", encoding="utf-8")
server = subprocess.Popen(
    [os.environ["SMOKE_BINARY"], "serve", "--repo", os.environ["SMOKE_REPOSITORY"], "--addr", f"127.0.0.1:{port}"],
    stdout=server_log,
    stderr=subprocess.STDOUT,
)


def wait_for_server():
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        if server.poll() is not None:
            fail("网页服务器提前退出")
        try:
            with urllib.request.urlopen(url, timeout=1) as response:
                if response.status == 200:
                    return
        except (urllib.error.URLError, TimeoutError):
            time.sleep(0.2)
    fail("等待网页服务器超时")


def apply_from_page(page, target, oid, ref, screenshot_prefix, expected_preview):
    page.locator("#stash-worktree").select_option(value=target)
    preview = page.locator("#stash-preview")
    expect(preview).to_contain_text(expected_preview, timeout=15000)
    expect(preview).not_to_contain_text("正在读取改动预览", timeout=15000)
    card = page.locator("article.stash-card").filter(has_text=oid[:10])
    if card.count() != 1:
        card = page.locator("article.stash-card").filter(has_text=ref)
    expect(card).to_have_count(1, timeout=15000)
    card.locator('button[data-stash-action="apply"]').click()
    confirmation = page.locator("#stash-apply-confirmation")
    expect(confirmation).to_be_visible(timeout=15000)
    expect(confirmation).to_contain_text(oid[:10])
    expect(confirmation).to_contain_text(target)
    expect(confirmation).to_contain_text(expected_preview)
    page.screenshot(path=os.path.join(artifact_dir, f"{screenshot_prefix}-confirmation.png"), full_page=True)
    with open(actions_path, "a", encoding="utf-8") as evidence:
        evidence.write(f"{screenshot_prefix}: selected {ref} ({oid}), target {target}; preview contained {expected_preview!r}\n")
    confirmation.locator("[data-stash-apply-confirm]").click()
    return page.locator("#stash-message")


try:
    wait_for_server()
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch()
        page = browser.new_page(viewport={"width": 1440, "height": 1100})
        page.goto(url, wait_until="networkidle", timeout=30000)
        expect(page.locator("#stash-worktree")).to_be_visible()
        expect(page.locator("article.stash-card").first).to_be_visible(timeout=15000)

        stash_card = page.locator("article.stash-card").filter(has_text=os.environ["SMOKE_WEB_STASH_REF"])
        expect(stash_card).to_have_count(1, timeout=15000)
        stash_card.locator("details.stash-files > summary").click()
        expect(stash_card.locator("details.stash-files pre")).to_contain_text("Browser worktree version")
        page.screenshot(path=os.path.join(artifact_dir, "web-stash-diff.png"), full_page=True)
        with open(actions_path, "a", encoding="utf-8") as evidence:
            evidence.write(f"web stash diff: expanded {os.environ['SMOKE_WEB_STASH_REF']}; preview contained 'Browser worktree version'\n")

        message = apply_from_page(
            page,
            os.environ["SMOKE_WEB_WORKTREE"],
            os.environ["SMOKE_WEB_STASH_OID"],
            os.environ["SMOKE_WEB_STASH_REF"],
            "web-success",
            "Local unstaged preview version",
        )
        expect(message).to_contain_text("原暂存仍保留", timeout=20000)
        page.screenshot(path=os.path.join(artifact_dir, "web-success-result.png"), full_page=True)
        with open(actions_path, "a", encoding="utf-8") as evidence:
            evidence.write(f"web-success result: {message.inner_text()}\n")

        message = apply_from_page(
            page,
            os.environ["SMOKE_CONFLICT_WORKTREE"],
            os.environ["SMOKE_CONFLICT_STASH_OID"],
            os.environ["SMOKE_CONFLICT_STASH_REF"],
            "web-conflict",
            "没有未提交改动",
        )
        expect(message).to_contain_text("应用时发生冲突", timeout=20000)
        expect(message).to_contain_text(os.environ["SMOKE_CONFLICT_FILE"], timeout=20000)
        page.screenshot(path=os.path.join(artifact_dir, "web-conflict-result.png"), full_page=True)
        with open(actions_path, "a", encoding="utf-8") as evidence:
            evidence.write(f"web-conflict result: {message.inner_text()}\n")
        browser.close()
finally:
    server.terminate()
    try:
        server.wait(timeout=10)
    except subprocess.TimeoutExpired:
        server.kill()
        server.wait(timeout=10)
    server_log.close()
PY

capture_state "$web_worktree" "$artifact_dir/web-after"
cmp "$temporary_dir/expected/web-index" <(git -C "$web_worktree" show ":$web_file") || fail '网页未恢复暂存区版本'
cmp "$temporary_dir/expected/web-worktree" "$web_worktree/$web_file" || fail '网页未恢复工作区版本'
cmp <(printf 'Local unstaged preview version\n') "$web_worktree/$local_file" || fail '网页应用改动时破坏了目标工作区原有文件'
assert_stash_present "$web_stash_oid"

capture_state "$conflict_worktree" "$artifact_dir/conflict-after"
[[ -s "$artifact_dir/conflict-after/unmerged-index" ]] || fail '网页冲突场景没有留下 Git 未合并索引项'
awk -F '\t' -v expected="$conflict_file" '$2 == expected { found = 1 } END { exit !found }' \
  "$artifact_dir/conflict-after/unmerged-index" || fail "网页冲突场景的 Git 未合并索引未包含预期路径：$conflict_file"
assert_stash_present "$conflict_stash_oid"

printf '\n✓ CLI 按 OID 应用了多条暂存中的指定条目，并恢复暂存区/工作区版本；原暂存保留。\n'
printf '✓ 同名未跟踪文件导致 CLI 拒绝覆盖；原文件与目标状态未变，暂存保留。\n'
printf '✓ 网页完成目标工作区选择、当前改动预览、确认和成功应用；已有本地改动保留。\n'
printf '✓ 网页展示合并冲突；Git 未合并索引项与原暂存均保留。\n'
printf '产物目录：%s\n' "$artifact_dir"
