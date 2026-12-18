#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-merge-preview.XXXXXX")"
fixture_repo="$temporary_dir/fixture repo"
binary="$temporary_dir/branchdock"

cleanup() {
  rm -rf "$temporary_dir"
}
trap cleanup EXIT

export GIT_AUTHOR_NAME="Branchdock 冒烟测试"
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
  local index_path
  index_path="$(git -C "$fixture_repo" rev-parse --git-path index)"
  if [[ "$index_path" != /* ]]; then
    index_path="$fixture_repo/$index_path"
  fi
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
    names = sorted(directories + filenames)
    for name in names:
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

run_cli_preview() {
  local scenario="$1"
  local source_branch="$2"
  local target_branch="$3"
  local expected_status="$4"
  local expected_path="$5"
  local output_file="$temporary_dir/$scenario-cli.txt"
  local before="$temporary_dir/$scenario-before"
  local after="$temporary_dir/$scenario-after"

  capture_repository_state "$before"
  if ! "$binary" merge-preview --repo "$fixture_repo" \
    --source "$source_branch" --target "$target_branch" > "$output_file" 2>&1; then
    printf 'CLI 合并预览失败（%s → %s）：\n' "$source_branch" "$target_branch" >&2
    cat "$output_file" >&2
    exit 1
  fi
  capture_repository_state "$after"
  if ! diff -ru "$before" "$after"; then
    fail "预览 $source_branch → $target_branch 改变了 HEAD、引用、索引差异或工作树文件"
  fi

  assert_output_contains "预览状态：$expected_status" "$output_file"
  if [[ -n "$expected_path" ]]; then
    assert_output_contains "$expected_path" "$output_file"
  fi
  if grep -Fq -- "$fixture_repo" "$output_file"; then
    fail "CLI 输出泄露了临时仓库绝对路径（$scenario）"
  fi
  printf '\n命令：branchdock merge-preview --repo "<临时 Git 仓库>" --source %s --target %s\n' \
    "$source_branch" "$target_branch"
  printf '实际 CLI 输出：\n'
  cat "$output_file"
  printf '  ✓ %s：%s；文件：%s；HEAD、分支引用、索引和工作树均未变化\n' \
    "$scenario" "$expected_status" "${expected_path:-无}"
}

printf '构建 Branchdock CLI……\n'
printf 'Git 环境：'
git --version
printf 'Go 环境：'
go version
go build -o "$binary" .

mkdir -p "$fixture_repo"
git init --quiet -b main "$fixture_repo"
git -C "$fixture_repo" config user.name "$GIT_AUTHOR_NAME"
git -C "$fixture_repo" config user.email "$GIT_AUTHOR_EMAIL"
git -C "$fixture_repo" config core.hooksPath /dev/null

printf '基线内容\n' > "$fixture_repo/conflict.txt"
printf '已提交版本\n' > "$fixture_repo/staged.txt"
printf '已提交版本\n' > "$fixture_repo/unstaged.txt"
git -C "$fixture_repo" add conflict.txt staged.txt unstaged.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：建立基线'
base_commit="$(git -C "$fixture_repo" rev-parse HEAD)"

git -C "$fixture_repo" switch --quiet --create fast-forward-source
printf '快进带来的文件\n' > "$fixture_repo/fast-forward-only.txt"
git -C "$fixture_repo" add fast-forward-only.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：添加快进提交'

git -C "$fixture_repo" switch --quiet --create fast-forward-target "$base_commit"
git -C "$fixture_repo" switch --quiet --create up-to-date-target "$base_commit"
printf '目标分支已有的文件\n' > "$fixture_repo/target-only.txt"
git -C "$fixture_repo" add target-only.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：推进目标分支'

git -C "$fixture_repo" switch --quiet --create auto-source "$base_commit"
printf '来源分支独有内容\n' > "$fixture_repo/auto-source-only.txt"
git -C "$fixture_repo" add auto-source-only.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：来源分支添加文件'

git -C "$fixture_repo" switch --quiet --create auto-target "$base_commit"
printf '目标分支独有内容\n' > "$fixture_repo/auto-target-only.txt"
git -C "$fixture_repo" add auto-target-only.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：目标分支添加文件'

git -C "$fixture_repo" switch --quiet --create conflict-source "$base_commit"
printf '来源分支版本\n' > "$fixture_repo/conflict.txt"
git -C "$fixture_repo" add conflict.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：修改冲突文件'

git -C "$fixture_repo" switch --quiet --create conflict-target "$base_commit"
printf '目标分支版本\n' > "$fixture_repo/conflict.txt"
git -C "$fixture_repo" add conflict.txt
git -C "$fixture_repo" commit --quiet -m '冒烟演练：修改同一冲突位置'

git -C "$fixture_repo" switch --quiet main
printf '暂存的新版本\n' > "$fixture_repo/staged.txt"
git -C "$fixture_repo" add staged.txt
printf '未暂存的新版本\n' > "$fixture_repo/unstaged.txt"
printf '未跟踪的本地文件\n' > "$fixture_repo/untracked.txt"

initial_status="$temporary_dir/initial-status.txt"
git -C "$fixture_repo" status --porcelain=v2 --untracked-files=all > "$initial_status"
assert_output_contains 'staged.txt' "$initial_status"
assert_output_contains 'unstaged.txt' "$initial_status"
assert_output_contains 'untracked.txt' "$initial_status"
printf '临时仓库初始包含已暂存、未暂存和未跟踪改动。\n'

printf '运行四种状态的只读 CLI 预览并核对仓库状态……\n'
run_cli_preview fast-forward fast-forward-source fast-forward-target '可快进' 'fast-forward-only.txt'
run_cli_preview up-to-date main up-to-date-target '无需合并' ''
run_cli_preview auto-merge auto-source auto-target '可自动合并' 'auto-source-only.txt'
run_cli_preview conflict conflict-source conflict-target '存在冲突' 'conflict.txt'

printf '验证旧版 Git 不会被误报为无冲突……\n'
legacy_git_bin="$temporary_dir/legacy-git-bin"
mkdir -p "$legacy_git_bin"
real_git="$(command -v git)"
cat > "$legacy_git_bin/git" <<EOF
#!/usr/bin/env bash
if [[ "\${1:-}" == "--version" ]]; then
  printf 'git version 2.37.9\\n'
  exit 0
fi
exec "$real_git" "\$@"
EOF
chmod +x "$legacy_git_bin/git"
legacy_git_output="$temporary_dir/legacy-git-cli.txt"
if PATH="$legacy_git_bin:$PATH" "$binary" merge-preview --repo "$fixture_repo" \
  --source conflict-source --target conflict-target > "$legacy_git_output" 2>&1; then
  fail '旧版 Git 对冲突分支返回了成功的预览状态'
fi
assert_output_contains '合并预览需要 Git 2.38 或更高版本' "$legacy_git_output"
if grep -Fq -- '预览状态：' "$legacy_git_output"; then
  fail '旧版 Git 输出了可能误导为无冲突的预览状态'
fi
printf '\n命令：branchdock merge-preview --repo "<临时 Git 仓库>" --source conflict-source --target conflict-target（Git 2.37.9）\n'
printf '实际 CLI 输出：\n'
cat "$legacy_git_output"
printf '  ✓ Git 2.37.9 被明确拒绝；没有输出合并状态。\n'

printf '\n命令：branchdock serve --repo "<临时 Git 仓库>" --addr "<本地随机端口>"\n'
printf '启动真实网页管理台，运行 Playwright 检查并保存脱敏截图……\n'
mkdir -p "$repo_root/artifacts"
capture_repository_state "$temporary_dir/web-before"
SMOKE_BINARY="$binary" \
SMOKE_REPOSITORY="$fixture_repo" \
SMOKE_AUTO_CLI_OUTPUT="$temporary_dir/auto-merge-cli.txt" \
SMOKE_CONFLICT_CLI_OUTPUT="$temporary_dir/conflict-cli.txt" \
SMOKE_AUTO_SCREENSHOT="$repo_root/artifacts/merge-preview-auto.png" \
SMOKE_CONFLICT_SCREENSHOT="$repo_root/artifacts/merge-preview-conflict.png" \
python3 - <<'PY'
import hashlib
import os
import re
import selectors
import subprocess
import time

from playwright.sync_api import TimeoutError as PlaywrightTimeoutError
from playwright.sync_api import expect, sync_playwright


def fail(message):
    raise SystemExit(f"网页冒烟测试失败：{message}")


def read_cli_result(path):
    with open(path, encoding="utf-8") as output_file:
        output = output_file.read()
    status_match = re.search(r"^预览状态：(.+)$", output, re.MULTILINE)
    if not status_match:
        fail(f"CLI 输出中缺少预览状态：{path}")
    file_paths = set(re.findall(r"^  \[[^\]]+\] (.+)$", output, re.MULTILINE))
    conflict_paths = set()
    reading_conflicts = False
    for line in output.splitlines():
        if line == "冲突路径：":
            reading_conflicts = True
        elif line.startswith("  ") and reading_conflicts:
            conflict_paths.add(line.strip())
        elif line.startswith("冲突路径："):
            reading_conflicts = False
    return status_match.group(1), file_paths | conflict_paths


binary = os.environ["SMOKE_BINARY"]
repository = os.environ["SMOKE_REPOSITORY"]
auto_cli_status, auto_cli_paths = read_cli_result(os.environ["SMOKE_AUTO_CLI_OUTPUT"])
conflict_cli_status, conflict_cli_paths = read_cli_result(os.environ["SMOKE_CONFLICT_CLI_OUTPUT"])
auto_screenshot = os.environ["SMOKE_AUTO_SCREENSHOT"]
conflict_screenshot = os.environ["SMOKE_CONFLICT_SCREENSHOT"]
fixture_paths = {
    "fast-forward-only.txt",
    "target-only.txt",
    "auto-source-only.txt",
    "auto-target-only.txt",
    "conflict.txt",
    "staged.txt",
    "unstaged.txt",
    "untracked.txt",
}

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
        print("Playwright 操作记录：已启动真实 Chromium 浏览器（无头模式，1440×1100）。")
        context = browser.new_context(viewport={"width": 1440, "height": 1100}, device_scale_factor=1)
        page = context.new_page()
        page_errors = []
        console_errors = []
        server_errors = []
        page.on("pageerror", lambda error: page_errors.append(str(error)))
        page.on("console", lambda message: console_errors.append(message.text) if message.type == "error" else None)
        page.on("response", lambda response: server_errors.append(f"{response.status} {response.url}") if response.status >= 500 else None)
        page.goto(server_url, wait_until="domcontentloaded")
        print("Playwright 操作记录：打开本地真实服务首页，等待首个工作区卡片出现。")
        worktree = page.locator("#worktrees .worktree").first
        expect(worktree).to_be_visible(timeout=15000)
        worktree.get_by_role("button", name="分支比较").click()
        print("Playwright 操作记录：点击首个工作区的“分支比较”，等待来源/目标分支选择器可用。")

        form = page.locator("#merge-preview-form")
        source_select = form.locator('select[name="source"]')
        target_select = form.locator('select[name="target"]')
        result = page.locator("#merge-preview-result")
        expect(form).to_be_visible(timeout=10000)
        expect(source_select).to_be_enabled(timeout=15000)
        expect(target_select).to_be_enabled(timeout=15000)
        submit = form.locator('button[type="submit"]')

        def preview(source, target, expected_status, expected_paths):
            source_select.select_option(label=source)
            target_select.select_option(label=target)
            submit.click()
            expect(result).to_contain_text(f"状态：{expected_status}", timeout=15000)
            text = result.inner_text()
            visible_paths = {path for path in fixture_paths if path in text}
            if visible_paths != expected_paths:
                fail(
                    f"网页与 CLI 列出的路径不一致。网页={sorted(visible_paths)}，"
                    f"CLI={sorted(expected_paths)}"
                )
            print(
                f"Playwright 操作记录：来源={source}，目标={target}；点击“预览”，"
                f"断言状态={expected_status}、文件={','.join(sorted(visible_paths)) or '无'}。"
            )
            return text

        auto_text = preview("auto-source", "auto-target", auto_cli_status, auto_cli_paths)
        if "方向：auto-source → auto-target" not in auto_text:
            fail("自动合并预览方向与 CLI 结果不一致")
        print("网页自动合并实际结果：")
        print(auto_text)
        page.locator("body").evaluate(
            """(body, repositoryPath) => {
                const replacements = [repositoryPath, encodeURI(repositoryPath), encodeURIComponent(repositoryPath)];
                const replace = value => replacements.reduce((text, path) => text.replaceAll(path, '临时演练仓库'), value);
                const walker = document.createTreeWalker(body, NodeFilter.SHOW_TEXT);
                let node;
                while ((node = walker.nextNode())) node.nodeValue = replace(node.nodeValue);
                for (const element of document.querySelectorAll('*')) {
                    for (const attribute of [...element.attributes]) {
                        if (replacements.some(path => attribute.value.includes(path))) {
                            element.setAttribute(attribute.name, replace(attribute.value));
                        }
                    }
                }
            }""",
            repository,
        )
        if repository in page.locator("html").evaluate("element => element.outerHTML"):
            fail("自动合并截图页面仍包含临时仓库绝对路径")
        result.screenshot(path=auto_screenshot, animations="disabled")
        with open(auto_screenshot, "rb") as screenshot_file:
            auto_screenshot_digest = hashlib.sha256(screenshot_file.read()).hexdigest()
        print(
            "Playwright 截图证据：自动合并预览（无冲突），"
            f"artifacts/{os.path.basename(auto_screenshot)}，SHA-256={auto_screenshot_digest}。"
        )

        conflict_text = preview("conflict-source", "conflict-target", conflict_cli_status, conflict_cli_paths)
        if "方向：conflict-source → conflict-target" not in conflict_text:
            fail("冲突预览方向与 CLI 结果不一致")
        print("网页冲突预览实际结果：")
        print(conflict_text)
        conflict_details = result.locator("details.merge-conflict")
        expect(conflict_details).to_have_count(1, timeout=15000)
        conflict_details.locator("summary").click()
        expect(conflict_details).to_contain_text("来源分支版本")
        expect(conflict_details).to_contain_text("目标分支版本")
        expect(conflict_details).to_contain_text("基线内容")
        print("Playwright 操作记录：展开 conflict.txt 冲突详情，并断言来源、目标和基线内容均可见。")
        page.locator("body").evaluate(
            """(body, repositoryPath) => {
                const replacements = [repositoryPath, encodeURI(repositoryPath), encodeURIComponent(repositoryPath)];
                const replace = value => replacements.reduce((text, path) => text.replaceAll(path, '临时演练仓库'), value);
                const walker = document.createTreeWalker(body, NodeFilter.SHOW_TEXT);
                let node;
                while ((node = walker.nextNode())) node.nodeValue = replace(node.nodeValue);
                for (const element of document.querySelectorAll('*')) {
                    for (const attribute of [...element.attributes]) {
                        if (replacements.some(path => attribute.value.includes(path))) {
                            element.setAttribute(attribute.name, replace(attribute.value));
                        }
                    }
                }
            }""",
            repository,
        )
        if repository in page.locator("html").evaluate("element => element.outerHTML"):
            fail("冲突截图页面仍包含临时仓库绝对路径")
        conflict_details.screenshot(path=conflict_screenshot, animations="disabled")
        with open(conflict_screenshot, "rb") as screenshot_file:
            conflict_screenshot_digest = hashlib.sha256(screenshot_file.read()).hexdigest()
        print(
            "Playwright 截图证据：conflict.txt 冲突详情（展开态），"
            f"artifacts/{os.path.basename(conflict_screenshot)}，SHA-256={conflict_screenshot_digest}。"
        )
        browser.close()

        if page_errors:
            fail("页面 JavaScript 报错：" + "; ".join(page_errors))
        if console_errors:
            fail("浏览器控制台错误：" + "; ".join(console_errors))
        if server_errors:
            fail("网页请求返回 5xx：" + "; ".join(server_errors))
        print("Playwright 操作记录：无 pageerror、console.error 或 HTTP 5xx。")
except PlaywrightTimeoutError as error:
    fail(f"浏览器断言超时：{error}")
finally:
    server.terminate()
    try:
        server.wait(timeout=5)
    except subprocess.TimeoutExpired:
        server.kill()
        server.wait(timeout=5)

print(
    "网页自动合并、冲突内容与 CLI 状态/路径检查通过；截图："
    f"{os.path.basename(auto_screenshot)}、{os.path.basename(conflict_screenshot)}"
)
PY

capture_repository_state "$temporary_dir/web-after"
if ! diff -ru "$temporary_dir/web-before" "$temporary_dir/web-after"; then
  fail "网页分支比较改变了 HEAD、引用、索引差异或工作树文件"
fi
printf '  ✓ 网页分支比较前后 HEAD、分支引用、索引和工作树均未变化。\n'

printf 'merge-preview CLI 与网页冒烟测试通过。\n'
