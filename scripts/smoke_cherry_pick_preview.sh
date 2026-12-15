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
web_success_worktree="$temporary_dir/web success worktree"
web_conflict_worktree="$temporary_dir/web conflict worktree"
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
    print_redacted_file "$output_file" >&2
    exit 1
  fi
}

assert_output_omits() {
  local unexpected="$1"
  local output_file="$2"
  if grep -Fq -- "$unexpected" "$output_file"; then
    printf '输出包含临时路径，已隐藏详情。\n' >&2
    exit 1
  fi
}

print_redacted_file() {
  local file="$1"
  python3 - "$temporary_dir" "$file" <<'PY'
import pathlib
import sys

temporary, filename = sys.argv[1:]
contents = pathlib.Path(filename).read_bytes()
sys.stdout.buffer.write(contents.replace(temporary.encode(), b"[temporary path]"))
PY
}

assert_file_content() {
  local expected="$1"
  local file="$2"
  if [[ ! -f "$file" ]] || [[ "$(cat "$file")" != "$expected" ]]; then
    printf '文件内容不符合预期：%s\n' "${file#"$temporary_dir"/}" >&2
    if [[ -f "$file" ]]; then
      printf '实际内容：\n'
      print_redacted_file "$file" >&2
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
    print_redacted_file "$differences" >&2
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
    print_redacted_file "$output_file" >&2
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
printf '目标工作区：feature/target\n'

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
  print_redacted_file "$apply_output" >&2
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
  print_redacted_file "$conflict_apply_output" >&2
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
  print_redacted_file "$continue_output" >&2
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
  print_redacted_file "$abort_output" >&2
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

printf '\n准备网页成功挑选与冲突放弃的独立工作区……\n'
git -C "$fixture_repo" worktree add --quiet --detach "$web_success_worktree" "$base_commit"
git -C "$web_success_worktree" switch --quiet --create web/success-target
git -C "$fixture_repo" worktree add --quiet --detach "$web_conflict_worktree" "$base_commit"
git -C "$web_conflict_worktree" switch --quiet --create web/conflict-target
printf '网页目标版本\n' > "$web_conflict_worktree/story.txt"
git -C "$web_conflict_worktree" add story.txt
git -C "$web_conflict_worktree" commit --quiet -m '冒烟演练：网页目标分支制造冲突'

printf '\n启动网页服务并运行 Playwright cherry-pick 流程……\n'
python3 - "$repo_root" "$temporary_dir" "$fixture_repo" "$binary" \
  "$web_success_worktree" "$web_conflict_worktree" "$base_commit" \
  "$source_success_hash" "$source_conflict_hash" <<'PY'
from __future__ import annotations

import hashlib
import os
import socket
import stat
import subprocess
import sys
import time
from pathlib import Path
from urllib.error import URLError
from urllib.request import urlopen


root = Path(sys.argv[1]).resolve()
temporary = Path(sys.argv[2]).resolve()
repository = Path(sys.argv[3]).resolve()
binary = Path(sys.argv[4]).resolve()
success_worktree = Path(sys.argv[5]).resolve()
conflict_worktree = Path(sys.argv[6]).resolve()
base_commit, source_success_hash, source_conflict_hash = sys.argv[7:10]
artifacts = root / "artifacts" / "cherry-pick-preview"
artifacts.mkdir(parents=True, exist_ok=True)
server_log_path = temporary / "web-server.log"
server = None
browser = None
console_errors: list[str] = []
page_errors: list[str] = []
server_errors: list[int] = []
pick_responses = []
conflict_responses = []


def run(arguments: list[str | Path], *, check: bool = True, timeout: float = 30) -> subprocess.CompletedProcess[bytes]:
    result = subprocess.run(
        [str(argument) for argument in arguments],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
        timeout=timeout,
        env=os.environ.copy(),
    )
    if check and result.returncode:
        raise RuntimeError("Git 命令执行失败；输出已隐藏，避免泄露临时路径。")
    return result


def git(worktree: Path, *arguments: str, check: bool = True) -> bytes:
    return run(["git", "--no-optional-locks", "-C", worktree, *arguments], check=check).stdout


def git_text(worktree: Path, *arguments: str) -> str:
    return git(worktree, *arguments).decode("utf-8", errors="strict").strip()


def file_tree_snapshot(worktree: Path) -> dict[str, tuple[object, ...]]:
    entries: dict[str, tuple[object, ...]] = {}
    for current, directories, filenames in os.walk(worktree, topdown=True, followlinks=False):
        current_path = Path(current)
        if current_path == worktree:
            directories[:] = [name for name in directories if name != ".git"]
            filenames[:] = [name for name in filenames if name != ".git"]
        for name in sorted(directories + filenames):
            path = current_path / name
            metadata = path.lstat()
            mode = stat.S_IMODE(metadata.st_mode)
            if stat.S_ISLNK(metadata.st_mode):
                entries[str(path.relative_to(worktree))] = ("symlink", mode, os.readlink(path))
            elif stat.S_ISREG(metadata.st_mode):
                entries[str(path.relative_to(worktree))] = ("file", mode, hashlib.sha256(path.read_bytes()).hexdigest())
            elif stat.S_ISDIR(metadata.st_mode):
                entries[str(path.relative_to(worktree))] = ("directory", mode)
            else:
                entries[str(path.relative_to(worktree))] = ("other", mode)
    return entries


def worktree_state(worktree: Path) -> dict[str, object]:
    return {
        "branch": git_text(worktree, "branch", "--show-current"),
        "head": git_text(worktree, "rev-parse", "HEAD"),
        "status": git(worktree, "status", "--porcelain=v2", "-z", "--untracked-files=all"),
        "index": git(worktree, "ls-files", "--stage", "-z"),
        "unmerged": git(worktree, "ls-files", "--unmerged", "-z"),
        "staged_diff": git(worktree, "diff", "--cached", "--binary", "--no-ext-diff"),
        "unstaged_diff": git(worktree, "diff", "--binary", "--no-ext-diff"),
        "files": file_tree_snapshot(worktree),
    }


def assert_state_equal(description: str, before: dict[str, object], after: dict[str, object]) -> None:
    changed = [key for key in before if before[key] != after[key]]
    if changed:
        raise AssertionError(f"{description}未恢复：{', '.join(changed)}")


def stop_server() -> None:
    global server
    if server is None:
        return
    if server.poll() is None:
        server.terminate()
        try:
            server.wait(timeout=5)
        except subprocess.TimeoutExpired:
            server.kill()
            server.wait(timeout=5)
    server = None


def open_pick(page, branch: str):
    card = page.locator("article.worktree").filter(has_text=branch).first
    card.wait_for(state="visible", timeout=15000)
    card.get_by_role("button", name="挑选提交").click()
    page.locator("#pick-branch").wait_for(state="visible", timeout=15000)
    page.locator("#pick-branch").select_option("feature/source")


def preview_commit(page, subject: str, source_hash: str, expected_diff: str, target_branch: str) -> None:
    card = page.locator("article.pick-card").filter(has_text=subject).first
    card.wait_for(state="visible", timeout=15000)
    card.get_by_role("button", name="查看提交差异并确认").click()
    preview = page.locator("#pick-preview-output")
    preview.locator("pre").wait_for(state="visible", timeout=15000)
    preview_text = preview.inner_text()
    for expected in (
        source_hash[:12],
        subject,
        "来源分支：feature/source",
        f"目标工作区分支：{target_branch}",
        expected_diff,
    ):
        if expected not in preview_text:
            raise AssertionError("网页提交差异预览缺少预期分支、提交或文件内容。")


def redact_visible_paths(page) -> None:
    page.evaluate(
        """temporary => {
          const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
          while (walker.nextNode()) {
            walker.currentNode.nodeValue = walker.currentNode.nodeValue.replaceAll(temporary, '[临时工作区路径已隐藏]');
          }
        }""",
        str(temporary),
    )


def save_screenshot(page, name: str) -> None:
    redact_visible_paths(page)
    page.screenshot(path=str(artifacts / name), full_page=True)
    image = (artifacts / name).read_bytes()
    if str(temporary).encode() in image:
        raise AssertionError("截图数据包含临时路径。")


def run_browser_smoke() -> None:
    global browser, server
    try:
        from playwright.sync_api import Error as PlaywrightError
        from playwright.sync_api import sync_playwright
    except ImportError:
        raise RuntimeError("缺少 Playwright Python 包；网页冒烟测试未执行。") from None

    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    address = f"127.0.0.1:{port}"
    base_url = f"http://{address}"
    with server_log_path.open("wb") as server_log:
        server = subprocess.Popen(
            [str(binary), "serve", "--repo", str(repository), "--addr", address],
            stdout=subprocess.DEVNULL,
            stderr=server_log,
            env=os.environ.copy(),
        )
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            if server.poll() is not None:
                raise RuntimeError("网页服务提前退出；服务日志已隐藏。")
            try:
                with urlopen(base_url, timeout=1) as response:
                    if response.status == 200:
                        break
            except (OSError, URLError):
                time.sleep(0.2)
        else:
            raise RuntimeError("网页服务未能及时启动。")

        with sync_playwright() as playwright:
            try:
                browser = playwright.chromium.launch(headless=True)
            except PlaywrightError as error:
                if "Executable doesn't exist" in str(error):
                    raise RuntimeError("未找到已安装的 Playwright Chromium；冒烟脚本不会安装浏览器。") from None
                raise RuntimeError("Playwright Chromium 启动失败。") from None

            context = browser.new_context(viewport={"width": 1440, "height": 1100})
            try:
                page = context.new_page()
                page.on("console", lambda message: console_errors.append(message.text) if message.type == "error" else None)
                page.on("pageerror", lambda error: page_errors.append(str(error)))

                def record_response(response) -> None:
                    if response.status >= 500:
                        server_errors.append(response.status)
                    if "/api/worktrees/pick/" in response.url:
                        pick_responses.append(response)
                        if response.status == 409 and response.url.split("?", 1)[0].endswith("/api/worktrees/pick/apply"):
                            conflict_responses.append(response)

                page.on("response", record_response)
                response = page.goto(base_url, wait_until="networkidle", timeout=20000)
                if response is None or response.status != 200:
                    raise AssertionError("网页首页没有成功加载。")

                if git_text(success_worktree, "rev-parse", "HEAD") != base_commit:
                    raise AssertionError("网页成功挑选目标工作区未从基线开始。")
                source_ref_before = git_text(repository, "rev-parse", "refs/heads/feature/source")
                success_before = worktree_state(success_worktree)
                open_pick(page, "web/success-target")
                preview_commit(
                    page,
                    "冒烟演练：来源分支新增成功提交",
                    source_success_hash,
                    "+来源分支新增文件",
                    "web/success-target",
                )
                save_screenshot(page, "success-preview.png")
                page.locator('#pick-preview-output [data-pick-action="apply"]').click()
                page.wait_for_function(
                    """() => {
                      const message = document.getElementById('pick-message');
                      return message && message.textContent && !message.textContent.includes('正在应用提交');
                    }""",
                    timeout=20000,
                )
                success_after = worktree_state(success_worktree)
                if success_after["head"] == success_before["head"]:
                    raise AssertionError("网页确认后目标分支 HEAD 没有前进。")
                if success_after["branch"] != "web/success-target":
                    raise AssertionError("网页成功挑选切换了目标工作区分支。")
                if git_text(repository, "rev-parse", "refs/heads/feature/source") != source_ref_before:
                    raise AssertionError("网页成功挑选移动了来源分支引用。")
                if (success_worktree / "success.txt").read_text(encoding="utf-8").strip() != "来源分支新增文件":
                    raise AssertionError("网页成功挑选没有写入来源提交文件。")
                if success_after["status"] or success_after["unmerged"]:
                    raise AssertionError("网页成功挑选后目标工作区未恢复干净状态。")
                save_screenshot(page, "success-applied.png")
                print("  ✓ 网页预览并确认成功提交，目标 HEAD/文件已更新，来源引用未变。", flush=True)

                conflict_before = worktree_state(conflict_worktree)
                conflict_head = str(conflict_before["head"])
                source_ref_before_conflict = git_text(repository, "rev-parse", "refs/heads/feature/source")
                open_pick(page, "web/conflict-target")
                preview_commit(
                    page,
                    "冒烟演练：来源分支制造冲突",
                    source_conflict_hash,
                    "+来源版本",
                    "web/conflict-target",
                )
                save_screenshot(page, "conflict-preview.png")
                page.locator('#pick-preview-output [data-pick-action="apply"]').click()
                pick_status = page.locator("#pick-status")
                pick_status.locator('[data-pick-action="abort"]').wait_for(state="visible", timeout=20000)
                if "story.txt" not in pick_status.inner_text():
                    raise AssertionError("网页 cherry-pick 状态没有报告 story.txt 冲突。")
                if git_text(conflict_worktree, "rev-parse", "HEAD") != conflict_head:
                    raise AssertionError("网页冲突挑选改变了目标 HEAD。")
                if not git(conflict_worktree, "ls-files", "--unmerged", "--", "story.txt"):
                    raise AssertionError("网页冲突未在索引中留下 story.txt 未合并条目。")
                save_screenshot(page, "conflict-pending.png")
                page.once("dialog", lambda dialog: dialog.accept())
                page.locator('#pick-status [data-pick-action="abort"]').click()
                page.wait_for_function(
                    """() => {
                      const message = document.getElementById('pick-message');
                      return message && message.textContent.includes('已放弃本次 cherry-pick');
                    }""",
                    timeout=20000,
                )
                page.wait_for_load_state("networkidle", timeout=20000)
                conflict_after = worktree_state(conflict_worktree)
                assert_state_equal("网页冲突目标的 HEAD、索引和工作区", conflict_before, conflict_after)
                if (conflict_worktree / "story.txt").read_text(encoding="utf-8").strip() != "网页目标版本":
                    raise AssertionError("网页放弃冲突后没有恢复目标文件内容。")
                if git_text(repository, "rev-parse", "refs/heads/feature/source") != source_ref_before_conflict:
                    raise AssertionError("网页冲突放弃流程移动了来源分支引用。")
                save_screenshot(page, "conflict-aborted.png")
                print("  ✓ 网页识别 story.txt 冲突并放弃，HEAD、索引及工作区恢复。", flush=True)

                if len(conflict_responses) != 1:
                    raise AssertionError("网页冲突挑选没有且仅有一次返回 HTTP 409。")
                conflict_result = conflict_responses[0].json()
                if (
                    not conflict_result.get("pending")
                    or not conflict_result.get("conflict")
                    or "story.txt" not in conflict_result.get("conflict_files", [])
                ):
                    raise AssertionError("网页 HTTP 409 响应没有报告预期的 story.txt 冲突。")
                for response in pick_responses:
                    if str(temporary).encode() in response.body():
                        raise AssertionError("Cherry-pick API 响应包含意外的临时路径。")
                for selector in ("#pick-status", "#pick-commits", "#pick-preview-output", "#pick-message"):
                    if str(temporary) in page.locator(selector).inner_text():
                        raise AssertionError("网页 cherry-pick 结果区域包含意外的临时路径。")
            finally:
                context.close()
                browser.close()
                browser = None


try:
    run_browser_smoke()
finally:
    if browser is not None:
        browser.close()
    stop_server()

expected_conflict_error = "Failed to load resource: the server responded with a status of 409 (Conflict)"
if len(conflict_responses) == 1 and console_errors == [expected_conflict_error]:
    console_errors.clear()

if console_errors or page_errors or server_errors:
    diagnostics = [f"console.error: {message}" for message in console_errors]
    diagnostics.extend(f"pageerror: {message}" for message in page_errors)
    diagnostics.extend(f"HTTP {status}" for status in server_errors)
    for diagnostic in diagnostics:
        print(f"  诊断：{diagnostic.replace(str(temporary), '[临时工作区路径已隐藏]')}", file=sys.stderr)
    raise AssertionError(
        "网页冒烟记录到 console.error、pageerror 或 HTTP 5xx；具体诊断已省略以保护临时路径。"
    )
if server_log_path.exists() and str(temporary).encode() in server_log_path.read_bytes():
    raise AssertionError("网页服务日志包含临时路径。")
if server is not None and server.poll() is None:
    raise AssertionError("网页服务清理后仍在运行。")

print("  ✓ 页面无浏览器错误、HTTP 5xx 或临时路径泄露。", flush=True)
print(f"  ✓ 截图已保存至 artifacts/cherry-pick-preview/（{len(list(artifacts.glob('*.png')))} 张）。", flush=True)
PY

printf '\nCherry-pick 预览与冲突恢复冒烟测试通过。\n'
printf '已覆盖 CLI 只读/应用/恢复与网页预览/确认/冲突放弃流程。\n'
