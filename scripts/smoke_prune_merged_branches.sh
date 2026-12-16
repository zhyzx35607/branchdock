#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-prune-merged-branches.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
binary="$temporary_dir/branchdock"

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

export GIT_AUTHOR_NAME='Branchdock Smoke Test'
export GIT_AUTHOR_EMAIL='branchdock-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export LC_ALL=C

fail() {
  printf '合并分支清理冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

assert_output_contains() {
  local expected="$1"
  local output_file="$2"
  if ! grep -Fq -- "$expected" "$output_file"; then
    printf '缺少预期输出：%s\n' "$expected" >&2
    cat "$output_file" >&2
    exit 1
  fi
}

assert_output_lacks() {
  local unexpected="$1"
  local output_file="$2"
  if grep -Fq -- "$unexpected" "$output_file"; then
    printf '出现了非预期输出：%s\n' "$unexpected" >&2
    cat "$output_file" >&2
    exit 1
  fi
}

branch_exists() {
  git -C "$fixture_repo" show-ref --verify --quiet "refs/heads/$1"
}

for command_name in go git script grep diff; do
  command -v "$command_name" >/dev/null 2>&1 || fail "缺少必需命令：$command_name"
done

printf '构建 Branchdock CLI……\n'
(cd "$repo_root" && go build -o "$binary" .)

mkdir -p "$fixture_repo"
git init --quiet --initial-branch=main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null

printf '基线内容\n' > "$fixture_repo/README.md"
git -C "$fixture_repo" add README.md
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立基线'
base_commit="$(git -C "$fixture_repo" rev-parse HEAD)"

# A branch merged into main is a cleanup candidate.
git -C "$fixture_repo" switch --quiet --create feature/merged
printf '可清理分支内容\n' > "$fixture_repo/merged.txt"
git -C "$fixture_repo" add merged.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立可清理分支'
git -C "$fixture_repo" switch --quiet main
git -C "$fixture_repo" merge --quiet --no-ff feature/merged -m '冒烟演练：合并可清理分支'

# Keep a second merged branch for the interactive cancellation path.
git -C "$fixture_repo" switch --quiet --create feature/cancel
printf '取消路径分支内容\n' > "$fixture_repo/cancel.txt"
git -C "$fixture_repo" add cancel.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立取消路径分支'
git -C "$fixture_repo" switch --quiet main
git -C "$fixture_repo" merge --quiet --no-ff feature/cancel -m '冒烟演练：合并取消路径分支'

# This merged branch is checked out when cleanup runs and must be retained.
git -C "$fixture_repo" switch --quiet --create feature/current "$base_commit"
printf '当前分支内容\n' > "$fixture_repo/current.txt"
git -C "$fixture_repo" add current.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立当前分支'
git -C "$fixture_repo" switch --quiet main
git -C "$fixture_repo" merge --quiet --no-ff feature/current -m '冒烟演练：合并当前分支'

# This branch has an unmerged commit and must be retained.
git -C "$fixture_repo" switch --quiet --create feature/open "$base_commit"
printf '未合并分支内容\n' > "$fixture_repo/open.txt"
git -C "$fixture_repo" add open.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立未合并分支'

# The default protected branch and the selected target are safety skips too.
git -C "$fixture_repo" branch develop main
git -C "$fixture_repo" switch --quiet feature/current

before_refs="$temporary_dir/before-refs"
after_refs="$temporary_dir/after-refs"
git -C "$fixture_repo" for-each-ref --sort=refname \
  --format='%(refname) %(objectname)' refs/heads > "$before_refs"

list_output="$temporary_dir/list.txt"
printf '运行真实 CLI 预览本地分支清理……\n'
if ! "$binary" branch-cleanup list --repo "$fixture_repo" --target main > "$list_output" 2>&1; then
  cat "$list_output" >&2
  fail 'branch-cleanup list 执行失败'
fi
assert_output_contains '目标分支：main' "$list_output"
assert_output_contains 'feature/merged' "$list_output"
assert_output_contains '可删除' "$list_output"
assert_output_contains 'feature/cancel' "$list_output"
assert_output_contains 'feature/current' "$list_output"
assert_output_contains '跳过：当前分支已设置为跳过' "$list_output"
assert_output_contains 'feature/open' "$list_output"
assert_output_contains '跳过：分支有未合并到目标分支的提交，且未配置上游分支' "$list_output"
assert_output_contains 'develop' "$list_output"
assert_output_contains '跳过：受保护分支已设置为跳过' "$list_output"
assert_output_contains 'main' "$list_output"
assert_output_contains '跳过：不能删除所选目标分支' "$list_output"
git -C "$fixture_repo" for-each-ref --sort=refname \
  --format='%(refname) %(objectname)' refs/heads > "$after_refs"
if ! diff -u "$before_refs" "$after_refs"; then
  fail '预览改变了本地分支引用'
fi
printf '实际 CLI 输出：\n'
cat "$list_output"

cancel_output="$temporary_dir/cancel.txt"
printf '\n输入取消，确认可删除分支保持不变……\n'
# branch-cleanup requires a terminal for confirmation. GNU script supplies a
# pseudo-terminal while forwarding the explicit "n" answer to the command.
if ! printf 'n\n' | script -qefc \
  "$(printf '%q' "$binary") branch-cleanup delete --repo $(printf '%q' "$fixture_repo") --target main --branch feature/cancel" \
  /dev/null > "$cancel_output" 2>&1; then
  cat "$cancel_output" >&2
  fail 'branch-cleanup delete（取消确认）执行失败'
fi
assert_output_contains '确认删除分支 "feature/cancel"？输入 y 继续，其他输入跳过：' "$cancel_output"
assert_output_contains '已跳过：feature/cancel（未确认删除）' "$cancel_output"
assert_output_contains '没有删除分支。' "$cancel_output"
branch_exists feature/cancel || fail '取消删除后 feature/cancel 不应被删除'
printf '实际 CLI 输出：\n'
cat "$cancel_output"

delete_output="$temporary_dir/delete.txt"
printf '\n使用 --yes 删除已合并分支 feature/merged……\n'
if ! "$binary" branch-cleanup delete --repo "$fixture_repo" --target main \
  --branch feature/merged --yes > "$delete_output" 2>&1; then
  cat "$delete_output" >&2
  fail 'branch-cleanup delete（选择分支）执行失败'
fi
assert_output_contains '已删除：feature/merged' "$delete_output"
if branch_exists feature/merged; then
  fail '已选择删除的分支仍然存在'
fi
printf '实际 CLI 输出：\n'
cat "$delete_output"

retain_output="$temporary_dir/retain.txt"
printf '\n清理所有安全候选，核对当前、未合并、受保护和目标分支保留……\n'
if ! "$binary" branch-cleanup delete --repo "$fixture_repo" --target main \
  --all --yes > "$retain_output" 2>&1; then
  cat "$retain_output" >&2
  fail 'branch-cleanup delete --all 执行失败'
fi
assert_output_contains '已删除：feature/cancel' "$retain_output"
assert_output_contains '跳过：feature/current（当前分支已设置为跳过）' "$retain_output"
assert_output_contains '跳过：feature/open（分支有未合并到目标分支的提交，且未配置上游分支）' "$retain_output"
assert_output_contains '跳过：develop（受保护分支已设置为跳过）' "$retain_output"
assert_output_contains '跳过：main（不能删除所选目标分支）' "$retain_output"
for branch in feature/current feature/open develop main; do
  branch_exists "$branch" || fail "安全跳过的分支不存在：$branch"
done
assert_output_lacks '已删除：feature/current' "$retain_output"
assert_output_lacks '已删除：feature/open' "$retain_output"
printf '实际 CLI 输出：\n'
cat "$retain_output"

printf '\n✓ 合并分支清理冒烟测试通过：预览无副作用，取消路径生效，清理删除已合并候选，当前和未合并分支均保留。\n'
