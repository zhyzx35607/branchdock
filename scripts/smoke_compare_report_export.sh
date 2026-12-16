#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-compare-report-export.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
binary="$temporary_dir/branchdock"
report_file="$temporary_dir/reports/branch-comparison.md"
empty_report_file="$temporary_dir/reports/empty-comparison.md"
exact_report_file="$temporary_dir/reports/exact-comparison.md"

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

export GIT_AUTHOR_NAME='Branchdock Report Export Smoke Test'
export GIT_AUTHOR_EMAIL='branchdock-report-export@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export GIT_OPTIONAL_LOCKS=0
export LC_ALL=C

fail() {
  printf 'Compare report export smoke test failed: %s\n' "$*" >&2
  exit 1
}

assert_contains() {
  local expected="$1"
  local file="$2"
  if ! grep -Fq -- "$expected" "$file"; then
    printf 'Expected content was missing: %s\n' "$expected" >&2
    cat "$file" >&2
    exit 1
  fi
}

assert_not_contains() {
  local unexpected="$1"
  local file="$2"
  if grep -Fq -- "$unexpected" "$file"; then
    printf 'Unexpected content was present: %s\n' "$unexpected" >&2
    cat "$file" >&2
    exit 1
  fi
}

capture_repository_state() {
  local destination="$1"
  local index_path

  mkdir -p "$destination"
  git -C "$fixture_repo" symbolic-ref --quiet HEAD > "$destination/current-ref"
  git -C "$fixture_repo" rev-parse HEAD > "$destination/head"
  git -C "$fixture_repo" status --porcelain=v2 --untracked-files=all -z > "$destination/status"
  git -C "$fixture_repo" for-each-ref --sort=refname \
    --format='%(refname) %(objectname)' refs > "$destination/refs"
  git -C "$fixture_repo" diff --cached --binary --no-ext-diff -- > "$destination/staged.diff"
  git -C "$fixture_repo" diff --binary --no-ext-diff -- > "$destination/unstaged.diff"
  index_path="$(git -C "$fixture_repo" rev-parse --git-path index)"
  if [[ "$index_path" != /* ]]; then
    index_path="$fixture_repo/$index_path"
  fi
  sha256sum "$index_path" | cut -d ' ' -f 1 > "$destination/index.sha256"

  python3 - "$fixture_repo" "$destination/worktree.json" <<'PY'
import hashlib
import json
import os
import stat
import sys

root, output_path = sys.argv[1:]
entries = {}

for current, directories, filenames in os.walk(root, topdown=True, followlinks=False):
    if current == root:
        directories[:] = [name for name in directories if name != ".git"]
    for name in sorted(directories + filenames):
        path = os.path.join(current, name)
        relative = os.path.relpath(path, root)
        metadata = os.lstat(path)
        entry = {"mode": stat.S_IMODE(metadata.st_mode)}
        if stat.S_ISLNK(metadata.st_mode):
            entry["type"] = "symlink"
            entry["target"] = os.readlink(path)
        elif stat.S_ISREG(metadata.st_mode):
            entry["type"] = "file"
            digest = hashlib.sha256()
            with open(path, "rb") as file:
                for chunk in iter(lambda: file.read(1024 * 1024), b""):
                    digest.update(chunk)
            entry["sha256"] = digest.hexdigest()
        elif stat.S_ISDIR(metadata.st_mode):
            entry["type"] = "directory"
        else:
            entry["type"] = "other"
        entries[relative] = entry

with open(output_path, "w", encoding="utf-8") as output:
    json.dump(entries, output, sort_keys=True, indent=2)
    output.write("\n")
PY
}

run_markdown_export() {
  local base="$1"
  local target="$2"
  local output="$3"
  local log="$4"

  if ! "$binary" branch-diff --repo "$fixture_repo" --base "$base" --target "$target" \
    --format markdown --output "$output" > "$log" 2>&1; then
    cat "$log" >&2
    fail "branch-diff Markdown export failed for $base and $target"
  fi
  [[ -s "$output" ]] || fail "branch-diff did not export Markdown report: $output"
}

run_exact_markdown_export() {
  local base_ref="$1"
  local target_ref="$2"
  local output="$3"
  local log="$4"

  if ! "$binary" branch-diff --repo "$fixture_repo" --base-ref "$base_ref" --target-ref "$target_ref" \
    --format markdown --output "$output" > "$log" 2>&1; then
    cat "$log" >&2
    fail "exact branch-diff Markdown export failed for $base_ref and $target_ref"
  fi
  [[ -s "$output" ]] || fail "branch-diff did not export exact Markdown report: $output"
}

printf 'Building branchdock CLI...\n'
(cd "$repo_root" && go build -o "$binary" ./cmd/branchdock)

mkdir -p "$fixture_repo/资料" "$fixture_repo/文档" "$temporary_dir/reports"
git -C "$fixture_repo" init --quiet --initial-branch=main
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null
git -C "$fixture_repo" config core.quotePath false
git -C "$fixture_repo" config commit.gpgsign false

printf '基线文本第一行\n保留的旧文档内容\n' > "$fixture_repo/文档/待重命名.md"
printf '基线中的共享说明\n' > "$fixture_repo/资料/项目说明.txt"
printf '基线\000二进制\377字节\n' > "$fixture_repo/资料/图像数据.bin"
printf '将被删除的说明\n' > "$fixture_repo/资料/待删除说明.md"
printf '稳定内容\n' > "$fixture_repo/stable.txt"
git -C "$fixture_repo" add -- .
git -C "$fixture_repo" commit --quiet -m '建立分支比较基线'
merge_base="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" switch --quiet --create feature
printf '功能分支的项目说明\n' > "$fixture_repo/资料/项目说明.txt"
git -C "$fixture_repo" add -- '资料/项目说明.txt'
git -C "$fixture_repo" commit --quiet -m '功能：更新中文路径文件'

git -C "$fixture_repo" mv -- '文档/待重命名.md' '文档/已重命名.md'
printf '基线文本第一行\n保留的旧文档内容\n新增一行\n' > "$fixture_repo/文档/已重命名.md"
git -C "$fixture_repo" add -- '文档/已重命名.md'
git -C "$fixture_repo" commit --quiet -m '功能：重命名并扩展文档'

printf '目标分支\000更新后的二进制\376数据\n' > "$fixture_repo/资料/图像数据.bin"
printf '新增文件内容\n第二行\n' > "$fixture_repo/资料/新增说明.md"
git -C "$fixture_repo" rm -- '资料/待删除说明.md'
git -C "$fixture_repo" add -- '资料/图像数据.bin' '资料/新增说明.md'
git -C "$fixture_repo" commit --quiet -m '功能：更新二进制并添加说明'

git -C "$fixture_repo" switch --quiet main
printf '仅主线内容\n' > "$fixture_repo/main-only.txt"
git -C "$fixture_repo" add -- main-only.txt
git -C "$fixture_repo" commit --quiet -m '主线：增加独有内容'
git -C "$fixture_repo" branch empty-target main
feature_tip="$(git -C "$fixture_repo" rev-parse feature)"
main_commit="$(git -C "$fixture_repo" rev-parse main)"
feature_first_commit="$(git -C "$fixture_repo" rev-parse feature~2)"
feature_second_commit="$(git -C "$fixture_repo" rev-parse feature~1)"

printf '已暂存的脏工作区内容\n' > "$fixture_repo/stable.txt"
git -C "$fixture_repo" add -- stable.txt
printf '未暂存的脏工作区内容\n' > "$fixture_repo/资料/项目说明.txt"
printf '未跟踪的脏工作区内容\n' > "$fixture_repo/临时未跟踪.txt"

before="$temporary_dir/state-before"
after="$temporary_dir/state-after"
capture_repository_state "$before"

run_markdown_export main feature "$report_file" "$temporary_dir/report-export.log"
assert_contains '# 分支差异报告' "$report_file"
assert_contains '- 基准分支：`main`' "$report_file"
assert_contains '- 目标分支：`feature`' "$report_file"
assert_contains '- 比较范围：`main...feature`' "$report_file"
assert_contains "- 共同祖先：\`$merge_base\`" "$report_file"
assert_contains "- 提交范围：\`$merge_base..main\`（基准侧），\`$merge_base..feature\`（目标侧）" "$report_file"
assert_contains '提交数：基准侧 1，目标侧 3' "$report_file"
assert_contains "| $main_commit | 主线：增加独有内容 |" "$report_file"
assert_contains "| $feature_first_commit | 功能：更新中文路径文件 |" "$report_file"
assert_contains "| $feature_second_commit | 功能：重命名并扩展文档 |" "$report_file"
assert_contains "| $feature_tip | 功能：更新二进制并添加说明 |" "$report_file"
assert_contains '主线：增加独有内容' "$report_file"
assert_contains '功能：更新中文路径文件' "$report_file"
assert_contains '功能：重命名并扩展文档' "$report_file"
assert_contains '功能：更新二进制并添加说明' "$report_file"
assert_contains '| 文件 | 原路径 | 状态 | 新增行 | 删除行 | 类型 |' "$report_file"
assert_contains '| 资料/项目说明.txt |  | 修改 | 1 | 1 | 文本 |' "$report_file"
assert_contains '| 文档/已重命名.md | 文档/待重命名.md | 重命名 | 1 | 0 | 文本 |' "$report_file"
assert_contains '| 资料/图像数据.bin |  | 修改 | 0 | 0 | 二进制 |' "$report_file"
assert_contains '| 资料/待删除说明.md |  | 删除 | 0 | 1 | 文本 |' "$report_file"
assert_contains '| 资料/新增说明.md |  | 新增 | 2 | 0 | 文本 |' "$report_file"
assert_contains '文件数：5；新增 4 行，删除 2 行' "$report_file"
assert_contains 'GIT binary patch' "$report_file"
assert_contains '+功能分支的项目说明' "$report_file"
assert_contains '+新增一行' "$report_file"
assert_not_contains '已暂存的脏工作区内容' "$report_file"
assert_not_contains '未暂存的脏工作区内容' "$report_file"
assert_not_contains '未跟踪的脏工作区内容' "$report_file"

run_exact_markdown_export "$merge_base" "$feature_tip" "$exact_report_file" "$temporary_dir/exact-export.log"
assert_contains '- 基准端点：`'"$merge_base"'`' "$exact_report_file"
assert_contains '- 目标端点：`'"$feature_tip"'`' "$exact_report_file"
assert_contains '- 比较方式：精确端点差异（仅比较两个提交快照）' "$exact_report_file"
assert_contains '- 比较范围：`'"$merge_base..$feature_tip"'`' "$exact_report_file"
assert_contains '| 文档/已重命名.md | 文档/待重命名.md | 重命名 | 1 | 0 | 文本 |' "$exact_report_file"
assert_contains '+新增一行' "$exact_report_file"
assert_not_contains '主线：增加独有内容' "$exact_report_file"
assert_not_contains '未暂存的脏工作区内容' "$exact_report_file"

run_markdown_export main empty-target "$empty_report_file" "$temporary_dir/empty-export.log"
assert_contains '# 分支差异报告' "$empty_report_file"
assert_contains '提交数：基准侧 0，目标侧 0' "$empty_report_file"
assert_contains '文件数：0；新增 0 行，删除 0 行' "$empty_report_file"
assert_contains '无文件差异。' "$empty_report_file"
assert_contains '无补丁内容。' "$empty_report_file"
assert_not_contains 'diff --git ' "$empty_report_file"

capture_repository_state "$after"
if ! diff -ru "$before" "$after"; then
  fail 'Markdown exports changed the checked-out branch, refs, index, staged/unstaged changes, or worktree files'
fi

printf 'Real CLI commands exported and re-read all Markdown reports.\n'
printf 'Compare report export smoke test passed: commit history, exact endpoints, Chinese paths, rename paths, binary file, empty comparison, dirty-worktree isolation, and repository immutability verified.\n'
