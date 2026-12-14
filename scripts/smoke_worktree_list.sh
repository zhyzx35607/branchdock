#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-worktree-list.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
linked_worktree="$temporary_dir/linked worktree"
binary="$temporary_dir/branchdock"
output="$temporary_dir/worktree-list-output.txt"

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

fail() {
  printf 'Worktree list smoke test failed: %s\n' "$*" >&2
  exit 1
}

assert_row_contains() {
  local path="$1"
  shift
  local row
  row="$(grep -F -- "$path" "$output" || true)"
  [[ -n "$row" ]] || fail "output omitted worktree path: $path"
  for expected in "$@"; do
    [[ "$row" == *"$expected"* ]] || fail "row for '$path' omitted '$expected': $row"
  done
}

printf 'Building branchdock CLI...\n'
(cd "$repo_root" && go build -o "$binary" ./cmd/branchdock)

git init --quiet --initial-branch=main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null
printf 'baseline\n' > "$fixture_repo/base.txt"
git -C "$fixture_repo" add base.txt
git -C "$fixture_repo" commit --quiet -m '创建工作区列表冒烟测试仓库'
git -C "$fixture_repo" worktree add --quiet -b feature/smoke "$linked_worktree"
printf 'untracked change\n' > "$linked_worktree/untracked.txt"

if ! "$binary" worktree list --root "$linked_worktree" > "$output" 2>&1; then
  cat "$output" >&2
  fail 'CLI invocation failed'
fi
cat "$output"

grep -Fq -- '标记' "$output" || fail 'output omitted the worktree table header'
assert_row_contains "$fixture_repo" '主工作区' 'main' '无'
assert_row_contains "$linked_worktree" '当前工作区' 'feature/smoke' '有'

printf 'Passed: worktree list displays main/current markers, branches, dirty status, and paths.\n'
