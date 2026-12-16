#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_dir="$(mktemp -d "${TMPDIR:-/tmp}/branchdock-working-tree-patch.XXXXXX")"
source_repo="$temporary_dir/source repo"
apply_repo="$temporary_dir/apply repo"
binary="$temporary_dir/branchdock"
selected_path='资料/选择 的二进制.bin'
staged_patch="$temporary_dir/staged.patch"
unstaged_patch="$temporary_dir/unstaged.patch"
snapshot_before="$temporary_dir/snapshot-before"
snapshot_after="$temporary_dir/snapshot-after"

trap 'rm -rf "$temporary_dir"' EXIT

export GIT_AUTHOR_NAME='Branchdock Smoke Test'
export GIT_AUTHOR_EMAIL='branchdock-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_OPTIONAL_LOCKS=0
export GIT_TERMINAL_PROMPT=0

fail() {
  printf '工作树补丁导出冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

run_export() {
  local source="$1"
  local output="$2"
  local log="$3"

  if ! (cd "$source_repo" && "$binary" working-tree-patch \
    --source "$source" --file "$selected_path" --output "$output") > "$log" 2>&1; then
    cat "$log" >&2
    fail "导出 $source 补丁失败"
  fi
}

snapshot_source_repo() {
  local snapshot_prefix="$1"
  local index_path

  git -C "$source_repo" rev-parse HEAD > "$snapshot_prefix.head"
  git -C "$source_repo" status --porcelain=v2 --untracked-files=all -z > "$snapshot_prefix.status"
  git -C "$source_repo" diff --cached --binary > "$snapshot_prefix.staged"
  git -C "$source_repo" diff --binary > "$snapshot_prefix.unstaged"
  index_path="$(git -C "$source_repo" rev-parse --git-path index)"
  [[ "$index_path" = /* ]] || index_path="$source_repo/$index_path"
  cp "$index_path" "$snapshot_prefix.index"
}

assert_source_repo_unchanged() {
  local before_prefix="$1"
  local after_prefix="$2"
  local snapshot_part

  for snapshot_part in head status staged unstaged index; do
    cmp -s "$before_prefix.$snapshot_part" "$after_prefix.$snapshot_part" || \
      fail "导出命令改变了源仓库 $snapshot_part 快照"
  done
}

git --version >/dev/null
go version >/dev/null
go -C "$repo_root" build -o "$binary" ./cmd/branchdock

mkdir -p "$source_repo/资料"
git -C "$source_repo" init --quiet --initial-branch=main
git -C "$source_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$source_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$source_repo" config core.hooksPath /dev/null
git -C "$source_repo" config commit.gpgsign false

printf '基线\000文件\377内容\n' > "$source_repo/$selected_path"
printf '未选暂存基线\n' > "$source_repo/资料/未选中的暂存文件.txt"
printf '未选未暂存基线\n' > "$source_repo/资料/未选中的未暂存文件.txt"
git -C "$source_repo" add -- .
git -C "$source_repo" commit --quiet -m '建立工作树补丁导出基线'
base_commit="$(git -C "$source_repo" rev-parse HEAD)"

git clone --quiet "$source_repo" "$apply_repo"
[[ "$(git -C "$apply_repo" rev-parse HEAD)" == "$base_commit" ]] || \
  fail '源仓库与应用仓库没有从同一提交开始'

printf '基线\000已暂存\377内容\n' > "$source_repo/$selected_path"
git -C "$source_repo" add -- "$selected_path"
printf '基线\000已暂存且未暂存\376最终内容\n' > "$source_repo/$selected_path"

printf '未选暂存修改\n' > "$source_repo/资料/未选中的暂存文件.txt"
git -C "$source_repo" add -- '资料/未选中的暂存文件.txt'
printf '未选未暂存修改\n' > "$source_repo/资料/未选中的未暂存文件.txt"
printf '未选中的未跟踪内容\n' > "$source_repo/资料/未跟踪文件.txt"

snapshot_source_repo "$snapshot_before"
run_export staged "$staged_patch" "$temporary_dir/export-staged.log"
run_export unstaged "$unstaged_patch" "$temporary_dir/export-unstaged.log"
snapshot_source_repo "$snapshot_after"
assert_source_repo_unchanged "$snapshot_before" "$snapshot_after"

for patch in "$staged_patch" "$unstaged_patch"; do
  [[ -s "$patch" ]] || fail "导出了空补丁：$patch"
  diff_count="$(grep -c '^diff --git ' "$patch" || true)"
  [[ "$diff_count" -eq 1 ]] || fail "补丁包含了所选文件以外的内容：$patch"
  grep -Fq -- 'GIT binary patch' "$patch" || fail "补丁未保留二进制差异：$patch"
done

git -C "$apply_repo" apply --check --binary "$staged_patch" || \
  fail '暂存补丁无法应用于共同基线'
git -C "$apply_repo" apply --binary "$staged_patch" || \
  fail '应用暂存补丁失败'
printf '基线\000已暂存\377内容\n' > "$temporary_dir/expected-staged.bin"
cmp "$temporary_dir/expected-staged.bin" "$apply_repo/$selected_path" || \
  fail '暂存补丁混入了未暂存版本'

git -C "$apply_repo" apply --check --binary "$unstaged_patch" || \
  fail '未暂存补丁无法接续应用于暂存版本'
git -C "$apply_repo" apply --binary "$unstaged_patch" || \
  fail '应用未暂存补丁失败'
printf '基线\000已暂存且未暂存\376最终内容\n' > "$temporary_dir/expected-final.bin"
cmp "$temporary_dir/expected-final.bin" "$apply_repo/$selected_path" || \
  fail '暂存和未暂存补丁没有还原最终二进制内容'

printf '未选暂存基线\n' > "$temporary_dir/expected-unselected-staged.txt"
printf '未选未暂存基线\n' > "$temporary_dir/expected-unselected-unstaged.txt"
cmp "$temporary_dir/expected-unselected-staged.txt" \
  "$apply_repo/资料/未选中的暂存文件.txt" || fail '暂存补丁包含了未选文件'
cmp "$temporary_dir/expected-unselected-unstaged.txt" \
  "$apply_repo/资料/未选中的未暂存文件.txt" || fail '未暂存补丁包含了未选文件'
[[ ! -e "$apply_repo/资料/未跟踪文件.txt" ]] || fail '补丁包含了未跟踪文件'

printf '验收源码 HEAD：%s\n' "$(git -C "$repo_root" rev-parse HEAD)"
printf '工具版本：'; git --version; go version
printf '通过：HEAD、索引字节、状态、暂存/未暂存差异快照均未改变。\n'
printf '通过：同基线仓库中的中文路径二进制暂存/未暂存补丁可分别检查并应用，未选内容及未跟踪文件被排除。\n'
