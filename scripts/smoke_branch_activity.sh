#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-branch-activity.XXXXXX")"
fixture_repo="$temporary_dir/repo"
binary="$temporary_dir/branchdock"
output="$temporary_dir/branch-activity.txt"
trap 'rm -rf "$temporary_dir"' EXIT

export GIT_AUTHOR_NAME='Branchdock 冒烟演练'
export GIT_AUTHOR_EMAIL='branch-activity-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_OPTIONAL_LOCKS=0
export GIT_TERMINAL_PROMPT=0
export LC_ALL=C
export TZ=UTC

fail() {
  printf '冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

assert_output_contains() {
  local expected="$1"
  if ! grep -Fq -- "$expected" "$output"; then
    printf '输出缺少预期内容：%s\n' "$expected" >&2
    cat "$output" >&2
    exit 1
  fi
}

if ! command -v go >/dev/null 2>&1 || ! command -v git >/dev/null 2>&1; then
  fail '需要安装 Go 和 Git'
fi

printf '构建 Branchdock CLI……\n'
(cd "$repo_root" && go build -o "$binary" ./cmd/branchdock) || fail '构建 Branchdock CLI 失败'

git init --quiet --initial-branch=feature/stale "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null
printf '较老分支内容\n' > "$fixture_repo/readme.txt"
git -C "$fixture_repo" add readme.txt
GIT_AUTHOR_DATE='2001-01-02T03:04:05+00:00' \
GIT_COMMITTER_DATE='2001-01-02T03:04:05+00:00' \
  git -C "$fixture_repo" commit --quiet -m '冒烟演练：较老分支提交摘要'
stale_date="$(git -C "$fixture_repo" log -1 --format=%cs)"

git -C "$fixture_repo" switch --quiet --create feature/recent
printf '近期分支内容\n' >> "$fixture_repo/readme.txt"
git -C "$fixture_repo" commit --quiet -am '冒烟演练：近期分支提交摘要'
recent_date="$(git -C "$fixture_repo" log -1 --format=%cs)"

original_branch="$(git -C "$fixture_repo" symbolic-ref --quiet --short HEAD)"
original_head="$(git -C "$fixture_repo" rev-parse HEAD)"
original_refs="$(git -C "$fixture_repo" for-each-ref --sort=refname --format='%(refname) %(objectname)' | LC_ALL=C sort)"
original_status="$(git -C "$fixture_repo" status --porcelain=v1 --untracked-files=all)"

printf '实际 CLI 调用：branchdock branch-activity --repo %s --stale-after 30d\n' "$fixture_repo"
"$binary" branch-activity --repo "$fixture_repo" --stale-after 30d > "$output" 2>&1 || {
  cat "$output" >&2
  fail 'branch-activity 命令执行失败'
}
cat "$output"

assert_output_contains '近期'
assert_output_contains '可能停滞'
assert_output_contains 'feature/recent'
assert_output_contains 'feature/stale'
assert_output_contains '冒烟演练：近期分支提交摘要'
assert_output_contains '冒烟演练：较老分支提交摘要'
assert_output_contains "$recent_date"
assert_output_contains "$stale_date"

[[ "$(git -C "$fixture_repo" symbolic-ref --quiet --short HEAD)" == "$original_branch" ]] || fail '当前分支发生变化'
[[ "$(git -C "$fixture_repo" rev-parse HEAD)" == "$original_head" ]] || fail 'HEAD 发生变化'
[[ "$(git -C "$fixture_repo" for-each-ref --sort=refname --format='%(refname) %(objectname)' | LC_ALL=C sort)" == "$original_refs" ]] || fail 'Git refs 发生变化'
[[ "$(git -C "$fixture_repo" status --porcelain=v1 --untracked-files=all)" == "$original_status" ]] || fail '工作区状态发生变化'

printf '通过：近期与可能停滞分支均显示提交摘要和时间；查询前后分支、HEAD、refs 与工作区状态不变。\n'
