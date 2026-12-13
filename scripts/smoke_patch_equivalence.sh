#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-patch-equivalence.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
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
  printf '冒烟测试失败：%s\n' "$*" >&2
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

assert_output_lacks() {
  local unexpected="$1"
  local output_file="$2"
  if grep -Fq -- "$unexpected" "$output_file"; then
    printf '出现了非预期输出：%s\n' "$unexpected" >&2
    cat "$output_file" >&2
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
    --format='%(refname) %(objectname)' refs/heads > "$destination/branch-refs"
}

run_comparison() {
  local source_branch="$1"
  local target_branch="$2"
  local output_file="$3"
  local before="$temporary_dir/state-before"
  local after="$temporary_dir/state-after"

  rm -rf "$before" "$after"
  capture_repository_state "$before"
  if ! "$binary" patch-equivalence --repo "$fixture_repo" \
    --source "$source_branch" --target "$target_branch" > "$output_file" 2>&1; then
    printf 'CLI 比较失败（%s → %s）：\n' "$source_branch" "$target_branch" >&2
    cat "$output_file" >&2
    exit 1
  fi
  capture_repository_state "$after"
  if ! diff -ru "$before" "$after"; then
    fail "比较 $source_branch → $target_branch 改变了 HEAD、工作区状态或本地分支引用"
  fi
}

printf '构建 Branchdock CLI……\n'
go build -o "$binary" .

mkdir -p "$fixture_repo"
git init --quiet -b source "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null

printf '基线\n' > "$fixture_repo/base.txt"
git -C "$fixture_repo" add base.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立基线'
base_commit="$(git -C "$fixture_repo" rev-parse HEAD)"

printf '独立修复一\n' > "$fixture_repo/fix-one.txt"
git -C "$fixture_repo" add fix-one.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：应用修复一'
source_fix_one="$(git -C "$fixture_repo" rev-parse HEAD)"

printf '独立修复二\n' > "$fixture_repo/fix-two.txt"
git -C "$fixture_repo" add fix-two.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：应用修复二'
source_fix_two="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" checkout --quiet -b release "$base_commit"
git -C "$fixture_repo" cherry-pick --quiet -x "$source_fix_one"
release_fix_one="$(git -C "$fixture_repo" rev-parse HEAD)"
if [[ "$source_fix_one" == "$release_fix_one" ]]; then
  fail 'cherry-pick 应产生不同的提交 hash'
fi
git -C "$fixture_repo" checkout --quiet source

printf '校验 git cherry 与 CLI 比较结果……\n'
forward_cherry="$(git -C "$fixture_repo" cherry -v release source)"
grep -Fq -- "- $source_fix_one " <<< "$forward_cherry" || \
  fail 'git cherry 未将修复一识别为已有等价补丁'
grep -Fq -- "+ $source_fix_two " <<< "$forward_cherry" || \
  fail 'git cherry 未将修复二识别为待应用补丁'

forward_output="$temporary_dir/forward.txt"
run_comparison source release "$forward_output"
assert_output_contains "[已有等价补丁] $source_fix_one " "$forward_output"
assert_output_contains "[待应用] $source_fix_two " "$forward_output"
assert_output_lacks "[待应用] $source_fix_one " "$forward_output"
assert_output_lacks "[已有等价补丁] $source_fix_two " "$forward_output"

reverse_cherry="$(git -C "$fixture_repo" cherry -v source release)"
grep -Fq -- "- $release_fix_one " <<< "$reverse_cherry" || \
  fail '反向 git cherry 未将 release 修复识别为已有等价补丁'
reverse_output="$temporary_dir/reverse.txt"
run_comparison release source "$reverse_output"
assert_output_contains "[已有等价补丁] $release_fix_one " "$reverse_output"
assert_output_lacks '[待应用]' "$reverse_output"

unchanged_output="$temporary_dir/unchanged.txt"
run_comparison source source "$unchanged_output"
assert_output_contains '没有需要分类的源分支提交。' "$unchanged_output"
assert_output_lacks '[待应用]' "$unchanged_output"
assert_output_lacks '[已有等价补丁]' "$unchanged_output"

printf '运行网页 Playwright 检查并保存脱敏截图……\n'
mkdir -p "$repo_root/artifacts"
SMOKE_BINARY="$binary" \
SMOKE_REPOSITORY="$fixture_repo" \
SMOKE_SOURCE_HASH="$source_fix_two" \
SMOKE_EQUIVALENT_HASH="$source_fix_one" \
SMOKE_SCREENSHOT="$repo_root/artifacts/patch-equivalence-smoke.png" \
python3 - <<'PY'
import os
import re
import selectors
import subprocess
import time

from playwright.sync_api import TimeoutError as PlaywrightTimeoutError
from playwright.sync_api import expect, sync_playwright


def fail(message):
    raise SystemExit(f"网页冒烟测试失败：{message}")


binary = os.environ["SMOKE_BINARY"]
repository = os.environ["SMOKE_REPOSITORY"]
source_hash = os.environ["SMOKE_SOURCE_HASH"]
equivalent_hash = os.environ["SMOKE_EQUIVALENT_HASH"]
screenshot = os.environ["SMOKE_SCREENSHOT"]
server = subprocess.Popen(
    [binary, "serve", "--repo", repository, "--addr", "127.0.0.1:0"],
    stdout=subprocess.PIPE,
    stderr=subprocess.STDOUT,
    text=True,
    bufsize=1,
    env={**os.environ, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null"},
)

try:
    selector = selectors.DefaultSelector()
    selector.register(server.stdout, selectors.EVENT_READ)
    server_url = None
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        if server.poll() is not None:
            fail("Branchdock 网页服务提前退出")
        ready = selector.select(timeout=max(0, deadline - time.monotonic()))
        if not ready:
            fail("等待 Branchdock 网页服务启动超时")
        line = server.stdout.readline()
        match = re.search(r"网页管理台已启动：(http://\S+)", line)
        if match:
            server_url = match.group(1)
            break
    if not server_url:
        fail("没有从网页服务读取到监听地址")

    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True)
        context = browser.new_context(viewport={"width": 1440, "height": 1100}, device_scale_factor=1)
        context.grant_permissions(["clipboard-read", "clipboard-write"], origin=server_url)
        page = context.new_page()
        page_errors = []
        console_errors = []
        server_errors = []
        page.on("pageerror", lambda error: page_errors.append(str(error)))
        page.on("console", lambda message: console_errors.append(message.text) if message.type == "error" else None)
        page.on("response", lambda response: server_errors.append(f"{response.status} {response.url}") if response.status >= 500 else None)
        page.goto(server_url, wait_until="domcontentloaded")
        worktrees = page.locator("#worktrees .worktree")
        expect(worktrees.first).to_be_visible(timeout=15000)
        worktrees.first.get_by_role("button", name="补丁等价比较").click()

        section = page.locator("#patch-equivalence-section")
        expect(section).to_be_visible(timeout=10000)
        source_select = section.locator('select[name="source"]')
        target_select = section.locator('select[name="target"]')
        expect(source_select).to_be_visible()
        expect(target_select).to_be_visible()
        source_select.select_option(label="source")
        target_select.select_option(label="release")

        compare_button = section.locator('#patch-equivalence-form button[type="submit"]')
        expect(compare_button).to_have_text(re.compile("比较补丁"))
        compare_button.click()
        result = section.locator("#patch-equivalence-result")
        expect(result.locator(".patch-direction")).to_contain_text("source → release", timeout=15000)
        summary = result.locator(".patch-summary").first
        expect(summary).to_be_visible(timeout=15000)
        expect(summary).to_contain_text(re.compile(r"待应用\D*1"))
        expect(summary).to_contain_text(re.compile(r"已有等价补丁\D*1"))
        expect(section).to_contain_text("待应用")
        expect(section).to_contain_text("已有等价补丁")

        pending_filter = section.locator('button[data-patch-filter="待应用"]')
        pending_filter.click()
        pending_commit = section.locator(".patch-commit")
        expect(pending_commit).to_have_count(1)
        expect(pending_commit).to_contain_text(source_hash[:7])
        expect(pending_commit).to_contain_text("独立修复二")
        pending_details = pending_commit.locator("details.patch-diff").first
        pending_details.locator("summary").click()
        expect(pending_details.locator("pre")).to_contain_text("+独立修复二")

        equivalent_filter = section.locator('button[data-patch-filter="已有等价补丁"]')
        equivalent_filter.click()
        equivalent_commit = section.locator(".patch-commit")
        expect(equivalent_commit).to_have_count(1)
        expect(equivalent_commit).to_contain_text(equivalent_hash[:7])
        expect(equivalent_commit).to_contain_text("独立修复一")
        equivalent_details = equivalent_commit.locator("details.patch-diff").first
        equivalent_details.locator("summary").click()
        expect(equivalent_details.locator("pre")).to_contain_text("+独立修复一")

        all_filter = section.locator('button[data-patch-filter="all"]')
        all_filter.click()
        expect(section.locator(".patch-commit")).to_have_count(2)
        section.locator('button[data-patch-action="copy"]').click()
        expect(section.locator("#patch-copy-message")).to_contain_text("已复制 1 个完整 Hash。")
        copied_hashes = page.evaluate("navigator.clipboard.readText()")
        if copied_hashes != source_hash:
            fail("复制操作未写入待应用提交的完整 Hash")
        for commit in section.locator(".patch-commit").all():
            commit.locator("details.patch-diff summary").click()
        section.evaluate(
            """(element, repositoryPath) => {
                const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
                let node;
                while ((node = walker.nextNode())) {
                    node.nodeValue = node.nodeValue.replaceAll(repositoryPath, "临时工作区");
                }
            }""",
            repository,
        )
        section.screenshot(path=screenshot, animations="disabled")

        worktrees.first.get_by_role("button", name="文件状态").click()
        expect(section).to_be_hidden(timeout=10000)
        expect(page.locator("#details-section")).to_be_visible(timeout=10000)
        expect(page.locator("#details")).to_contain_text("文件状态 ·", timeout=10000)
        browser.close()

        if page_errors:
            fail("页面 JavaScript 报错：" + "; ".join(page_errors))
        if console_errors:
            fail("浏览器控制台错误：" + "; ".join(console_errors))
        if server_errors:
            fail("网页请求返回 5xx：" + "; ".join(server_errors))
except PlaywrightTimeoutError as error:
    fail(f"浏览器断言超时：{error}")
finally:
    server.terminate()
    try:
        server.wait(timeout=5)
    except subprocess.TimeoutExpired:
        server.kill()
        server.wait(timeout=5)

print(f"网页筛选、详情差异、复制、状态面板切换、提交编号与计数检查通过；截图：{screenshot}")
PY

printf 'patch-equivalence CLI 与网页冒烟测试通过。\n'
