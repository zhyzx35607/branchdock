#!/usr/bin/env bash

set -euo pipefail

script_dir="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
repo_root="$(CDPATH= cd -- "$script_dir/../.." && pwd)"
temp_root="$(mktemp -d "${TMPDIR:-/tmp}/branchdock-file-diff.XXXXXX")"
trap 'rm -rf -- "$temp_root"' EXIT
temp_root="$(CDPATH= cd -- "$temp_root" && pwd)"
repo_dir="$temp_root/repo"

branchdock_bin="${BRANCHDOCK_BIN:-}"
if [[ -z "$branchdock_bin" ]]; then
  branchdock_bin="$temp_root/branchdock"
  (cd "$repo_root" && go build -o "$branchdock_bin" .)
fi

git init --quiet --initial-branch=main "$repo_dir"
git -C "$repo_dir" config user.name 'Branchdock File Diff Example'
git -C "$repo_dir" config user.email 'branchdock-file-diff@example.invalid'
git -C "$repo_dir" config commit.gpgsign false
mkdir -p "$repo_dir/src" "$repo_dir/config" "$repo_dir/docs"
printf 'package app\n\nconst version = 1\n' > "$repo_dir/src/app.go"
printf 'enabled: true\n' > "$repo_dir/config/legacy.yaml"
git -C "$repo_dir" add -- src/app.go config/legacy.yaml
git -C "$repo_dir" commit --quiet -m '建立文件筛选演练基线'

git -C "$repo_dir" switch --quiet -c feature/file-filter
printf 'package app\n\nconst version = 2\n' > "$repo_dir/src/app.go"
printf '# 使用说明\n' > "$repo_dir/docs/guide.MD"
git -C "$repo_dir" rm --quiet -- config/legacy.yaml
git -C "$repo_dir" add -- src/app.go docs/guide.MD
git -C "$repo_dir" commit --quiet -m '更新代码、添加说明并移除旧配置'
git -C "$repo_dir" remote add origin https://github.com/example/branchdock-file-diff.git

compare=(branch-diff --repo "$repo_dir" --base main --target feature/file-filter)

printf '\n%s\n' '== 按路径筛选并预览修改文件 src/app.go =='
"$branchdock_bin" "${compare[@]}" --file-path src/ --file src/app.go

printf '\n%s\n' '== 按扩展名筛选已删除文件 config/legacy.yaml =='
"$branchdock_bin" "${compare[@]}" --extension .YAML

printf '\n%s\n' '== 在当前分支按路径、扩展名和类型审阅新增文档 =='
"$branchdock_bin" branch-review --path "$repo_dir" --base main \
  --file-path docs/ --extension md --type docs

printf '\n%s\n' '== 重复指定路径和扩展名，导出只含代码和文档的补丁 =='
patch_file="$temp_root/selected.patch"
"$branchdock_bin" "${compare[@]}" --file-path src/ --file-path docs/ \
  --extension go --extension .md --patch "$patch_file"
git apply --stat -- "$patch_file"

printf '\n%s\n' '== 查看没有文件匹配时的提示 =='
"$branchdock_bin" "${compare[@]}" --file-path no-such-file

printf '\n%s\n' '== 移除 GitHub 远程配置，查看本地 Git 命令 =='
git -C "$repo_dir" remote remove origin
"$branchdock_bin" "${compare[@]}" --file-path src/
