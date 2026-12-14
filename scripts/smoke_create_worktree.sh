#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-create-worktree.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
target_worktree="$temporary_dir/feature worktree with spaces"
occupied_path="$temporary_dir/already occupied directory"
binary="$temporary_dir/branchdock"

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

export GIT_AUTHOR_NAME="Branchdock Smoke Test"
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

assert_output_contains_any() {
  local output_file="$1"
  shift
  local expected
  for expected in "$@"; do
    if grep -Fq -- "$expected" "$output_file"; then
      return 0
    fi
  done
  printf '输出未包含任何预期内容：%s\n' "$*" >&2
  cat "$output_file" >&2
  exit 1
}

assert_equals() {
  local expected="$1"
  local actual="$2"
  local description="$3"
  if [[ "$actual" != "$expected" ]]; then
    printf '断言失败（%s）：预期 %q，实际 %q\n' "$description" "$expected" "$actual" >&2
    exit 1
  fi
}

capture_repository_state() {
  local destination="$1"
  mkdir -p "$destination"
  git -C "$fixture_repo" symbolic-ref --quiet --short HEAD > "$destination/branch"
  git -C "$fixture_repo" rev-parse HEAD > "$destination/head"
  git -C "$fixture_repo" status --porcelain=v2 --untracked-files=all > "$destination/status"
  git -C "$fixture_repo" for-each-ref --sort=refname \
    --format='%(refname) %(objectname)' refs/heads > "$destination/refs"
  git -C "$fixture_repo" worktree list --porcelain > "$destination/worktrees"
}

capture_worktree_state() {
  local worktree_path="$1"
  local destination="$2"
  mkdir -p "$destination"
  git -C "$worktree_path" symbolic-ref --quiet --short HEAD > "$destination/branch"
  git -C "$worktree_path" rev-parse HEAD > "$destination/head"
  git -C "$worktree_path" status --porcelain=v2 --untracked-files=all > "$destination/status"
}

print_command() {
  printf '实际 CLI 调用：'
  printf ' %q' "$@"
  printf '\n'
}

if ! command -v go >/dev/null 2>&1; then
  fail '未找到 go 命令'
fi
if ! command -v git >/dev/null 2>&1; then
  fail '未找到 git 命令'
fi

printf '构建 Branchdock CLI……\n'
printf 'Git 环境：'
git --version
printf 'Go 环境：'
go version
if ! (cd "$repo_root" && go build -o "$binary" .); then
  fail '构建 Branchdock CLI 失败'
fi

mkdir -p "$fixture_repo"
git init --quiet -b main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null

printf '冒烟测试基线\n' > "$fixture_repo/base.txt"
git -C "$fixture_repo" add base.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立工作区基线'

initial_branch="$(git -C "$fixture_repo" symbolic-ref --quiet --short HEAD)"
initial_head="$(git -C "$fixture_repo" rev-parse HEAD)"
initial_status="$(git -C "$fixture_repo" status --porcelain=v2 --untracked-files=all)"
assert_equals main "$initial_branch" '初始分支'
if [[ -n "$initial_status" ]]; then
  fail "初始工作区不是干净状态：$initial_status"
fi

create_output="$temporary_dir/create-output.txt"
printf '\n创建包含空格路径的新工作区……\n'
create_args=(
  "$binary" create
  --repo "$fixture_repo" \
  --branch feature/smoke \
  --base main \
  --path "$target_worktree"
)
printf '目标路径：%s\n' "$target_worktree"
print_command "${create_args[@]}"
if ! "${create_args[@]}" > "$create_output" 2>&1; then
  printf 'CLI 创建工作区失败：\n' >&2
  cat "$create_output" >&2
  exit 1
fi
printf 'CLI 成功输出：\n'
cat "$create_output"
assert_output_contains "$target_worktree" "$create_output"
assert_output_contains '切换目录：cd ' "$create_output"

if [[ ! -d "$target_worktree" ]]; then
  fail "目标工作区目录未创建：$target_worktree"
fi
created_branch="$(git -C "$target_worktree" symbolic-ref --quiet --short HEAD)"
created_head="$(git -C "$target_worktree" rev-parse HEAD)"
assert_equals feature/smoke "$created_branch" '目标工作区分支'
assert_equals "$initial_head" "$created_head" '目标工作区基线提交'
if ! cmp -s "$fixture_repo/base.txt" "$target_worktree/base.txt"; then
  fail '目标工作区未检出基线文件'
fi

current_branch="$(git -C "$fixture_repo" symbolic-ref --quiet --short HEAD)"
current_head="$(git -C "$fixture_repo" rev-parse HEAD)"
current_status="$(git -C "$fixture_repo" status --porcelain=v2 --untracked-files=all)"
assert_equals "$initial_branch" "$current_branch" '原工作区分支保持不变'
assert_equals "$initial_head" "$current_head" '原工作区 HEAD 保持不变'
assert_equals "$initial_status" "$current_status" '原工作区状态保持不变'

worktree_list="$temporary_dir/worktrees-after-create.txt"
git -C "$fixture_repo" worktree list --porcelain > "$worktree_list"
assert_output_contains "worktree $fixture_repo" "$worktree_list"
assert_output_contains "worktree $target_worktree" "$worktree_list"
assert_output_contains 'branch refs/heads/feature/smoke' "$worktree_list"
printf '检出分支：%s\n' "$created_branch"
printf '原工作区：分支 %s，HEAD %s，状态 %s（与创建前一致）\n' \
  "$current_branch" "$current_head" "${current_status:-干净}"
printf '  ✓ 新目录、检出分支、基线文件和原工作区状态均正确\n'

mkdir -p "$occupied_path"
printf '请勿覆盖的已有内容\n' > "$occupied_path/keep.txt"
cp "$occupied_path/keep.txt" "$temporary_dir/occupied-content-before.txt"
capture_repository_state "$temporary_dir/repository-before-failure"
capture_worktree_state "$target_worktree" "$temporary_dir/worktree-before-failure"

failure_output="$temporary_dir/existing-path-output.txt"
printf '\n验证目标路径已存在时失败且不产生副作用……\n'
occupied_args=(
  "$binary" create
  --repo "$fixture_repo" \
  --branch feature/occupied-path \
  --base main \
  --path "$occupied_path"
)
printf '已存在的目标路径：%s\n' "$occupied_path"
print_command "${occupied_args[@]}"
if "${occupied_args[@]}" > "$failure_output" 2>&1; then
  printf 'CLI 在已有目录上意外创建了工作区：\n' >&2
  cat "$failure_output" >&2
  exit 1
else
  failure_status=$?
fi
printf 'CLI 失败输出（退出码 %s）：\n' "$failure_status"
cat "$failure_output"
assert_output_contains_any "$failure_output" "$occupied_path" 'already exists'

capture_repository_state "$temporary_dir/repository-after-failure"
capture_worktree_state "$target_worktree" "$temporary_dir/worktree-after-failure"
if ! diff -ru "$temporary_dir/repository-before-failure" "$temporary_dir/repository-after-failure"; then
  fail '已有目录失败场景改变了原工作区、引用或工作区登记'
fi
if ! diff -ru "$temporary_dir/worktree-before-failure" "$temporary_dir/worktree-after-failure"; then
  fail '已有目录失败场景改变了已创建工作区'
fi
if [[ ! -d "$occupied_path" ]] || ! cmp -s \
  "$temporary_dir/occupied-content-before.txt" "$occupied_path/keep.txt"; then
  fail '已有目录内容被改变'
fi
if git -C "$fixture_repo" show-ref --verify --quiet refs/heads/feature/occupied-path; then
  fail '已有目录失败场景错误创建了 feature/occupied-path 分支'
fi
printf '  ✓ 已有路径失败保护通过：目录内容、工作区、分支引用及 Git 工作区登记均未改变\n'

printf '\n创建工作区冒烟测试通过。\n'
