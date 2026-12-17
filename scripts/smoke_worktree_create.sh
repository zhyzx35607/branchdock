#!/bin/sh
set -eu

repo_root="$(CDPATH= cd "$(dirname "$0")/.." && pwd -P)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-worktree-create.XXXXXX")"
temporary_dir="$(CDPATH= cd "$temporary_dir" && pwd -P)"
fixture_repo="$temporary_dir/repo"
target_worktree="$temporary_dir/new worktree"
web_worktree="$temporary_dir/web worktree"
existing_worktree="$temporary_dir/existing worktree"
binary="$temporary_dir/branchdock"
server_log="$temporary_dir/web-server.log"
server_pid=""

cleanup() {
  exit_status=$?
  trap - 0 INT TERM
  if [ -n "$server_pid" ]; then
    if kill -0 "$server_pid" 2>/dev/null; then
      kill -TERM "$server_pid" 2>/dev/null || true
    fi
    wait "$server_pid" 2>/dev/null || true
  fi
  if [ "$exit_status" -ne 0 ] && [ -s "$server_log" ]; then
    cat "$server_log" >&2
  fi
  rm -rf "$temporary_dir"
  exit "$exit_status"
}
trap cleanup 0
trap 'exit 130' INT
trap 'exit 143' TERM

export GIT_AUTHOR_NAME="Branchdock Smoke Test"
export GIT_AUTHOR_EMAIL="branchdock-smoke@example.invalid"
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_TERMINAL_PROMPT=0

fail() {
  printf '工作区创建冒烟测试失败：%s\n' "$*" >&2
  exit 1
}

for command_name in go git python3; do
  command -v "$command_name" >/dev/null 2>&1 || fail "缺少必需命令：$command_name"
done

printf '构建 Branchdock CLI……\n'
(cd "$repo_root" && go build -o "$binary" .)

git init --quiet -b main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null
printf '基线\n' > "$fixture_repo/base.txt"
git -C "$fixture_repo" add base.txt
git -C "$fixture_repo" commit --quiet -m '冒烟测试：建立主分支基线'
git -C "$fixture_repo" switch --quiet -c feature/source
printf '指定基准分支\n' >> "$fixture_repo/base.txt"
git -C "$fixture_repo" commit --quiet -am '冒烟测试：更新指定基准'
base_head="$(git -C "$fixture_repo" rev-parse HEAD)"
git -C "$fixture_repo" branch feature/existing "$base_head"
git -C "$fixture_repo" switch --quiet main

printf '已暂存改动\n' > "$fixture_repo/staged.txt"
git -C "$fixture_repo" add staged.txt
printf '未暂存改动\n' >> "$fixture_repo/base.txt"
printf '未跟踪改动\n' > "$fixture_repo/untracked.txt"
original_branch="$(git -C "$fixture_repo" branch --show-current)"
original_head="$(git -C "$fixture_repo" rev-parse HEAD)"
original_status="$(git -C "$fixture_repo" status --porcelain=v1 --untracked-files=all)"
original_staged_diff="$(git -C "$fixture_repo" diff --cached --binary)"
original_worktree_diff="$(git -C "$fixture_repo" diff --binary)"

assert_original_worktree_unchanged() {
  [ "$(git -C "$fixture_repo" branch --show-current)" = "$original_branch" ] || fail '原工作区分支发生变化'
  [ "$(git -C "$fixture_repo" rev-parse HEAD)" = "$original_head" ] || fail '原工作区 HEAD 发生变化'
  [ "$(git -C "$fixture_repo" status --porcelain=v1 --untracked-files=all)" = "$original_status" ] || fail '原工作区文件状态发生变化'
  [ "$(git -C "$fixture_repo" diff --cached --binary)" = "$original_staged_diff" ] || fail '原工作区暂存内容发生变化'
  [ "$(git -C "$fixture_repo" diff --binary)" = "$original_worktree_diff" ] || fail '原工作区未暂存内容发生变化'
  [ "$(cat "$fixture_repo/untracked.txt")" = '未跟踪改动' ] || fail '原工作区未跟踪文件发生变化'
}

printf '实际 CLI 调用：branchdock create --repo %s --branch feature/worktree --base feature/source --path %s\n' "$fixture_repo" "$target_worktree"
output="$temporary_dir/create-output.txt"
"$binary" create --repo "$fixture_repo" --branch feature/worktree --base feature/source --path "$target_worktree" > "$output"
cat "$output"
grep -Fq -- "$target_worktree" "$output" || fail 'CLI 未显示创建路径'
grep -Fq -- '关联分支：feature/worktree' "$output" || fail 'CLI 未显示关联分支'
grep -Fq -- '切换目录：cd ' "$output" || fail 'CLI 未显示进入工作区的命令'

[ -d "$target_worktree" ] || fail '新工作区目录不存在'
[ "$(git -C "$target_worktree" branch --show-current)" = feature/worktree ] || fail '新工作区未关联目标分支'
[ "$(git -C "$target_worktree" rev-parse HEAD)" = "$base_head" ] || fail '新分支未从指定基准分支创建'
[ "$(cat "$target_worktree/base.txt")" = "$(printf '基线\n指定基准分支\n')" ] || fail '新工作区内容与指定基准不符'

assert_original_worktree_unchanged
worktree_list="$(git -C "$fixture_repo" worktree list --porcelain)"
printf '%s\n' "$worktree_list" | grep -Fqx -- "worktree $target_worktree" || fail 'Git 未登记新工作区路径'
printf '%s\n' "$worktree_list" | grep -Fqx -- 'branch refs/heads/feature/worktree' || fail 'Git 未登记新工作区分支'

printf '启动本地网页服务，使用系统分配的端口……\n'
"$binary" serve --repo "$fixture_repo" --addr 127.0.0.1:0 > "$server_log" 2>&1 &
server_pid=$!

python3 - "$server_log" "$fixture_repo" "$web_worktree" "$existing_worktree" "$base_head" <<'PY'
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from html.parser import HTMLParser
from pathlib import Path

server_log, fixture_repo, web_worktree, existing_worktree, base_head = sys.argv[1:]
temporary_dir = Path(server_log).parent
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def fail(message):
    raise SystemExit("工作区创建冒烟测试失败：" + message)


deadline = time.monotonic() + 15
while time.monotonic() < deadline:
    log = Path(server_log).read_text(encoding="utf-8")
    match = re.search(r"网页管理台已启动：(http://127\.0\.0\.1:\d+)", log)
    if match:
        base_url = match.group(1)
        break
    time.sleep(0.1)
else:
    fail("网页服务日志未及时报告实际监听端口")


def request(method, path, payload=None):
    data = None if payload is None else json.dumps(payload).encode("utf-8")
    headers = {} if data is None else {"Content-Type": "application/json"}
    http_request = urllib.request.Request(base_url + path, data=data, headers=headers, method=method)
    try:
        response = opener.open(http_request, timeout=5)
    except urllib.error.HTTPError as error:
        return error.code, error.read()
    with response:
        return response.status, response.read()


def request_json(method, path, payload=None, expected_status=200):
    status, body = request(method, path, payload)
    if status != expected_status:
        fail(method + " " + path + " 返回 HTTP " + str(status) + "：" + body.decode("utf-8", "replace"))
    try:
        return json.loads(body)
    except json.JSONDecodeError as error:
        fail(method + " " + path + " 返回无效 JSON：" + str(error))


class CreateFormParser(HTMLParser):
    def __init__(self):
        super().__init__()
        self.in_create_form = False
        self.fields = set()
        self.modes = set()
        self.has_submit = False

    def handle_starttag(self, tag, attributes):
        attributes = dict(attributes)
        if tag == "form":
            self.in_create_form = attributes.get("id") == "create-form"
        elif self.in_create_form and tag == "input":
            self.fields.add(attributes.get("name"))
            if attributes.get("name") == "mode":
                self.modes.add(attributes.get("value"))
        elif self.in_create_form and tag == "button" and attributes.get("type") == "submit":
            self.has_submit = True

    def handle_endtag(self, tag):
        if tag == "form":
            self.in_create_form = False


deadline = time.monotonic() + 15
last_error = "尚未收到响应"
while time.monotonic() < deadline:
    try:
        status, body = request("GET", "/")
        if status == 200:
            break
        last_error = "首页返回 HTTP " + str(status)
    except (OSError, urllib.error.URLError) as error:
        last_error = str(error)
    time.sleep(0.1)
else:
    fail("网页服务未能及时启动：" + last_error)

form = CreateFormParser()
form.feed(body.decode("utf-8"))
if not {"branch", "base", "path"}.issubset(form.fields) or form.modes != {"new", "existing"} or not form.has_submit:
    fail("首页缺少完整的创建工作区表单")


def git(*arguments):
    return subprocess.check_output(["git", "-C", fixture_repo, *arguments], text=True)


def assert_created_worktree(branch, worktree_path, new_branch):
    created = request_json(
        "POST",
        "/api/worktrees",
        {"branch": branch, "base": "feature/source", "path": worktree_path, "new_branch": new_branch},
        expected_status=201,
    )
    if created.get("path") != worktree_path or created.get("branch") != branch:
        fail("创建接口返回的路径或分支不符：" + repr(created))
    worktree = Path(worktree_path)
    if not worktree.is_dir():
        fail("网页创建的工作区目录不存在：" + worktree_path)
    for arguments, expected in [(("branch", "--show-current"), branch), (("rev-parse", "HEAD"), base_head)]:
        actual = subprocess.check_output(["git", "-C", worktree_path, *arguments], text=True).strip()
        if actual != expected:
            fail("网页创建的工作区分支或基准不符：" + worktree_path)
    if (worktree / "base.txt").read_text(encoding="utf-8") != "基线\n指定基准分支\n":
        fail("网页工作区内容与指定基准不符：" + worktree_path)
    overview = request_json("GET", "/api/worktrees")
    matching = [record for record in overview if record.get("path") == worktree_path]
    if len(matching) != 1 or matching[0].get("branch") != branch or matching[0].get("head") != base_head:
        fail("工作区列表未唯一返回正确的新记录：" + worktree_path)
    if matching[0].get("dirty") is not False or matching[0].get("changes") != 0:
        fail("工作区列表未将新工作区标记为干净状态：" + worktree_path)
    status = request_json("GET", "/api/worktrees/status?" + urllib.parse.urlencode({"path": worktree_path}))
    if "files" not in status or status["files"] not in (None, []):
        fail("新工作区文件状态不干净：" + worktree_path)


assert_created_worktree("feature/web-worktree", web_worktree, True)
assert_created_worktree("feature/existing", existing_worktree, False)


def assert_conflict(branch, worktree_path, new_branch, expected_messages):
    branches_before = git("for-each-ref", "--format=%(refname) %(objectname)", "refs/heads")
    worktrees_before = git("worktree", "list", "--porcelain")
    target_existed = os.path.lexists(worktree_path)
    result = request_json(
        "POST",
        "/api/worktrees",
        {"branch": branch, "base": "feature/source", "path": str(worktree_path), "new_branch": new_branch},
        expected_status=400,
    )
    error = result.get("error")
    if not isinstance(error, str) or not any(message in error for message in expected_messages):
        fail("冲突接口未返回清晰的错误说明：" + repr(result))
    if git("for-each-ref", "--format=%(refname) %(objectname)", "refs/heads") != branches_before:
        fail("冲突请求修改了 Git 分支引用")
    if git("worktree", "list", "--porcelain") != worktrees_before:
        fail("冲突请求修改了 Git 工作区登记")
    if not target_existed and os.path.lexists(worktree_path):
        fail("冲突请求意外留下目标路径：" + str(worktree_path))


assert_conflict("feature/web-worktree", temporary_dir / "duplicate worktree", True, ("already exists", "已存在"))
assert_conflict(
    "feature/existing",
    temporary_dir / "checked out worktree",
    False,
    ("already checked out", "already used by worktree", "检出", "占用"),
)
occupied_path = temporary_dir / "occupied directory"
occupied_path.mkdir()
sentinel = occupied_path / "keep.txt"
sentinel.write_text("不得覆盖\n", encoding="utf-8")
assert_conflict("feature/directory-conflict", occupied_path, True, ("目录已存在",))
if not occupied_path.is_dir() or sorted(entry.name for entry in occupied_path.iterdir()) != ["keep.txt"]:
    fail("目录冲突请求修改了已有目录")
if sentinel.read_text(encoding="utf-8") != "不得覆盖\n":
    fail("目录冲突请求覆盖了原有文件")
print("HTTP 创建、已有分支复用、列表读取、干净状态及冲突保护验证通过。")
PY

if ! kill -0 "$server_pid" 2>/dev/null; then
  fail '网页服务在 API 验证后提前退出'
fi

assert_original_worktree_unchanged

printf '通过：CLI 与真实 HTTP 接口均已创建工作区；路径、分支和指定基准正确，列表与冲突保护通过，原工作区分支、HEAD 和暂存/未暂存/未跟踪改动保持不变。\n'
