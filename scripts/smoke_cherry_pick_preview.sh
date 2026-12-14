#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_root="${temporary_root%/}"
if [[ -z "$temporary_root" ]]; then
  temporary_root="/"
fi
temporary_dir="$(mktemp -d "$temporary_root/branchdock-cherry-pick-preview.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
target_worktree="$temporary_dir/target worktree"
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
  printf 'Cherry-pick 冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

assert_output_contains() {
  local expected="$1"
  local output_file="$2"
  if ! grep -Fq -- "$expected" "$output_file"; then
    printf '输出缺少预期内容：%s\n' "$expected" >&2
    cat "$output_file" >&2
    exit 1
  fi
}

assert_output_omits() {
  local unexpected="$1"
  local output_file="$2"
  if grep -Fq -- "$unexpected" "$output_file"; then
    printf '输出泄露了临时路径：%s\n' "$unexpected" >&2
    cat "$output_file" >&2
    exit 1
  fi
}

assert_file_content() {
  local expected="$1"
  local file="$2"
  if [[ ! -f "$file" ]] || [[ "$(cat "$file")" != "$expected" ]]; then
    printf '文件内容不符合预期：%s\n' "$file" >&2
    if [[ -f "$file" ]]; then
      printf '实际内容：\n'
      cat "$file" >&2
    else
      printf '文件不存在。\n' >&2
    fi
    exit 1
  fi
}

capture_index_state() {
  local worktree_path="$1"
  local destination="$2"
  local index_path

  index_path="$(git -C "$worktree_path" rev-parse --git-path index)"
  if [[ "$index_path" != /* ]]; then
    index_path="$worktree_path/$index_path"
  fi
  if [[ -f "$index_path" ]]; then
    sha256sum "$index_path" | cut -d ' ' -f 1 > "$destination/index.sha256"
    stat -c '%s %Y' "$index_path" > "$destination/index.stat"
  else
    printf 'missing\n' > "$destination/index.sha256"
    printf 'missing\n' > "$destination/index.stat"
  fi
}

capture_files() {
  local root="$1"
  local destination="$2"

  python3 - "$root" "$destination" <<'PY'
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
        filenames[:] = [name for name in filenames if name != ".git"]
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
    json.dump(entries, output, ensure_ascii=False, sort_keys=True, indent=2)
    output.write("\n")
PY
}

capture_worktree_state() {
  local worktree_path="$1"
  local destination="$2"
  mkdir -p "$destination"

  if git -C "$worktree_path" symbolic-ref --quiet --short HEAD > "$destination/branch"; then
    :
  else
    printf '(detached)\n' > "$destination/branch"
  fi
  git -C "$worktree_path" rev-parse HEAD > "$destination/head"
  git --no-optional-locks -C "$worktree_path" status --porcelain=v2 --untracked-files=all > "$destination/status"
  git -C "$worktree_path" diff --cached --binary --full-index --no-ext-diff -- > "$destination/staged.diff"
  git -C "$worktree_path" diff --binary --full-index --no-ext-diff -- > "$destination/unstaged.diff"
  git -C "$worktree_path" ls-files --unmerged > "$destination/unmerged"
  capture_index_state "$worktree_path" "$destination"
  capture_files "$worktree_path" "$destination/files.json"
}

capture_repository_state() {
  local destination="$1"
  mkdir -p "$destination"

  if git -C "$fixture_repo" symbolic-ref --quiet HEAD > "$destination/current-ref"; then
    :
  else
    printf '(detached)\n' > "$destination/current-ref"
  fi
  git -C "$fixture_repo" rev-parse HEAD > "$destination/head"
  git --no-optional-locks -C "$fixture_repo" status --porcelain=v2 --untracked-files=all > "$destination/status"
  git -C "$fixture_repo" for-each-ref --sort=refname \
    --format='%(refname) %(objectname)' refs > "$destination/refs"
  git -C "$fixture_repo" worktree list --porcelain > "$destination/worktrees"
  git -C "$fixture_repo" diff --cached --binary --full-index --no-ext-diff -- > "$destination/staged.diff"
  git -C "$fixture_repo" diff --binary --full-index --no-ext-diff -- > "$destination/unstaged.diff"
  git -C "$fixture_repo" ls-files --unmerged > "$destination/unmerged"
  capture_index_state "$fixture_repo" "$destination"
  capture_files "$fixture_repo" "$destination/files.json"
}

assert_state_unchanged() {
  local description="$1"
  local before="$2"
  local after="$3"
  local differences="$temporary_dir/$description-differences.txt"

  if ! diff -ru "$before" "$after" > "$differences"; then
    printf '只读命令改变了%s：\n' "$description" >&2
    cat "$differences" >&2
    exit 1
  fi
}

run_readonly_command() {
  local name="$1"
  shift
  local output_file="$temporary_dir/$name-output.txt"
  local repository_before="$temporary_dir/$name-repository-before"
  local repository_after="$temporary_dir/$name-repository-after"
  local worktree_before="$temporary_dir/$name-worktree-before"
  local worktree_after="$temporary_dir/$name-worktree-after"

  capture_repository_state "$repository_before"
  capture_worktree_state "$target_worktree" "$worktree_before"
  if ! "$binary" "$@" > "$output_file" 2>&1; then
    printf '只读 CLI 命令失败（%s）：\n' "$name" >&2
    cat "$output_file" >&2
    exit 1
  fi
  capture_repository_state "$repository_after"
  capture_worktree_state "$target_worktree" "$worktree_after"
  assert_state_unchanged "仓库（$name）" "$repository_before" "$repository_after"
  assert_state_unchanged "目标工作区（$name）" "$worktree_before" "$worktree_after"
  assert_output_omits "$temporary_dir" "$output_file"
  printf '  ✓ %s 为只读，仓库和目标工作区状态未改变\n' "$name"
}

if ! command -v git >/dev/null 2>&1; then
  fail '未找到 git 命令'
fi
if ! command -v go >/dev/null 2>&1; then
  fail '未找到 go 命令'
fi
if ! command -v python3 >/dev/null 2>&1; then
  fail '未找到 python3 命令（用于比较工作树文件状态）'
fi

printf '构建 Branchdock CLI……\n'
printf 'Git 环境：'
git --version
printf 'Go 环境：'
go version
(cd "$repo_root" && go build -o "$binary" .)

printf '\n创建真实 Git 仓库、来源分支和目标工作区……\n'
git init --quiet -b main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null

printf '基线故事\n' > "$fixture_repo/story.txt"
printf '基线文件\n' > "$fixture_repo/base.txt"
git -C "$fixture_repo" add story.txt base.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立 cherry-pick 基线'
base_commit="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" switch --quiet --create feature/source
printf '来源分支新增文件\n' > "$fixture_repo/success.txt"
git -C "$fixture_repo" add success.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：来源分支新增成功提交'
source_success_hash="$(git -C "$fixture_repo" rev-parse HEAD)"
printf '来源版本\n' > "$fixture_repo/story.txt"
git -C "$fixture_repo" add story.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：来源分支制造冲突'
source_conflict_hash="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" switch --quiet main
git -C "$fixture_repo" worktree add --quiet --detach "$target_worktree" "$base_commit"
git -C "$target_worktree" switch --quiet --create feature/target

printf '来源提交：成功提交 %s，冲突提交 %s\n' "$source_success_hash" "$source_conflict_hash"
printf '目标工作区：%s\n' "$target_worktree"

printf '\n验证只读分支、提交列表、提交预览和初始状态……\n'
run_readonly_command branches pick branches --path "$target_worktree"
assert_output_contains 'main' "$temporary_dir/branches-output.txt"
assert_output_contains 'feature/source' "$temporary_dir/branches-output.txt"
assert_output_contains 'feature/target' "$temporary_dir/branches-output.txt"

run_readonly_command commits pick commits --path "$target_worktree" --branch feature/source
assert_output_contains '冒烟演练：来源分支新增成功提交' "$temporary_dir/commits-output.txt"
assert_output_contains '冒烟演练：来源分支制造冲突' "$temporary_dir/commits-output.txt"
assert_output_contains 'success.txt' "$temporary_dir/commits-output.txt"
assert_output_contains 'story.txt' "$temporary_dir/commits-output.txt"

run_readonly_command preview pick preview --path "$target_worktree" --branch feature/source --commit "$source_success_hash"
assert_output_contains '提交预览' "$temporary_dir/preview-output.txt"
assert_output_contains '来源分支：feature/source' "$temporary_dir/preview-output.txt"
assert_output_contains '说明：冒烟演练：来源分支新增成功提交' "$temporary_dir/preview-output.txt"
assert_output_contains 'success.txt' "$temporary_dir/preview-output.txt"
assert_output_contains 'diff --git a/success.txt b/success.txt' "$temporary_dir/preview-output.txt"
assert_output_contains '+来源分支新增文件' "$temporary_dir/preview-output.txt"

run_readonly_command initial-status pick status --path "$target_worktree"
assert_output_contains '当前没有未完成的 Git 操作。' "$temporary_dir/initial-status-output.txt"

printf '\n应用来源分支的成功提交……\n'
apply_output="$temporary_dir/apply-output.txt"
if ! "$binary" pick apply --path "$target_worktree" --branch feature/source --commit "$source_success_hash" > "$apply_output" 2>&1; then
  cat "$apply_output" >&2
  fail '成功提交的 pick apply 返回了失败'
fi
assert_output_contains '已成功挑选提交' "$apply_output"
assert_output_omits "$temporary_dir" "$apply_output"
assert_file_content '来源分支新增文件' "$target_worktree/success.txt"
if [[ "$(git -C "$target_worktree" show -s --format=%s HEAD)" != '冒烟演练：来源分支新增成功提交' ]]; then
  fail '成功提交挑选后 HEAD 说明不正确'
fi
if [[ -n "$(git --no-optional-locks -C "$target_worktree" status --porcelain=v1 --untracked-files=all)" ]]; then
  fail '成功提交挑选后目标工作区不干净'
fi
printf '  ✓ 成功提交已应用，success.txt 内容、HEAD 和工作区状态正确\n'

printf '\n制造目标分支提交并触发真实 cherry-pick 冲突……\n'
printf '目标版本\n' > "$target_worktree/story.txt"
git -C "$target_worktree" add story.txt
git -C "$target_worktree" commit --quiet -m '冒烟演练：目标分支制造冲突'
target_conflict_head="$(git -C "$target_worktree" rev-parse HEAD)"

conflict_apply_output="$temporary_dir/conflict-apply-output.txt"
if "$binary" pick apply --path "$target_worktree" --branch feature/source --commit "$source_conflict_hash" > "$conflict_apply_output" 2>&1; then
  cat "$conflict_apply_output" >&2
  fail '冲突提交的 pick apply 意外返回成功'
else
  conflict_apply_exit=$?
fi
if [[ "$conflict_apply_exit" -eq 0 ]]; then
  fail '冲突提交的 pick apply 没有返回非零退出码'
fi
assert_output_contains 'story.txt' "$conflict_apply_output"
assert_output_contains '冲突' "$conflict_apply_output"
if [[ -z "$(git -C "$target_worktree" ls-files --unmerged -- story.txt)" ]]; then
  fail 'Git 索引没有留下 story.txt 的未合并条目'
fi
if [[ "$(git -C "$target_worktree" rev-parse HEAD)" != "$target_conflict_head" ]]; then
  fail '冲突挑选改变了目标分支 HEAD'
fi
printf '  ✓ 冲突文件 story.txt 被 Git 留在未合并状态，CLI 返回非零\n'

printf '\n查询冲突状态并确认 status 仍然只读……\n'
conflict_status_output="$temporary_dir/conflict-status-output.txt"
conflict_status_repository_before="$temporary_dir/conflict-status-repository-before"
conflict_status_repository_after="$temporary_dir/conflict-status-repository-after"
conflict_status_worktree_before="$temporary_dir/conflict-status-worktree-before"
conflict_status_worktree_after="$temporary_dir/conflict-status-worktree-after"
capture_repository_state "$conflict_status_repository_before"
capture_worktree_state "$target_worktree" "$conflict_status_worktree_before"
if "$binary" pick status --path "$target_worktree" > "$conflict_status_output" 2>&1; then
  fail '冲突状态下的 pick status 意外返回成功'
else
  conflict_status_exit=$?
fi
if [[ "$conflict_status_exit" -eq 0 ]]; then
  fail '冲突状态下的 pick status 没有返回非零退出码'
fi
capture_repository_state "$conflict_status_repository_after"
capture_worktree_state "$target_worktree" "$conflict_status_worktree_after"
assert_state_unchanged '仓库（冲突 status）' "$conflict_status_repository_before" "$conflict_status_repository_after"
assert_state_unchanged '目标工作区（冲突 status）' "$conflict_status_worktree_before" "$conflict_status_worktree_after"
assert_output_contains '未完成' "$conflict_status_output"
assert_output_contains 'story.txt' "$conflict_status_output"
assert_output_omits "$temporary_dir" "$conflict_status_output"
printf '  ✓ 冲突 status 报告 cherry-pick 和 story.txt，且 HEAD、索引及文件未改变\n'

printf '\n手工解决冲突并继续挑选……\n'
printf '手工解决后的内容\n' > "$target_worktree/story.txt"
git -C "$target_worktree" add story.txt
continue_output="$temporary_dir/continue-output.txt"
if ! "$binary" pick continue --path "$target_worktree" > "$continue_output" 2>&1; then
  cat "$continue_output" >&2
  fail '冲突解决后的 pick continue 失败'
fi
assert_output_contains '已继续并完成挑选提交' "$continue_output"
assert_file_content '手工解决后的内容' "$target_worktree/story.txt"
if [[ -n "$(git --no-optional-locks -C "$target_worktree" status --porcelain=v1 --untracked-files=all)" ]]; then
  fail 'pick continue 完成后目标工作区不干净'
fi
if [[ -n "$(git -C "$target_worktree" ls-files --unmerged)" ]]; then
  fail 'pick continue 完成后索引仍有未合并条目'
fi
printf '  ✓ 手工解决内容已提交，目标工作区恢复干净状态\n'

printf '\n再次触发冲突并放弃 cherry-pick……\n'
git -C "$target_worktree" reset --hard --quiet "$target_conflict_head"
if "$binary" pick apply --path "$target_worktree" --branch feature/source --commit "$source_conflict_hash" > "$temporary_dir/abort-conflict-output.txt" 2>&1; then
  cat "$temporary_dir/abort-conflict-output.txt" >&2
  fail 'abort 场景的冲突 apply 意外返回成功'
fi
abort_output="$temporary_dir/abort-output.txt"
if ! "$binary" pick abort --path "$target_worktree" > "$abort_output" 2>&1; then
  cat "$abort_output" >&2
  fail 'pick abort 失败'
fi
assert_output_contains '已放弃本次 cherry-pick' "$abort_output"
assert_output_omits "$temporary_dir" "$abort_output"
if [[ "$(git -C "$target_worktree" rev-parse HEAD)" != "$target_conflict_head" ]]; then
  fail 'pick abort 后 HEAD 没有恢复到冲突前提交'
fi
assert_file_content '目标版本' "$target_worktree/story.txt"
if [[ -n "$(git --no-optional-locks -C "$target_worktree" status --porcelain=v1 --untracked-files=all)" ]]; then
  fail 'pick abort 后目标工作区不干净'
fi
if [[ -n "$(git -C "$target_worktree" ls-files --unmerged)" ]]; then
  fail 'pick abort 后索引仍有未合并条目'
fi
printf '  ✓ abort 恢复了冲突前 HEAD、目标文件和干净索引\n'

printf '\nCherry-pick 预览与冲突恢复冒烟测试通过。\n'
printf '已覆盖 branches、commits、preview、只读 status、成功 apply、冲突 status、continue 和 abort。\n'
