#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-commit-range.XXXXXX")"
fixture_repo="$temporary_dir/repository"
binary="$temporary_dir/branchdock"

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

fail() {
  printf '提交范围冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export GIT_OPTIONAL_LOCKS=0
export GIT_AUTHOR_NAME='Branchdock 冒烟测试'
export GIT_AUTHOR_EMAIL='branchdock-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export LC_ALL=C

printf '构建已安装入口 CLI：go build -o <临时目录>/branchdock .\n'
if ! (cd "$repo_root" && go build -o "$binary" .); then
  fail '构建根 CLI 失败'
fi

mkdir -p "$fixture_repo"
git -C "$fixture_repo" init --quiet --initial-branch=main
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null

printf '共同基线\n' > "$fixture_repo/shared.txt"
git -C "$fixture_repo" add shared.txt
git -C "$fixture_repo" commit --quiet -m '基线：建立共同起点'

git -C "$fixture_repo" switch --quiet --create feature
printf '仅 feature 存在\n' > "$fixture_repo/feature-only.txt"
git -C "$fixture_repo" add feature-only.txt
git -C "$fixture_repo" commit --quiet -m '功能：增加 feature 独有内容'
feature_hash="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" switch --quiet main
printf '仅 main 存在\n' > "$fixture_repo/main-only.txt"
git -C "$fixture_repo" add main-only.txt
git -C "$fixture_repo" commit --quiet -m '主线：增加 main 独有内容'
main_only_hash="$(git -C "$fixture_repo" rev-parse HEAD)"

snapshot_repository() {
  local destination="$1"
  mkdir -p "$destination"
  git -C "$fixture_repo" symbolic-ref --quiet HEAD > "$destination/branch"
  git -C "$fixture_repo" rev-parse HEAD > "$destination/head"
  git -C "$fixture_repo" status --porcelain=v2 --untracked-files=all > "$destination/status"
  git -C "$fixture_repo" for-each-ref --sort=refname \
    --format='%(refname) %(objectname) %(symref)' refs > "$destination/refs"
}

before="$temporary_dir/state-before"
after="$temporary_dir/state-after"
snapshot_repository "$before"

plain_output="$temporary_dir/plain-output.txt"
plain_error="$temporary_dir/plain-error.txt"
printf '运行根 CLI：branchdock branch-commit-range --repo <临时仓库> --base main --target feature\n'
if ! "$binary" branch-commit-range \
  --repo "$fixture_repo" --base main --target feature > "$plain_output" 2> "$plain_error"; then
  cat "$plain_output" "$plain_error" >&2
  fail '普通格式 CLI 调用失败'
fi
cat "$plain_output"

assert_text_contains() {
  local expected="$1"
  if ! grep -Fq -- "$expected" "$plain_output"; then
    printf '普通输出缺少预期内容：%s\n' "$expected" >&2
    cat "$plain_output" >&2
    exit 1
  fi
}

assert_text_contains '比较分支：main...feature'
assert_text_contains '目标分支领先基准分支：1 个提交'
assert_text_contains '目标分支落后基准分支：1 个提交'
assert_text_contains '领先提交清单（目标分支独有）：'
assert_text_contains '落后提交清单（基准分支独有）：'
assert_text_contains "$feature_hash  功能：增加 feature 独有内容"
assert_text_contains "$main_only_hash  主线：增加 main 独有内容"
assert_text_contains '只读查询：不执行合并、切换分支或改写提交。'
snapshot_repository "$after"
if ! diff -ru "$before" "$after"; then
  fail '普通格式 CLI 改变了当前分支、HEAD、工作树状态或引用'
fi
printf '✓ 普通输出报告领先 1、落后 1，并核对两边摘要与 hash。\n'

json_output="$temporary_dir/json-output.txt"
json_error="$temporary_dir/json-error.txt"
snapshot_repository "$before"
if ! "$binary" branch-commit-range \
  --repo "$fixture_repo" --base main --target feature --json > "$json_output" 2> "$json_error"; then
  cat "$json_output" "$json_error" >&2
  fail 'JSON 格式 CLI 调用失败'
fi
printf 'JSON 输出：\n'
cat "$json_output"

python3 - "$json_output" "$feature_hash" "$main_only_hash" <<'PY'
import json
import sys

path, feature_hash, main_hash = sys.argv[1:]
with open(path, encoding="utf-8") as source:
    result = json.load(source)

if not isinstance(result, dict):
    raise SystemExit("JSON 顶层必须是对象")
if result.get("base") != "main" or result.get("target") != "feature":
    raise SystemExit(f"JSON 分支名称错误：base={result.get('base')!r}, target={result.get('target')!r}")
for key, expected in (("ahead", 1), ("behind", 1)):
    value = result.get(key)
    if not isinstance(value, int) or isinstance(value, bool) or value != expected:
        raise SystemExit(f"JSON {key} = {value!r}，期望 {expected}")

def require_commit_list(key, expected_hash, expected_subject):
    commits = result.get(key)
    if not isinstance(commits, list) or len(commits) != 1:
        raise SystemExit(f"JSON {key} 应恰有一个提交：{commits!r}")
    commit = commits[0]
    if not isinstance(commit, dict):
        raise SystemExit(f"JSON {key} 项必须是对象：{commit!r}")
    if commit.get("hash") != expected_hash:
        raise SystemExit(f"JSON {key} hash 错误：{commit.get('hash')!r}，期望 {expected_hash}")
    if commit.get("subject") != expected_subject:
        raise SystemExit(f"JSON {key} subject 错误：{commit.get('subject')!r}，期望 {expected_subject!r}")

require_commit_list("ahead_commits", feature_hash, "功能：增加 feature 独有内容")
require_commit_list("behind_commits", main_hash, "主线：增加 main 独有内容")
print("✓ JSON 报告领先 1、落后 1，并核对两边提交摘要与 hash。")
PY

snapshot_repository "$after"
if ! diff -ru "$before" "$after"; then
  fail 'JSON CLI 改变了当前分支、HEAD、工作树状态或引用'
fi
if [[ -s "$after/status" ]]; then
  cat "$after/status" >&2
  fail '测试 fixture 在运行查询前并非干净状态'
fi
printf '✓ 查询前后当前分支、HEAD、工作树 status 与全部 refs 均未变化。\n'
printf '提交范围冒烟测试通过。\n'
