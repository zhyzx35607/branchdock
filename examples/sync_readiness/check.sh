#!/usr/bin/env bash

set -euo pipefail

script_dir="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
repo_root="$(CDPATH= cd -- "$script_dir/../.." && pwd)"
temp_root="$(mktemp -d "${TMPDIR:-/tmp}/branchdock-sync-readiness.XXXXXX")"
remote_dir="$temp_root/remote.git"
repo_dir="$temp_root/repo"
publisher_dir="$temp_root/publisher"

cleanup() {
  rm -rf "$temp_root"
}
trap cleanup EXIT

run_branchdock() {
  if [[ -n "${BRANCHDOCK_BIN:-}" ]]; then
    "$BRANCHDOCK_BIN" "$@"
    return
  fi
  (cd "$repo_root" && go run ./cmd/branchdock "$@")
}

git init --quiet --bare "$remote_dir"
git init --quiet --initial-branch=main "$publisher_dir"
git -C "$publisher_dir" remote add origin "$remote_dir"
git -C "$publisher_dir" config user.name "Branchdock Sync Example"
git -C "$publisher_dir" config user.email "branchdock-sync-example@example.invalid"
git -C "$publisher_dir" config commit.gpgsign false
printf '初始内容\n' > "$publisher_dir/README.txt"
git -C "$publisher_dir" add README.txt
git -C "$publisher_dir" commit --quiet -m '建立同步演练基线'
git -C "$publisher_dir" push --quiet --set-upstream origin main
git -C "$remote_dir" symbolic-ref HEAD refs/heads/main

git clone --quiet "$remote_dir" "$repo_dir"
git -C "$repo_dir" config user.name "Branchdock Sync Example"
git -C "$repo_dir" config user.email "branchdock-sync-example@example.invalid"
git -C "$repo_dir" config commit.gpgsign false
git -C "$repo_dir" switch --quiet -c feature/sync
git -C "$repo_dir" push --quiet --set-upstream origin feature/sync

printf '%s\n' '== 1. 当前分支与本地 main 相同：领先 0，落后 0 =='
run_branchdock branch-review --repo "$repo_dir" --base main

printf '待审阅内容\n' > "$repo_dir/feature.txt"
git -C "$repo_dir" add feature.txt
git -C "$repo_dir" commit --quiet -m '添加同步演练分支'
git -C "$repo_dir" push --quiet --set-upstream origin feature/sync

git -C "$publisher_dir" fetch --quiet origin
git -C "$publisher_dir" merge --quiet --ff-only origin/feature/sync
printf '远端后来增加的内容\n' > "$publisher_dir/remote.txt"
git -C "$publisher_dir" add remote.txt
git -C "$publisher_dir" commit --quiet -m '发布远端新提交'
git -C "$publisher_dir" push --quiet origin main

printf '%s\n' '== 2. 当前分支领先本地 main：领先 1，落后 0；尚未 fetch =='
printf 'main...origin/main（左=本地 main 独有，右=origin/main 独有）: '
git -C "$repo_dir" rev-list --left-right --count main...origin/main
run_branchdock branch-review --repo "$repo_dir" --base main
run_branchdock branch-review --repo "$repo_dir" --base origin/main

printf '%s\n' '== 手动准备：fetch 远端；不是 Branchdock 自动执行，本地 main 尚未移动 =='
git -C "$repo_dir" fetch --quiet --prune origin
printf 'main...origin/main（左=本地 main 独有，右=origin/main 独有）: '
git -C "$repo_dir" rev-list --left-right --count main...origin/main
printf '%s\n' '== 当前分支落后 origin/main：领先 0，落后 1；仅展示同步命令，不执行 =='
run_branchdock branch-review --repo "$repo_dir" --base origin/main
printf '%s\n' '== 同一时刻仍领先本地 main：领先 1，落后 0；fetch 不会移动本地 main =='
run_branchdock branch-review --repo "$repo_dir" --base main

printf '%s\n' '== 手动准备：移动未检出的临时 main 引用；不是 Branchdock 自动执行 =='
git -C "$repo_dir" branch --force main origin/main

printf '%s\n' '== 3. 当前分支落后本地 main：领先 0，落后 1；仅展示同步命令，不执行 =='
run_branchdock branch-review --repo "$repo_dir" --base main

printf '分支后来增加的内容\n' > "$repo_dir/local.txt"
git -C "$repo_dir" add local.txt
git -C "$repo_dir" commit --quiet -m '添加功能分支独有提交'
git -C "$repo_dir" push --quiet origin feature/sync

printf '%s\n' '== 4. 当前分支与本地 main 分叉：领先 1，落后 1；仅展示同步命令，不执行 =='
run_branchdock branch-review --repo "$repo_dir" --base main

printf '%s\n' '== 同一份审阅的 JSON 输出 =='
run_branchdock branch-review --repo "$repo_dir" --base main --json

printf '仅保留在工作区的草稿\n' > "$repo_dir/draft.txt"
printf '%s\n' '== 5. 保留未提交草稿：查看未提交范围，注意同步前的提示 =='
run_branchdock branch-review --repo "$repo_dir" --base main --scope uncommitted
rm "$repo_dir/draft.txt"

git -C "$repo_dir" remote remove origin
printf '%s\n' '== 6. 缺少远程配置：比较 refs/remotes/origin/main 时无法比较，需先检查远程配置 =='
run_branchdock branch-review --repo "$repo_dir" --base refs/remotes/origin/main
run_branchdock branch-review --repo "$repo_dir" --base refs/remotes/origin/main --json

printf '%s\n' '== 7. 缺少本地目标分支：应显示无法比较，不伪装成已同步 =='
run_branchdock branch-review --repo "$repo_dir" --base missing-target
run_branchdock branch-review --repo "$repo_dir" --base missing-target --json

printf '%s\n' '演练结束：所列同步命令均未由 Branchdock 执行；临时仓库将自动删除。'
