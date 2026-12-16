#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-merged-branch-cleanup.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
binary="$temporary_dir/branchdock"

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

export GIT_AUTHOR_NAME="Branchdock 冒烟测试"
export GIT_AUTHOR_EMAIL="branchdock-smoke@example.invalid"
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export LC_ALL=C

fail() {
  printf '冒烟测试失败：%s\n' "$*" >&2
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

snapshot_repository() {
  local snapshot_file="$1"
  {
    printf 'HEAD '
    git -C "$fixture_repo" rev-parse HEAD
    printf 'HEAD_REF '
    git -C "$fixture_repo" symbolic-ref -q HEAD || git -C "$fixture_repo" rev-parse HEAD
    printf 'INDEX '
    sha256sum "$fixture_repo/.git/index" | cut -d ' ' -f 1
    printf 'REFS\n'
    git -C "$fixture_repo" for-each-ref --sort=refname \
      --format='%(refname) %(objectname)' refs
    printf 'WORKTREE_STATUS\n'
    git -C "$fixture_repo" --no-optional-locks status --porcelain=v2 --untracked-files=all
  } > "$snapshot_file"
}

printf '构建 Branchdock CLI……\n'
(cd "$repo_root" && go build -o "$binary" .)

mkdir -p "$fixture_repo"
git init --quiet -b main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null

printf '基线内容\n' > "$fixture_repo/README.md"
git -C "$fixture_repo" add README.md
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立基线'
base_commit="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" switch --quiet --create feature/delete
printf '可删除分支内容\n' > "$fixture_repo/delete.txt"
git -C "$fixture_repo" add delete.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立可删除分支'

git -C "$fixture_repo" switch --quiet main
git -C "$fixture_repo" merge --quiet --no-ff feature/delete -m '冒烟演练：合并可删除分支'

git -C "$fixture_repo" switch --quiet --create feature/batch-delete
printf '批量删除分支内容\n' > "$fixture_repo/batch-delete.txt"
git -C "$fixture_repo" add batch-delete.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立批量可删除分支'

git -C "$fixture_repo" switch --quiet main
git -C "$fixture_repo" merge --quiet --no-ff feature/batch-delete -m '冒烟演练：合并批量可删除分支'

git -C "$fixture_repo" switch --quiet --create feature/batch-delete-two
printf '第二个批量删除分支内容\n' > "$fixture_repo/batch-delete-two.txt"
git -C "$fixture_repo" add batch-delete-two.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立第二个批量可删除分支'

git -C "$fixture_repo" switch --quiet --create feature/current "$base_commit"
printf '当前分支内容\n' > "$fixture_repo/current.txt"
git -C "$fixture_repo" add current.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立当前分支'

git -C "$fixture_repo" switch --quiet main
git -C "$fixture_repo" merge --quiet --no-ff feature/batch-delete-two -m '冒烟演练：合并第二个批量可删除分支'
git -C "$fixture_repo" merge --quiet --no-ff feature/current -m '冒烟演练：合并当前分支'

git -C "$fixture_repo" switch --quiet --create feature/open "$base_commit"
printf '未合并分支内容\n' > "$fixture_repo/open.txt"
git -C "$fixture_repo" add open.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立未合并分支'

git -C "$fixture_repo" branch develop
git -C "$fixture_repo" switch --quiet feature/current

before_state="$temporary_dir/before-state"
after_state="$temporary_dir/after-state"
snapshot_repository "$before_state"

list_output="$temporary_dir/preview.txt"
printf '运行真实 CLI 预览本地分支清理……\n'
if ! "$binary" branch-cleanup preview --repo "$fixture_repo" --target main --all > "$list_output" 2>&1; then
  cat "$list_output" >&2
  fail 'branch-cleanup preview 执行失败'
fi
assert_output_contains '目标分支：main' "$list_output"
assert_output_contains 'feature/delete' "$list_output"
assert_output_contains '可删除' "$list_output"
assert_output_contains 'feature/batch-delete' "$list_output"
assert_output_contains 'feature/batch-delete-two' "$list_output"
assert_output_contains 'feature/current' "$list_output"
assert_output_contains '跳过：当前分支已设置为跳过' "$list_output"
assert_output_contains 'feature/open' "$list_output"
assert_output_contains '跳过：分支有未合并到目标分支的提交，且未配置上游分支' "$list_output"
assert_output_contains 'develop' "$list_output"
assert_output_contains '跳过：受保护分支已设置为跳过' "$list_output"
assert_output_contains 'main' "$list_output"
assert_output_contains '跳过：不能删除所选目标分支' "$list_output"
snapshot_repository "$after_state"
if ! diff -u "$before_state" "$after_state"; then
  fail '预览改变了 HEAD、引用、索引或工作区状态'
fi
printf '实际 CLI 输出：\n'
cat "$list_output"

delete_output="$temporary_dir/delete.txt"
printf '\n选择并删除已合并分支 feature/delete……\n'
if ! "$binary" branch-cleanup delete --repo "$fixture_repo" --target main \
  --branch feature/delete --yes > "$delete_output" 2>&1; then
  cat "$delete_output" >&2
  fail 'branch-cleanup delete（选择分支）执行失败'
fi
assert_output_contains '已删除：feature/delete' "$delete_output"
if branch_exists feature/delete; then
  fail '已选择删除的分支仍然存在'
fi
printf '实际 CLI 输出：\n'
cat "$delete_output"

retain_output="$temporary_dir/retain.txt"
printf '\n选择当前分支、未合并分支、默认受保护分支和目标分支，核对安全跳过……\n'
if ! "$binary" branch-cleanup delete --repo "$fixture_repo" --target main \
  --branch feature/current --branch feature/open --branch develop --branch main \
  --yes > "$retain_output" 2>&1; then
  cat "$retain_output" >&2
  fail 'branch-cleanup delete（安全跳过）执行失败'
fi
assert_output_contains '没有删除分支。' "$retain_output"
assert_output_contains '跳过：feature/current（当前分支已设置为跳过）' "$retain_output"
assert_output_contains '跳过：feature/open（分支有未合并到目标分支的提交，且未配置上游分支）' "$retain_output"
assert_output_contains '跳过：develop（受保护分支已设置为跳过）' "$retain_output"
assert_output_contains '跳过：main（不能删除所选目标分支）' "$retain_output"
for branch in feature/current feature/open develop main; do
  branch_exists "$branch" || fail "安全跳过的分支不存在：$branch"
done
assert_output_lacks '已删除：' "$retain_output"
printf '实际 CLI 输出：\n'
cat "$retain_output"

batch_delete_output="$temporary_dir/batch-delete.txt"
printf '\n批量删除所有安全候选，保留当前及未合并分支……\n'
if ! "$binary" branch-cleanup delete --repo "$fixture_repo" --target main \
  --all --yes > "$batch_delete_output" 2>&1; then
  cat "$batch_delete_output" >&2
  fail 'branch-cleanup delete --all 执行失败'
fi
assert_output_contains '已删除：feature/batch-delete, feature/batch-delete-two' "$batch_delete_output"
assert_output_contains '跳过：feature/current（当前分支已设置为跳过）' "$batch_delete_output"
assert_output_contains '跳过：feature/open（分支有未合并到目标分支的提交，且未配置上游分支）' "$batch_delete_output"
assert_output_contains '跳过：develop（受保护分支已设置为跳过）' "$batch_delete_output"
assert_output_contains '跳过：main（不能删除所选目标分支）' "$batch_delete_output"
for branch in feature/batch-delete feature/batch-delete-two; do
  if branch_exists "$branch"; then
    fail "批量删除后分支仍然存在：$branch"
  fi
done
for branch in feature/current feature/open develop main; do
  branch_exists "$branch" || fail "安全跳过的分支不存在：$branch"
  assert_output_lacks "已删除：$branch" "$batch_delete_output"
done
printf '实际 CLI 输出：\n'
cat "$batch_delete_output"

printf '\n✓ 合并分支清理冒烟测试通过：预览无副作用、单项删除生效、安全跳过分支保留，批量删除所有安全候选。\n'
