#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="$(mktemp -d "${TMPDIR:-/tmp}/branchdock-historical-file-export.XXXXXX")"
trap 'rm -rf "$temporary_root"' EXIT

fixture_repo="$temporary_root/repo with spaces"
binary="$temporary_root/branchdock"
old_path='资料/旧版 文件.bin'
new_path='归档/最终 文件.bin'
untracked_path='草稿/未跟踪 状态.txt'
old_expected="$temporary_root/expected-old.bin"
new_expected="$temporary_root/expected-new.bin"
old_export="$temporary_root/export-old.bin"
new_export="$temporary_root/export-new.bin"

export GIT_AUTHOR_NAME='Branchdock Smoke Test'
export GIT_AUTHOR_EMAIL='branchdock-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_OPTIONAL_LOCKS=0
export GIT_TERMINAL_PROMPT=0

git --version >/dev/null
go version >/dev/null
go -C "$repo_root" build -o "$binary" ./cmd/branchdock

mkdir -p "$fixture_repo"
git -C "$fixture_repo" init --quiet --initial-branch=main
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config commit.gpgsign false

mkdir -p "$fixture_repo/资料"
printf 'Branchdock binary fixture with shared rename content: \000\377\201\376 and trailing shared payload data.\n' > "$old_expected"
cp "$old_expected" "$fixture_repo/$old_path"
git -C "$fixture_repo" add -- "$old_path"
git -C "$fixture_repo" commit --quiet -m '添加中文路径历史文件'
old_commit="$(git -C "$fixture_repo" rev-parse HEAD)"

mkdir -p "$fixture_repo/归档"
git -C "$fixture_repo" mv -- "$old_path" "$new_path"
git -C "$fixture_repo" commit --quiet -m '重命名中文路径历史文件'
rename_commit="$(git -C "$fixture_repo" rev-parse HEAD)"
printf 'Branchdock binary fixture with shared rename content: \000\376\201\376 and trailing shared payload data.\n' > "$new_expected"
cp "$new_expected" "$fixture_repo/$new_path"
git -C "$fixture_repo" add -- "$new_path"
git -C "$fixture_repo" commit --quiet -m '更新重命名后的二进制文件'
renamed_commit="$(git -C "$fixture_repo" rev-parse HEAD)"

if ! git -C "$fixture_repo" show --format= --name-status --find-renames "$rename_commit" | grep -Eq '^R[0-9]+[[:space:]]'; then
  printf '错误：测试提交未被 Git 识别为文件重命名。\n' >&2
  exit 1
fi

printf '已暂存修改\000\377\n' > "$fixture_repo/$new_path"
git -C "$fixture_repo" add -- "$new_path"
printf '工作区未暂存修改\000\376\n' > "$fixture_repo/$new_path"
mkdir -p "$fixture_repo/草稿"
printf '未跟踪哨兵内容\n' > "$fixture_repo/$untracked_path"

snapshot_dir="$temporary_root/state-before"
mkdir -p "$snapshot_dir"
snapshot_state() {
  local destination="$1"
  local index_path

  mkdir -p "$destination"
  git -C "$fixture_repo" --no-optional-locks status --porcelain=v2 --untracked-files=all -z > "$destination/status"
  git -C "$fixture_repo" --no-optional-locks diff --cached --binary --full-index > "$destination/staged.diff"
  git -C "$fixture_repo" --no-optional-locks diff --binary --full-index > "$destination/unstaged.diff"
  git -C "$fixture_repo" rev-parse HEAD > "$destination/head"
  git -C "$fixture_repo" symbolic-ref --short HEAD > "$destination/branch"
  index_path="$(git -C "$fixture_repo" rev-parse --git-path index)"
  if [[ "$index_path" != /* ]]; then
    index_path="$fixture_repo/$index_path"
  fi
  cp "$index_path" "$destination/index"
  cp "$fixture_repo/$new_path" "$destination/tracked-worktree-file"
  cp "$fixture_repo/$untracked_path" "$destination/untracked-file"
}

snapshot_state "$snapshot_dir"

"$binary" file-history --root "$fixture_repo" --file "$old_path" --commit "$old_commit" --out "$old_export"
cmp "$old_expected" "$old_export"
"$binary" file-history --root "$fixture_repo" --file "$new_path" --commit "$renamed_commit" --out "$new_export"
cmp "$new_expected" "$new_export"

wrong_path_export="$temporary_root/wrong-path.bin"
if "$binary" file-history --root "$fixture_repo" --file "$old_path" --commit "$renamed_commit" --out "$wrong_path_export" > "$temporary_root/wrong-path.log" 2>&1; then
  printf '错误：重命名后的提交错误接受了旧文件路径。\n' >&2
  exit 1
fi
if [[ -e "$wrong_path_export" ]]; then
  printf '错误：无效历史路径创建了导出文件。\n' >&2
  exit 1
fi

snapshot_after="$temporary_root/state-after"
snapshot_state "$snapshot_after"
for state_file in status staged.diff unstaged.diff head branch index tracked-worktree-file untracked-file; do
  if ! cmp -s "$snapshot_dir/$state_file" "$snapshot_after/$state_file"; then
    printf '错误：历史文件导出改变了 Git 状态（%s）。\n' "$state_file" >&2
    exit 1
  fi
done

printf '通过：中文历史路径、重命名路径、二进制逐字节导出及脏工作区只读性均已验证。\n'
