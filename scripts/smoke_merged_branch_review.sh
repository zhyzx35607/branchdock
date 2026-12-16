#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-merged-branch-review.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
binary="$temporary_dir/branchdock"
server_pid=""

cleanup() {
  if [[ -n "$server_pid" ]]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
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
export LC_ALL=C

fail() {
  printf '合并分支审查冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

assert_output_contains() {
  local expected="$1"
  local output_file="$2"
  if ! grep -Fq -- "$expected" "$output_file"; then
    printf '缺少预期输出：%s\n' "$expected" >&2
    cat "$output_file" >&2
    exit 1
  fi
}

assert_refs_unchanged() {
  local stage="$1"
  local current_refs="$temporary_dir/refs-$stage"
  git -C "$fixture_repo" for-each-ref --sort=refname \
    --format='%(refname) %(objectname)' refs/heads > "$current_refs"
  if ! diff -u "$before_refs" "$current_refs"; then
    fail "$stage 预览改变了本地分支引用"
  fi
}

for command_name in go git curl python3; do
  command -v "$command_name" >/dev/null 2>&1 || fail "缺少必需命令：$command_name"
done

printf '构建 Branchdock CLI……\n'
(cd "$repo_root" && go build -o "$binary" .)

mkdir -p "$fixture_repo"
git init --quiet --initial-branch=main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null

printf '基线内容\n' > "$fixture_repo/README.md"
git -C "$fixture_repo" add README.md
git -C "$fixture_repo" commit --quiet -m '冒烟测试：基础提交'
base_commit="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" switch --quiet --create feature/review
printf '已合并功能分支\n' > "$fixture_repo/review.txt"
git -C "$fixture_repo" add review.txt
git -C "$fixture_repo" commit --quiet -m '冒烟测试：已合并功能分支'
git -C "$fixture_repo" switch --quiet main
git -C "$fixture_repo" merge --quiet --no-ff feature/review -m '冒烟测试：合并功能分支'

git -C "$fixture_repo" switch --quiet --create feature/current "$base_commit"
printf '当前分支内容\n' > "$fixture_repo/current.txt"
git -C "$fixture_repo" add current.txt
git -C "$fixture_repo" commit --quiet -m '冒烟测试：当前分支提交'
git -C "$fixture_repo" switch --quiet main
git -C "$fixture_repo" merge --quiet --no-ff feature/current -m '冒烟测试：合并当前分支'
git -C "$fixture_repo" branch develop main
git -C "$fixture_repo" branch stable main
git -C "$fixture_repo" update-ref refs/remotes/origin/stable "$(git -C "$fixture_repo" rev-parse main)"
git -C "$fixture_repo" symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/stable
git -C "$fixture_repo" switch --quiet feature/current

before_refs="$temporary_dir/refs-before"
git -C "$fixture_repo" for-each-ref --sort=refname \
  --format='%(refname) %(objectname)' refs/heads > "$before_refs"

list_output="$temporary_dir/cli-review.txt"
printf '运行真实 CLI 合并分支预览……\n'
if ! "$binary" branch-cleanup list --repo "$fixture_repo" --target main > "$list_output" 2>&1; then
  cat "$list_output" >&2
  fail 'branch-cleanup list 执行失败'
fi
assert_output_contains '目标分支：main' "$list_output"
assert_output_contains 'feature/review' "$list_output"
assert_output_contains '可删除' "$list_output"
assert_output_contains 'feature/current' "$list_output"
assert_output_contains '跳过：当前分支已设置为跳过' "$list_output"
assert_output_contains 'develop' "$list_output"
assert_output_contains '跳过：受保护分支已设置为跳过' "$list_output"
assert_output_contains 'stable' "$list_output"
assert_output_contains 'main' "$list_output"
assert_output_contains '跳过：不能删除所选目标分支' "$list_output"
assert_refs_unchanged 'CLI'
printf 'CLI 预览结果：\n'
cat "$list_output"

preview_output="$temporary_dir/cli-selected-preview.txt"
printf '\n运行真实 CLI 指定分支只读预览……\n'
if ! "$binary" branch-cleanup preview --repo "$fixture_repo" --target main \
  --branch feature/review --branch feature/current --branch stable > "$preview_output" 2>&1; then
  cat "$preview_output" >&2
  fail 'branch-cleanup preview 执行失败'
fi
assert_output_contains 'feature/review' "$preview_output"
assert_output_contains 'feature/current' "$preview_output"
assert_output_contains 'stable' "$preview_output"
assert_output_contains '只读预览：未修改任何分支。' "$preview_output"
assert_refs_unchanged 'CLI 指定分支'
printf 'CLI 指定分支预览结果：\n'
cat "$preview_output"

server_port="$(python3 -c 'import socket; sock = socket.socket(); sock.bind(("127.0.0.1", 0)); print(sock.getsockname()[1]); sock.close()')"
server_address="127.0.0.1:$server_port"
server_log="$temporary_dir/web-server.log"
"$binary" web --root "$fixture_repo" --addr "$server_address" > "$server_log" 2>&1 &
server_pid=$!

page_output="$temporary_dir/web-page.html"
page_url="http://$server_address/"
api_output="$temporary_dir/http-review.json"
api_url="http://$server_address/api/branches/merged"
printf '\n打开网页并查询真实合并分支只读预览……\n'
api_ready=0
for attempt in {1..100}; do
  if ! kill -0 "$server_pid" 2>/dev/null; then
    cat "$server_log" >&2
    fail '网页服务提前退出'
  fi
  if curl --fail --silent "$page_url" > "$page_output" && curl --fail --silent --get \
    --data-urlencode 'target=main' \
    --data-urlencode 'skip_current=true' \
    --data-urlencode 'skip_protected=true' \
    "$api_url" > "$api_output"; then
    api_ready=1
    break
  fi
  sleep 0.1
done
if [[ "$api_ready" -ne 1 ]]; then
  cat "$server_log" >&2
  fail '网页首页或合并分支预览 API 未能及时响应'
fi
assert_output_contains '已合并分支清理' "$page_output"
assert_output_contains '默认分支' "$page_output"
assert_output_contains '删除此分支' "$page_output"

python3 - "$api_output" <<'PY'
import json
import sys

with open(sys.argv[1], encoding="utf-8") as response_file:
    branches = json.load(response_file)

if not isinstance(branches, list):
    raise SystemExit("合并分支 API 响应不是 JSON 数组")

by_name = {branch.get("name"): branch for branch in branches}

expectations = {
    "feature/review": {"merged": True, "current": False, "protected": False, "can_delete": True},
    "feature/current": {"merged": True, "current": True, "protected": False, "can_delete": False},
    "develop": {"merged": True, "current": False, "protected": True, "can_delete": False},
    "stable": {"merged": True, "current": False, "default": True, "protected": True, "can_delete": False},
    "main": {"merged": True, "current": False, "protected": True, "can_delete": False},
}

for name, expected in expectations.items():
    branch = by_name.get(name)
    if branch is None:
        raise SystemExit(f"合并分支 API 响应缺少 {name}")
    for field, value in expected.items():
        if branch.get(field) is not value:
            raise SystemExit(
                f"{name}.{field} = {branch.get(field)!r}，预期 {value!r}"
            )

print("✓ API 正确标记了可删除、当前、受保护和目标分支。")
PY
assert_refs_unchanged 'HTTP API'

printf '\n✓ 合并分支审查冒烟测试通过：CLI 与 HTTP 预览均无副作用，候选、当前及受保护分支状态正确。\n'
