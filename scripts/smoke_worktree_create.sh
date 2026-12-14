#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-worktree-create.XXXXXX")"
fixture_repo="$temporary_dir/repo"
target_worktree="$temporary_dir/new worktree"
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

fail() {
  printf '冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

printf '构建 Branchdock CLI……\n'
(cd "$repo_root" && go build -o "$binary" .)

git init --quiet -b main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null
printf '基线\n' > "$fixture_repo/base.txt"
git -C "$fixture_repo" add base.txt
git -C "$fixture_repo" commit --quiet -m '冒烟测试：建立主分支基线'
git -C "$fixture_repo" switch --quiet -c feature/source
printf '指定基准分支\n' >> "$fixture_repo/base.txt"
git -C "$fixture_repo" commit --quiet -am '冒烟测试：更新指定基准'
base_head="$(git -C "$fixture_repo" rev-parse HEAD)"
git -C "$fixture_repo" switch --quiet main

printf '已暂存改动\n' > "$fixture_repo/staged.txt"
git -C "$fixture_repo" add staged.txt
printf '未暂存改动\n' >> "$fixture_repo/base.txt"
printf '未跟踪改动\n' > "$fixture_repo/untracked.txt"
original_branch="$(git -C "$fixture_repo" branch --show-current)"
original_head="$(git -C "$fixture_repo" rev-parse HEAD)"
original_status="$(git -C "$fixture_repo" status --porcelain=v1 --untracked-files=all)"
original_staged_diff="$(git -C "$fixture_repo" diff --cached --binary)"
original_worktree_diff="$(git -C "$fixture_repo" diff --binary)"

printf '实际 CLI 调用：branchdock create --repo %s --branch feature/worktree --base feature/source --path %s\n' "$fixture_repo" "$target_worktree"
output="$temporary_dir/create-output.txt"
"$binary" create --repo "$fixture_repo" --branch feature/worktree --base feature/source --path "$target_worktree" > "$output"
cat "$output"
grep -Fq -- "$target_worktree" "$output" || fail 'CLI 未显示创建路径'
grep -Fq -- '关联分支：feature/worktree' "$output" || fail 'CLI 未显示关联分支'
grep -Fq -- '切换目录：cd ' "$output" || fail 'CLI 未显示进入工作区的命令'

[[ -d "$target_worktree" ]] || fail '新工作区目录不存在'
[[ "$(git -C "$target_worktree" branch --show-current)" == feature/worktree ]] || fail '新工作区未关联目标分支'
[[ "$(git -C "$target_worktree" rev-parse HEAD)" == "$base_head" ]] || fail '新分支未从指定基准分支创建'
[[ "$(cat "$target_worktree/base.txt")" == $'基线\n指定基准分支' ]] || fail '新工作区内容与指定基准不符'

[[ "$(git -C "$fixture_repo" branch --show-current)" == "$original_branch" ]] || fail '原工作区分支发生变化'
[[ "$(git -C "$fixture_repo" rev-parse HEAD)" == "$original_head" ]] || fail '原工作区 HEAD 发生变化'
[[ "$(git -C "$fixture_repo" status --porcelain=v1 --untracked-files=all)" == "$original_status" ]] || fail '原工作区文件状态发生变化'
[[ "$(git -C "$fixture_repo" diff --cached --binary)" == "$original_staged_diff" ]] || fail '原工作区暂存内容发生变化'
[[ "$(git -C "$fixture_repo" diff --binary)" == "$original_worktree_diff" ]] || fail '原工作区未暂存内容发生变化'
[[ "$(cat "$fixture_repo/untracked.txt")" == '未跟踪改动' ]] || fail '原工作区未跟踪文件发生变化'

worktree_list="$(git -C "$fixture_repo" worktree list --porcelain)"
grep -Fqx -- "worktree $target_worktree" <<< "$worktree_list" || fail 'Git 未登记新工作区路径'
grep -Fqx -- 'branch refs/heads/feature/worktree' <<< "$worktree_list" || fail 'Git 未登记新工作区分支'

printf '通过：路径、分支关联及指定基准均正确；原工作区分支、HEAD 和暂存/未暂存/未跟踪改动保持不变。\n'
