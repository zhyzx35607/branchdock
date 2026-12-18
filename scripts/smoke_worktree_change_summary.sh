#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-worktree-change-summary.XXXXXX")"
fixture_repo="$temporary_dir/repository"
feature_worktree="$temporary_dir/feature-worktree"
unborn_repo="$temporary_dir/unborn-repository"
binary="$temporary_dir/branchdock"
output="$temporary_dir/worktree-list-output.txt"
unborn_output="$temporary_dir/unborn-worktree-list-output.txt"
page_output="$temporary_dir/web-page.html"
api_output="$temporary_dir/web-worktrees.json"
web_output="$temporary_dir/web-server-output.txt"
web_pid=""

stop_web() {
  if [[ -n "$web_pid" ]]; then
    kill "$web_pid" >/dev/null 2>&1 || true
    wait "$web_pid" 2>/dev/null || true
    web_pid=""
  fi
}

cleanup() {
  stop_web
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
  printf 'Worktree change summary smoke test failed: %s\n' "$*" >&2
  exit 1
}

row_for_path() {
  local path="$1"
  local row
  row="$(grep -F -- "$path" "$output" || true)"
  [[ -n "$row" ]] || fail "output omitted worktree path: $path"
  printf '%s\n' "$row"
}

assert_ready_summary() {
  local path="$1"
  local expected_dirty="$2"
  local expected_ahead="$3"
  local expected_files="$4"
  local expected_insertions="$5"
  local expected_deletions="$6"
  local row
  local -a columns

  row="$(row_for_path "$path")"
  read -r -a columns <<< "$row"
  [[ "${columns[2]:-}" == "$expected_dirty" ]] || fail "row for '$path' has dirty status '${columns[2]:-missing}', expected '$expected_dirty': $row"
  [[ "${columns[3]:-}" == "$expected_ahead" ]] || fail "row for '$path' has ahead count '${columns[3]:-missing}', expected '$expected_ahead': $row"
  [[ "${columns[4]:-}" == "$expected_files" ]] || fail "row for '$path' has changed-file count '${columns[4]:-missing}', expected '$expected_files': $row"
  [[ "${columns[5]:-}" == "$expected_insertions" ]] || fail "row for '$path' has insertion count '${columns[5]:-missing}', expected '$expected_insertions': $row"
  [[ "${columns[6]:-}" == "$expected_deletions" ]] || fail "row for '$path' has deletion count '${columns[6]:-missing}', expected '$expected_deletions': $row"
  [[ "${columns[7]:-}" == "—" ]] || fail "row for '$path' has unexpected ready-summary message '${columns[7]:-missing}': $row"
}

assert_summary_message() {
  local path="$1"
  local expected_dirty="$2"
  local expected_message="$3"
  local row
  local -a columns

  row="$(row_for_path "$path")"
  read -r -a columns <<< "$row"
  [[ "${columns[2]:-}" == "$expected_dirty" ]] || fail "row for '$path' has unexpected dirty status: $row"
  for index in 3 4 5 6; do
    [[ "${columns[$index]:-}" == "—" ]] || fail "row for '$path' has misleading count '${columns[$index]:-missing}': $row"
  done
  [[ "${columns[7]:-}" == "$expected_message" ]] || fail "row for '$path' omitted Chinese summary message '$expected_message': $row"
}

snapshot_workspaces() {
  python3 - "$fixture_repo" "$feature_worktree" "$unborn_repo" <<'PY'
import hashlib
import json
import pathlib
import sys

snapshot = {}
for root in map(pathlib.Path, sys.argv[1:]):
    for path in sorted(root.rglob("*")):
        if path.is_file():
            metadata = path.stat()
            snapshot[str(path)] = [
                hashlib.sha256(path.read_bytes()).hexdigest(),
                metadata.st_mode,
                metadata.st_mtime_ns,
            ]
print(json.dumps(snapshot, sort_keys=True))
PY
}

start_web() {
  local root="$1"
  stop_web
  web_port="$(python3 -c 'import socket; sock = socket.socket(); sock.bind(("127.0.0.1", 0)); print(sock.getsockname()[1]); sock.close()')"
  web_addr="127.0.0.1:$web_port"
  web_base="http://$web_addr"
  "$binary" web --root "$root" --addr "$web_addr" > "$web_output" 2>&1 &
  web_pid=$!
  for attempt in {1..50}; do
    if curl -fsS --max-time 1 "$web_base/" -o /dev/null 2>/dev/null; then
      return
    fi
    if ! kill -0 "$web_pid" 2>/dev/null; then
      break
    fi
    sleep 0.1
  done
  cat "$web_output" >&2
  fail 'web server did not become ready'
}

printf 'Building branchdock CLI...\n'
(cd "$repo_root" && go build -o "$binary" ./cmd/branchdock)

git init --quiet --initial-branch=main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null
printf 'baseline\n' > "$fixture_repo/staged.txt"
printf 'old\n' > "$fixture_repo/unstaged.txt"
git -C "$fixture_repo" add staged.txt unstaged.txt
git -C "$fixture_repo" commit --quiet -m '创建工作区摘要冒烟测试仓库'

git -C "$fixture_repo" worktree add --quiet -b feature/summary "$feature_worktree"
printf 'ahead\n' > "$feature_worktree/ahead.txt"
git -C "$feature_worktree" add ahead.txt
git -C "$feature_worktree" commit --quiet -m '添加已提交工作区差异'

printf 'baseline\nstaged addition\n' > "$feature_worktree/staged.txt"
git -C "$feature_worktree" add staged.txt
printf 'new\n' > "$feature_worktree/unstaged.txt"
printf 'untracked change\n' > "$feature_worktree/untracked.txt"
git init --quiet --initial-branch=main "$unborn_repo"
git -C "$fixture_repo" config diff.autoRefreshIndex true
touch -t 200001010000 "$fixture_repo/staged.txt" "$feature_worktree/ahead.txt" \
  "$fixture_repo/.git/index" "$(git -C "$feature_worktree" rev-parse --git-path index)"
snapshot_workspaces > "$temporary_dir/before.json"

if ! "$binary" worktree list --root "$fixture_repo" > "$output" 2>&1; then
  cat "$output" >&2
  fail 'CLI invocation failed'
fi
cat "$output"

grep -Fq -- '领先提交数' "$output" || fail 'output omitted the committed-change summary columns'
grep -Fq -- '摘要说明' "$output" || fail 'output omitted the summary-message column'
assert_ready_summary "$feature_worktree" 有 1 4 4 1
assert_summary_message "$fixture_repo" 无 '与目标分支一致，无提交或文件差异。'

output="$unborn_output"
if ! "$binary" worktree list --root "$unborn_repo" > "$output" 2>&1; then
  cat "$output" >&2
  fail 'CLI invocation failed for an unborn repository'
fi
cat "$output"
assert_summary_message "$unborn_repo" 无 '无法计算与目标分支的变更摘要。'

start_web "$fixture_repo"
curl -fsS "$web_base/" -o "$page_output" || fail 'GET / failed'
curl -fsS "$web_base/api/worktrees" -o "$api_output" || fail 'GET /api/worktrees failed'
python3 - "$page_output" "$api_output" "$fixture_repo" "$feature_worktree" <<'PY'
import json
import pathlib
import sys

page_path, api_path, main_path, feature_path = sys.argv[1:]
page = pathlib.Path(page_path).read_text(encoding="utf-8")
if "function worktreeChangeSummary(worktree)" not in page:
    raise SystemExit("GET / omitted the worktree change-summary renderer")
if "summaryCell.textContent = worktreeChangeSummary(worktree);" not in page:
    raise SystemExit("GET / omitted the worktree summary cell wiring")

worktrees = json.loads(pathlib.Path(api_path).read_text(encoding="utf-8"))
by_path = {worktree["path"]: worktree for worktree in worktrees}
for path in (main_path, feature_path):
    if path not in by_path:
        raise SystemExit(f"GET /api/worktrees omitted worktree path: {path}")

main = by_path[main_path]
if main["summary_status"] != "clean" or main["summary_message"] != "与目标分支一致，无提交或文件差异。":
    raise SystemExit(f"main worktree summary is not clean and explanatory: {main}")
feature = by_path[feature_path]
expected = {
    "summary_status": "ready",
    "ahead": 1,
    "behind": 0,
    "changed_files": 4,
    "insertions": 4,
    "deletions": 1,
}
for field, value in expected.items():
    if feature.get(field) != value:
        raise SystemExit(f"feature worktree {field} = {feature.get(field)!r}, expected {value!r}")
if feature.get("summary_message") != "与目标分支存在提交或文件差异。":
    raise SystemExit("feature worktree summary omitted its Chinese message")
PY

start_web "$unborn_repo"
curl -fsS "$web_base/api/worktrees" -o "$api_output" || fail 'GET /api/worktrees failed for an unborn repository'
python3 - "$api_output" "$unborn_repo" <<'PY'
import json
import pathlib
import sys

api_path, unborn_path = sys.argv[1:]
worktrees = json.loads(pathlib.Path(api_path).read_text(encoding="utf-8"))
if len(worktrees) != 1 or worktrees[0]["path"] != unborn_path:
    raise SystemExit(f"unavailable summary is not associated with the unborn worktree: {worktrees}")
worktree = worktrees[0]
if worktree["summary_status"] != "unavailable" or worktree["summary_message"] != "无法计算与目标分支的变更摘要。":
    raise SystemExit(f"unavailable summary omitted its Chinese explanation: {worktree}")
PY

stop_web
snapshot_workspaces > "$temporary_dir/after.json"
cmp -s "$temporary_dir/before.json" "$temporary_dir/after.json" || fail 'summary queries changed worktree files or Git metadata (including index contents/mtime and refs)'

printf 'Passed: CLI and web summaries cover real linked, clean, and unavailable worktrees with Chinese messages and no workspace changes.\n'
