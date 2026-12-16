#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-commit-range-patch.XXXXXX")"
source_repo="$temporary_dir/source repository"
destination_repo="$temporary_dir/destination workspace"
binary="$temporary_dir/branchdock"
patch_file="$temporary_dir/提交范围.patch"

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

fail() {
  printf '提交范围补丁冒烟测试失败：%s\n' "$*" >&2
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

snapshot_source_repository() {
  local destination="$1"
  local index_path

  mkdir -p "$destination"
  git -C "$source_repo" symbolic-ref --quiet HEAD > "$destination/symbolic-head"
  git -C "$source_repo" rev-parse HEAD > "$destination/head"
  git -C "$source_repo" for-each-ref --sort=refname \
    --format='%(refname) %(objectname) %(symref)' refs > "$destination/refs"
  git -C "$source_repo" status --porcelain=v2 --untracked-files=all -z > "$destination/status"
  git -C "$source_repo" diff --cached --binary > "$destination/staged"
  git -C "$source_repo" diff --binary > "$destination/unstaged"
  cp "$source_repo/资料/未跟踪状态.txt" "$destination/untracked"

  index_path="$(git -C "$source_repo" rev-parse --git-path index)"
  if [[ "$index_path" != /* ]]; then
    index_path="$source_repo/$index_path"
  fi
  cp "$index_path" "$destination/index"
}

assert_failure_is_clear() {
  local label="$1"
  local output_file="$2"
  local first_hint="$3"
  local second_hint="$4"

  if [[ ! -s "$output_file" ]]; then
    fail "$label 失败时没有给出说明"
  fi
  if ! grep -Fq -- "$first_hint" "$output_file" && \
    ! grep -Fq -- "$second_hint" "$output_file"; then
    printf '%s 的错误信息未说明原因：\n' "$label" >&2
    cat "$output_file" >&2
    exit 1
  fi
}

printf '构建 Branchdock 命令行工具……\n'
if ! go -C "$repo_root" build -o "$binary" .; then
  fail '构建命令行工具失败'
fi

mkdir -p "$source_repo/资料"
git -C "$source_repo" init --quiet --initial-branch=main
git -C "$source_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$source_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$source_repo" config core.hooksPath /dev/null
git -C "$source_repo" config commit.gpgsign false

printf '第一行：共同基线\n第二行：共同基线\n第三行：保留内容\n第四行：保留内容\n第五行：保留内容\n第六行：保留内容\n' \
  > "$source_repo/资料/旧 文件.txt"
printf '基线\000二进制\377内容\n' > "$source_repo/资料/二进制 文件.bin"
printf '提交范围内将删除的文件\n' > "$source_repo/资料/待删除.txt"
git -C "$source_repo" add --all
git -C "$source_repo" commit --quiet -m '建立提交范围补丁基线'
base_commit="$(git -C "$source_repo" rev-parse HEAD)"
git -C "$source_repo" tag '验收-基线' "$base_commit"

git clone --quiet "$source_repo" "$destination_repo"
[[ "$(git -C "$destination_repo" rev-parse HEAD)" == "$base_commit" ]] || \
  fail '源仓库与目的工作区没有从同一基线开始'

git -C "$source_repo" mv -- '资料/旧 文件.txt' '资料/新 文件.txt'
printf '第一行：首次修改\n第二行：共同基线\n第三行：保留内容\n第四行：保留内容\n第五行：保留内容\n第六行：保留内容\n' \
  > "$source_repo/资料/新 文件.txt"
printf '首次修改\000二进制\376内容\n' > "$source_repo/资料/二进制 文件.bin"
printf '新增文件的首次内容\n' > "$source_repo/资料/新增 文件.txt"
git -C "$source_repo" rm --quiet -- '资料/待删除.txt'
git -C "$source_repo" add --all
git -C "$source_repo" commit --quiet -m '重命名文本并修改二进制及增删文件'

printf '第一行：首次修改\n第二行：再次修改\n第三行：保留内容\n第四行：保留内容\n第五行：保留内容\n第六行：保留内容\n' \
  > "$source_repo/资料/新 文件.txt"
printf '最终修改\000二进制\375内容\n' > "$source_repo/资料/二进制 文件.bin"
printf '新增文件的最终内容\n' > "$source_repo/资料/新增 文件.txt"
git -C "$source_repo" add --all
git -C "$source_repo" commit --quiet -m '继续修改文本与二进制文件'
target_commit="$(git -C "$source_repo" rev-parse HEAD)"
target_tree="$(git -C "$source_repo" rev-parse "$target_commit^{tree}")"

rename_status="$temporary_dir/重命名状态.txt"
git -C "$source_repo" diff --name-status --find-renames "$base_commit" "$target_commit" \
  > "$rename_status"
if ! grep -Eq '^R[0-9]+[[:space:]]' "$rename_status"; then
  fail '测试提交范围未形成可识别的文件重命名'
fi

printf '为只读检查准备暂存、未暂存及未跟踪改动……\n'
printf '仅用于验证暂存区不变\n' > "$source_repo/资料/新 文件.txt"
git -C "$source_repo" add -- '资料/新 文件.txt'
printf '仅用于验证未暂存内容不变\n' >> "$source_repo/资料/新 文件.txt"
printf '仅用于验证未跟踪内容不变\000\377\n' > "$source_repo/资料/未跟踪状态.txt"

snapshot_before="$temporary_dir/源仓库状态-之前"
snapshot_after="$temporary_dir/源仓库状态-之后"
snapshot_source_repository "$snapshot_before"

printf '导出提交范围补丁……\n'
export_log="$temporary_dir/导出输出.txt"
if ! "$binary" commit-range-patch --repo "$source_repo" \
  --range "$base_commit..$target_commit" --output "$patch_file" > "$export_log" 2>&1; then
  cat "$export_log" >&2
  fail '有效提交范围补丁导出失败'
fi
if [[ ! -s "$patch_file" ]]; then
  fail '有效提交范围导出了空补丁'
fi
grep -Fq -- 'GIT binary patch' "$patch_file" || fail '导出的补丁没有保留二进制差异'

printf '检查并应用补丁到独立工作区……\n'
if ! git -C "$destination_repo" apply --check --binary "$patch_file"; then
  fail 'Git 检查拒绝了提交范围补丁'
fi
if ! git -C "$destination_repo" apply --binary "$patch_file"; then
  fail '无法在目的工作区应用提交范围补丁'
fi
git -C "$destination_repo" add --all
applied_tree="$(git -C "$destination_repo" write-tree)"
if [[ "$applied_tree" != "$target_tree" ]]; then
  printf '目标提交树：%s\n应用后工作区树：%s\n' "$target_tree" "$applied_tree" >&2
  fail '应用后的目的工作区与源仓库目标提交快照不一致'
fi
printf '✓ 应用后的工作区树与源仓库目标提交一致。\n'

printf '确认无效及无差异范围均明确失败……\n'
invalid_log="$temporary_dir/无效范围输出.txt"
invalid_patch="$temporary_dir/无效范围.patch"
if "$binary" commit-range-patch --repo "$source_repo" \
  --range "不存在的提交..$target_commit" --output "$invalid_patch" \
  > "$invalid_log" 2>&1; then
  fail '无效提交范围意外导出成功'
fi
assert_failure_is_clear '无效提交范围' "$invalid_log" '提交' '范围'
[[ ! -e "$invalid_patch" ]] || fail '无效提交范围创建了输出文件'

empty_log="$temporary_dir/无差异范围输出.txt"
empty_patch="$temporary_dir/无差异.patch"
if "$binary" commit-range-patch --repo "$source_repo" \
  --range "$target_commit..$target_commit" --output "$empty_patch" \
  > "$empty_log" 2>&1; then
  fail '无差异提交范围意外导出成功'
fi
assert_failure_is_clear '无差异提交范围' "$empty_log" '差异' '补丁'
[[ ! -e "$empty_patch" ]] || fail '无差异提交范围创建了输出文件'

printf '确认已有输出文件不会被覆盖……\n'
protected_patch="$temporary_dir/已有补丁.patch"
protected_before="$temporary_dir/已有补丁快照"
protected_log="$temporary_dir/输出保护说明.txt"
printf '必须保留的已有文件内容\000\377\n' > "$protected_patch"
cp "$protected_patch" "$protected_before"
if "$binary" commit-range-patch --repo "$source_repo" \
  --range "$base_commit..$target_commit" --output "$protected_patch" \
  > "$protected_log" 2>&1; then
  fail '已有输出文件时意外导出成功'
fi
assert_failure_is_clear '已有输出文件保护' "$protected_log" '存在' '覆盖'
cmp -s "$protected_before" "$protected_patch" || fail '已有输出文件的内容被改变'

snapshot_source_repository "$snapshot_after"
if ! diff -ru "$snapshot_before" "$snapshot_after"; then
  fail '导出调用改变了源仓库 HEAD、引用、索引或工作区状态'
fi
printf '✓ 源仓库 HEAD、引用、索引、暂存区、未暂存区及未跟踪内容均保持不变。\n'
printf '提交范围补丁端到端冒烟测试通过。\n'
