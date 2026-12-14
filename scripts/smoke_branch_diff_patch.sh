#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-branch-diff-patch.XXXXXX")"
bare_repo="$temporary_dir/origin.git"
fixture_repo="$temporary_dir/fixture repo"
binary="$temporary_dir/branch-diff"
patch_file="$temporary_dir/branch.patch"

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
  printf 'Branch diff smoke test failed: %s\n' "$*" >&2
  exit 1
}

assert_output_matches() {
  local pattern="$1"
  local output_file="$2"
  if ! grep -Eiq -- "$pattern" "$output_file"; then
    printf 'Expected output matching /%s/:\n' "$pattern" >&2
    cat "$output_file" >&2
    exit 1
  fi
}

assert_output_omits() {
  local unexpected="$1"
  local output_file="$2"
  if grep -Fq -- "$unexpected" "$output_file"; then
    printf 'Output unexpectedly contains sensitive fixture data: %s\n' "$unexpected" >&2
    cat "$output_file" >&2
    exit 1
  fi
}

assert_patch_contains() {
  local expected="$1"
  if ! grep -Fq -- "$expected" "$patch_file"; then
    printf 'Patch is missing expected content: %s\n' "$expected" >&2
    cat "$patch_file" >&2
    exit 1
  fi
}

capture_repository_state() {
  local destination="$1"
  mkdir -p "$destination"
  git -C "$fixture_repo" symbolic-ref --quiet HEAD > "$destination/current-ref"
  git -C "$fixture_repo" rev-parse HEAD > "$destination/head"
  git -C "$fixture_repo" status --porcelain=v2 --untracked-files=all > "$destination/status"
  git -C "$fixture_repo" for-each-ref --sort=refname \
    --format='%(refname) %(objectname)' refs > "$destination/refs"
  git -C "$fixture_repo" diff --cached --binary --no-ext-diff -- > "$destination/staged.diff"
  git -C "$fixture_repo" diff --binary --no-ext-diff -- > "$destination/unstaged.diff"
  git -C "$fixture_repo" ls-files --stage > "$destination/index"
  (
    cd "$fixture_repo"
    git ls-files -z | xargs -0 -r sha256sum
  ) > "$destination/files"
}

printf 'Building branch-diff CLI...\n'
(cd "$repo_root" && go build -o "$binary" .)

git init --quiet --bare --initial-branch=base "$bare_repo"
git clone --quiet "$bare_repo" "$fixture_repo" 2>/dev/null
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null
git -C "$fixture_repo" switch --quiet --create base

printf 'base line\n' > "$fixture_repo/changed.txt"
git -C "$fixture_repo" add changed.txt
git -C "$fixture_repo" commit --quiet -m '冒烟测试基础版本'
git -C "$fixture_repo" push --quiet --set-upstream origin base

git -C "$fixture_repo" switch --quiet --create target base
printf 'target line\n' > "$fixture_repo/changed.txt"
printf 'new file line\n' > "$fixture_repo/added.txt"
git -C "$fixture_repo" add changed.txt added.txt
git -C "$fixture_repo" commit --quiet -m '冒烟测试目标分支变更'
git -C "$fixture_repo" push --quiet --set-upstream origin target
git -C "$fixture_repo" switch --quiet base

before="$temporary_dir/state-before"
after="$temporary_dir/state-after"
capture_repository_state "$before"

output_file="$temporary_dir/branch-diff.txt"
if ! "$binary" branch-diff --root "$fixture_repo" --base base --target target \
  --patch "$patch_file" > "$output_file" 2>&1; then
  cat "$output_file" >&2
  fail 'branch-diff command failed'
fi

assert_output_matches '文件变化：2 个，\+2 / -1' "$output_file"
assert_output_matches '比较范围：base\.\.\.target' "$output_file"
assert_output_matches '补丁已导出：' "$output_file"
assert_output_omits "$GIT_AUTHOR_EMAIL" "$output_file"
[[ -s "$patch_file" ]] || fail 'branch-diff did not export a patch'
assert_patch_contains 'diff --git a/changed.txt b/changed.txt'
assert_patch_contains '-base line'
assert_patch_contains '+target line'
assert_patch_contains 'diff --git a/added.txt b/added.txt'
assert_patch_contains '+new file line'
assert_output_omits "$GIT_AUTHOR_EMAIL" "$patch_file"

git -C "$fixture_repo" apply --check --binary "$patch_file" || \
  fail 'exported patch does not apply cleanly from the base branch'

empty_patch="$temporary_dir/empty.patch"
empty_output="$temporary_dir/empty.txt"
if ! "$binary" branch-diff --root "$fixture_repo" --base base --target base \
  --patch "$empty_patch" > "$empty_output" 2>&1; then
  cat "$empty_output" >&2
  fail 'branch-diff failed for identical base and target branches'
fi
[[ ! -s "$empty_patch" ]] || fail 'identical branches produced a non-empty patch'
if grep -Fq -- 'diff --git ' "$empty_output"; then
  fail 'identical branches produced diff output'
fi
assert_output_matches '两个分支之间没有差异' "$empty_output"

capture_repository_state "$after"
if ! diff -ru "$before" "$after"; then
  fail 'branch-diff changed the checked-out base workspace, HEAD, refs, index, or files'
fi
git -C "$fixture_repo" diff --quiet -- && git -C "$fixture_repo" diff --cached --quiet -- || \
  fail 'branch-diff left a non-empty working-tree diff'

printf 'Branch diff summary:\n'
cat "$output_file"
printf '\nBranch diff patch smoke test passed: patch stats and content are correct, it applies from base, and the workspace remains unchanged.\n'
