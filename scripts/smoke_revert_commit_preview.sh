#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-revert-preview.XXXXXX")"
success_repo="$temporary_dir/success fixture"
conflict_repo="$temporary_dir/conflict fixture"
binary="$temporary_dir/branchdock"

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0
export GIT_OPTIONAL_LOCKS=0
export GIT_AUTHOR_NAME='Branchdock Smoke Test'
export GIT_AUTHOR_EMAIL='branchdock-smoke@example.invalid'
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export LC_ALL=C

fail() {
  printf 'Revert commit preview smoke test failed: %s\n' "$*" >&2
  exit 1
}

assert_output_contains() {
  local expected="$1"
  local output_file="$2"
  if ! grep -Fq -- "$expected" "$output_file"; then
    printf 'Output is missing expected content: %s\n' "$expected" >&2
    cat "$output_file" >&2
    exit 1
  fi
}

assert_file_content() {
  local expected="$1"
  local file="$2"
  if [[ ! -f "$file" ]] || [[ "$(cat "$file")" != "$expected" ]]; then
    printf 'Unexpected file content: %s\n' "$file" >&2
    if [[ -f "$file" ]]; then
      cat "$file" >&2
    fi
    exit 1
  fi
}

capture_state() {
  local repository="$1"
  local destination="$2"
  local index_path
  mkdir -p "$destination"

  git -C "$repository" rev-parse HEAD > "$destination/head"
  git -C "$repository" symbolic-ref --quiet --short HEAD > "$destination/branch"
  git -C "$repository" for-each-ref --sort=refname \
    --format='%(refname) %(objectname)' refs > "$destination/refs"
  git --no-optional-locks -C "$repository" status --porcelain=v2 --untracked-files=all > "$destination/status"
  git -C "$repository" ls-files --stage > "$destination/index-entries"
  git -C "$repository" ls-files --unmerged > "$destination/unmerged"
  git -C "$repository" diff --cached --binary --full-index --no-ext-diff -- > "$destination/staged.diff"
  git -C "$repository" diff --binary --full-index --no-ext-diff -- > "$destination/unstaged.diff"

  index_path="$(git -C "$repository" rev-parse --git-path index)"
  if [[ "$index_path" != /* ]]; then
    index_path="$repository/$index_path"
  fi
  if [[ -f "$index_path" ]]; then
    sha256sum "$index_path" | cut -d ' ' -f 1 > "$destination/index.sha256"
  else
    printf 'missing\n' > "$destination/index.sha256"
  fi

  find "$repository" -path "$repository/.git" -prune -o -type f -print0 \
    | sort -z \
    | xargs -0 -r sha256sum > "$destination/files.sha256"
}

assert_state_unchanged() {
  local description="$1"
  local before="$2"
  local after="$3"
  if ! diff -ru "$before" "$after"; then
    fail "read-only command changed $description"
  fi
}

assert_state_restored() {
  local description="$1"
  local before="$2"
  local after="$3"
  if ! diff -ru --exclude=index.sha256 "$before" "$after"; then
    fail "abort did not restore $description"
  fi
}

init_fixture() {
  local repository="$1"
  mkdir -p "$repository"
  git -C "$repository" init --quiet --initial-branch=main
  git -C "$repository" config user.name "$GIT_AUTHOR_NAME"
  git -C "$repository" config user.email "$GIT_AUTHOR_EMAIL"
  printf 'before\nbase line\nafter\n' > "$repository/story.txt"
  git -C "$repository" add story.txt
  git -C "$repository" commit --quiet -m 'Smoke fixture base'
}

if ! command -v git >/dev/null 2>&1; then
  fail 'git was not found'
fi
if ! command -v go >/dev/null 2>&1; then
  fail 'go was not found'
fi
if ! command -v sha256sum >/dev/null 2>&1; then
  fail 'sha256sum was not found'
fi

printf 'Building Branchdock...\n'
(cd "$repo_root" && go build -o "$binary" .)

printf 'Preparing a clean commit whose reverse patch is previewed...\n'
init_fixture "$success_repo"
printf 'before\ntarget line\nafter\n' > "$success_repo/story.txt"
printf 'added by target commit\n' > "$success_repo/target-only.txt"
git -C "$success_repo" add story.txt target-only.txt
git -C "$success_repo" commit --quiet -m 'Smoke fixture target change'
target_commit="$(git -C "$success_repo" rev-parse HEAD)"

preview_before="$temporary_dir/preview-before"
preview_after="$temporary_dir/preview-after"
preview_output="$temporary_dir/preview-output.txt"
capture_state "$success_repo" "$preview_before"
if ! "$binary" revert preview --path "$success_repo" --commit "$target_commit" > "$preview_output" 2>&1; then
  cat "$preview_output" >&2
  fail 'revert preview failed'
fi
capture_state "$success_repo" "$preview_after"
assert_state_unchanged 'the repository' "$preview_before" "$preview_after"
assert_output_contains "$target_commit" "$preview_output"
assert_output_contains 'story.txt' "$preview_output"
assert_output_contains 'target-only.txt' "$preview_output"
assert_output_contains '-target line' "$preview_output"
assert_output_contains '+base line' "$preview_output"
printf '  ✓ preview shows the reverse patch without changing refs, index, or files\n'

printf 'Applying the confirmed revert...\n'
apply_output="$temporary_dir/apply-output.txt"
if ! "$binary" revert apply --path "$success_repo" --commit "$target_commit" --yes > "$apply_output" 2>&1; then
  cat "$apply_output" >&2
  fail 'revert apply failed'
fi
revert_commit="$(git -C "$success_repo" rev-parse HEAD)"
if [[ "$revert_commit" == "$target_commit" ]]; then
  fail 'revert apply did not create a new commit'
fi
if [[ "$(git -C "$success_repo" rev-parse "$revert_commit^1")" != "$target_commit" ]]; then
  fail 'revert commit does not directly follow the reverted commit'
fi
if [[ "$(git -C "$success_repo" show -s --format=%s HEAD)" != 'Revert "Smoke fixture target change"' ]]; then
  fail 'revert commit has an unexpected subject'
fi
assert_file_content $'before\nbase line\nafter' "$success_repo/story.txt"
if [[ -e "$success_repo/target-only.txt" ]]; then
  fail 'revert did not remove the file added by the target commit'
fi
if [[ -n "$(git --no-optional-locks -C "$success_repo" status --porcelain=v1 --untracked-files=all)" ]]; then
  fail 'revert commit left the worktree dirty'
fi
printf '  ✓ revert commit records the reverse history and restores file contents\n'

printf 'Preparing a real revert conflict and checking abort recovery...\n'
init_fixture "$conflict_repo"
printf 'before\ntarget line\nafter\n' > "$conflict_repo/story.txt"
git -C "$conflict_repo" add story.txt
git -C "$conflict_repo" commit --quiet -m 'Smoke fixture conflicting target change'
conflicting_commit="$(git -C "$conflict_repo" rev-parse HEAD)"
printf 'before\nlater line\nafter\n' > "$conflict_repo/story.txt"
git -C "$conflict_repo" add story.txt
git -C "$conflict_repo" commit --quiet -m 'Smoke fixture later conflicting change'
pre_conflict_head="$(git -C "$conflict_repo" rev-parse HEAD)"
capture_state "$conflict_repo" "$temporary_dir/conflict-before"

conflict_output="$temporary_dir/conflict-output.txt"
if "$binary" revert apply --path "$conflict_repo" --commit "$conflicting_commit" --yes > "$conflict_output" 2>&1; then
  cat "$conflict_output" >&2
  fail 'conflicting revert apply unexpectedly succeeded'
fi
assert_output_contains 'story.txt' "$conflict_output"
if [[ -z "$(git -C "$conflict_repo" ls-files --unmerged -- story.txt)" ]]; then
  fail 'Git did not leave the conflicting file unmerged'
fi
if [[ "$(git -C "$conflict_repo" rev-parse HEAD)" != "$pre_conflict_head" ]]; then
  fail 'conflicting revert changed HEAD before completion'
fi

status_before="$temporary_dir/conflict-status-before"
status_after="$temporary_dir/conflict-status-after"
status_output="$temporary_dir/conflict-status-output.txt"
capture_state "$conflict_repo" "$status_before"
if ! "$binary" revert status --path "$conflict_repo" > "$status_output" 2>&1; then
  cat "$status_output" >&2
  fail 'revert status failed while a conflict was pending'
fi
capture_state "$conflict_repo" "$status_after"
assert_state_unchanged 'the conflict fixture during status' "$status_before" "$status_after"
assert_output_contains '未完成的 revert' "$status_output"
assert_output_contains '冲突' "$status_output"
assert_output_contains 'story.txt' "$status_output"
printf '  ✓ status identifies the pending revert conflict without changing the repository\n'

abort_output="$temporary_dir/abort-output.txt"
if ! "$binary" revert abort --path "$conflict_repo" > "$abort_output" 2>&1; then
  cat "$abort_output" >&2
  fail 'revert abort failed'
fi
capture_state "$conflict_repo" "$temporary_dir/conflict-after"
assert_state_restored 'the conflict fixture after abort' \
  "$temporary_dir/conflict-before" "$temporary_dir/conflict-after"
assert_file_content $'before\nlater line\nafter' "$conflict_repo/story.txt"
if [[ -n "$(git -C "$conflict_repo" ls-files --unmerged)" ]]; then
  fail 'revert abort left unmerged index entries'
fi
if [[ -n "$(git --no-optional-locks -C "$conflict_repo" status --porcelain=v1 --untracked-files=all)" ]]; then
  fail 'revert abort did not restore a clean worktree'
fi
post_abort_status="$temporary_dir/post-abort-status.txt"
if ! "$binary" revert status --path "$conflict_repo" > "$post_abort_status" 2>&1; then
  cat "$post_abort_status" >&2
  fail 'revert status failed after abort'
fi
assert_output_contains '没有未完成的 Git 操作' "$post_abort_status"
printf '  ✓ conflict abort restores the original HEAD, index, and worktree\n'

printf '\nRevert commit preview smoke test passed.\n'
