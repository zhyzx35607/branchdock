#!/bin/sh
set -eu

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-branch-compare.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
binary="$temporary_dir/branchdock"
patch_file="$temporary_dir/feature.patch"
markdown_file="$temporary_dir/feature.md"

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

export GIT_AUTHOR_NAME='Branchdock Smoke Test'
export GIT_AUTHOR_EMAIL='branchdock-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export GIT_OPTIONAL_LOCKS=0
export LC_ALL=C

fail() {
  printf 'Branch compare smoke test failed: %s\n' "$*" >&2
  exit 1
}

assert_contains() (
  expected="$1"
  file="$2"
  if ! grep -Fq -- "$expected" "$file"; then
    printf 'Expected content was missing: %s\n' "$expected" >&2
    cat "$file" >&2
    exit 1
  fi
)

capture_repository_state() (
  destination="$1"
  mkdir -p "$destination"
  git -C "$fixture_repo" symbolic-ref --quiet HEAD > "$destination/current-ref"
  git -C "$fixture_repo" rev-parse HEAD > "$destination/head"
  git -C "$fixture_repo" status --porcelain=v2 --untracked-files=all > "$destination/status"
  git -C "$fixture_repo" for-each-ref --sort=refname \
    --format='%(refname) %(objectname)' refs > "$destination/refs"
  git -C "$fixture_repo" diff --cached --binary --no-ext-diff -- > "$destination/staged.diff"
  git -C "$fixture_repo" diff --binary --no-ext-diff -- > "$destination/unstaged.diff"
  index_path="$(git -C "$fixture_repo" rev-parse --git-path index)"
  case "$index_path" in
  /*) ;;
  *)
    index_path="$fixture_repo/$index_path"
    ;;
  esac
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
)

printf 'Building branchdock CLI...\n'
(cd "$repo_root" && go build -o "$binary" ./cmd/branchdock)

mkdir -p "$fixture_repo"
git -C "$fixture_repo" init --quiet --initial-branch=main
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null

printf 'base shared line\n' > "$fixture_repo/shared.txt"
printf 'remove this file\n' > "$fixture_repo/obsolete.txt"
git -C "$fixture_repo" add shared.txt obsolete.txt
git -C "$fixture_repo" commit --quiet -m '基线：建立共同祖先'
merge_base="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" switch --quiet --create feature
printf 'feature shared line\n' > "$fixture_repo/shared.txt"
git -C "$fixture_repo" add shared.txt
git -C "$fixture_repo" commit --quiet -m '功能：更新共享文件'
feature_update_hash="$(git -C "$fixture_repo" rev-parse HEAD)"
printf 'feature line one\nfeature line two\n' > "$fixture_repo/added.txt"
git -C "$fixture_repo" add added.txt
git -C "$fixture_repo" commit --quiet -m '功能：新增文件'
feature_add_hash="$(git -C "$fixture_repo" rev-parse HEAD)"
git -C "$fixture_repo" rm --quiet obsolete.txt
git -C "$fixture_repo" commit --quiet -m '功能：删除过期文件'
feature_delete_hash="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" switch --quiet main
printf 'main-only base update\n' > "$fixture_repo/base-only.txt"
git -C "$fixture_repo" add base-only.txt
git -C "$fixture_repo" commit --quiet -m '主线：独立基线更新'
main_update_hash="$(git -C "$fixture_repo" rev-parse HEAD)"

before="$temporary_dir/state-before"
after="$temporary_dir/state-after"
capture_repository_state "$before"

output_file="$temporary_dir/branch-compare.txt"
if ! "$binary" branch-diff --repo "$fixture_repo" --base main --compare feature \
  --file shared.txt --patch "$patch_file" > "$output_file" 2>&1; then
  cat "$output_file" >&2
  fail 'branch-diff command failed'
fi
printf 'Real CLI command: branch-diff --repo "%s" --base main --compare feature --file shared.txt --patch "%s"\n' \
  "$fixture_repo" "$patch_file"
cat "$output_file"

assert_contains "合并基点：$merge_base" "$output_file"
assert_contains '提交数：3' "$output_file"
assert_contains '功能：更新共享文件' "$output_file"
assert_contains '功能：新增文件' "$output_file"
assert_contains '功能：删除过期文件' "$output_file"
assert_contains '主线：独立基线更新' "$output_file"
assert_contains '文件变化：3 个，+3 / -2' "$output_file"
assert_contains '[修改] shared.txt（+1 / -1）' "$output_file"
assert_contains '[新增] added.txt（+2 / -0）' "$output_file"
assert_contains '[删除] obsolete.txt（+0 / -1）' "$output_file"
assert_contains '文件差异：shared.txt' "$output_file"
assert_contains '+feature shared line' "$output_file"
assert_contains '-base shared line' "$output_file"
assert_contains '冲突状态：无冲突' "$output_file"

[ -s "$patch_file" ] || fail 'branch-diff did not export a patch'
assert_contains 'diff --git a/shared.txt b/shared.txt' "$patch_file"
assert_contains '-base shared line' "$patch_file"
assert_contains '+feature shared line' "$patch_file"
assert_contains 'diff --git a/added.txt b/added.txt' "$patch_file"
assert_contains '+feature line one' "$patch_file"
assert_contains 'diff --git a/obsolete.txt b/obsolete.txt' "$patch_file"
assert_contains '-remove this file' "$patch_file"

"$binary" branch-diff --repo "$fixture_repo" --base main --compare feature \
  --format markdown --output "$markdown_file"
[ -s "$markdown_file" ] || fail 'branch-diff did not export a Markdown report'
assert_contains '# 分支差异报告' "$markdown_file"
assert_contains '基准分支：`main`' "$markdown_file"
assert_contains '目标分支：`feature`' "$markdown_file"
assert_contains '提交数：基准侧 1，目标侧 3' "$markdown_file"
assert_contains '文件数：3；新增 3 行，删除 2 行' "$markdown_file"
assert_contains "$merge_base" "$markdown_file"
assert_contains '主线：独立基线更新' "$markdown_file"
assert_contains '功能：更新共享文件' "$markdown_file"
assert_contains '功能：新增文件' "$markdown_file"
assert_contains '功能：删除过期文件' "$markdown_file"
assert_contains 'shared.txt' "$markdown_file"
assert_contains 'added.txt' "$markdown_file"
assert_contains 'obsolete.txt' "$markdown_file"
assert_contains '+feature shared line' "$markdown_file"
assert_contains '-base shared line' "$markdown_file"

range_file="$temporary_dir/branch-commit-range.json"
if ! "$binary" branch-commit-range --repo "$fixture_repo" --base main --target feature \
  --json > "$range_file"; then
  cat "$range_file" >&2
  fail 'branch-commit-range command failed'
fi
python3 - "$range_file" "$feature_delete_hash" "$feature_add_hash" "$feature_update_hash" "$main_update_hash" <<'PY'
import json
import sys

path, feature_delete_hash, feature_add_hash, feature_update_hash, main_update_hash = sys.argv[1:]
with open(path, encoding="utf-8") as source:
    result = json.load(source)

if result.get("base") != "main" or result.get("target") != "feature":
    raise SystemExit(f"分支范围错误：base={result.get('base')!r}, target={result.get('target')!r}")
for key, expected in (("ahead", 3), ("behind", 1)):
    if result.get(key) != expected:
        raise SystemExit(f"{key}={result.get(key)!r}，期望 {expected}")

expected_ahead = [
    (feature_delete_hash, "功能：删除过期文件"),
    (feature_add_hash, "功能：新增文件"),
    (feature_update_hash, "功能：更新共享文件"),
]
expected_behind = [(main_update_hash, "主线：独立基线更新")]
for key, expected in (("ahead_commits", expected_ahead), ("behind_commits", expected_behind)):
    commits = result.get(key)
    actual = [(commit.get("hash"), commit.get("subject")) for commit in commits or []]
    if actual != expected:
        raise SystemExit(f"{key}={actual!r}，期望 {expected!r}")
PY

capture_repository_state "$after"
if ! diff -ru "$before" "$after"; then
  fail 'branch comparison changed the checked-out branch, refs, index, or worktree snapshot'
fi

printf 'Branch compare smoke test passed: unique commits, ahead/behind, file stats, patch, Markdown export, and repository immutability verified.\n'
