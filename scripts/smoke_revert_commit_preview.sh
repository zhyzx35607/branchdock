#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temporary_root="${TMPDIR:-/tmp}"
temporary_dir="$(mktemp -d "${temporary_root%/}/branchdock-revert-preview.XXXXXX")"
success_repo="$temporary_dir/success fixture"
conflict_repo="$temporary_dir/conflict fixture"
web_success_repo="$temporary_dir/web success fixture"
web_continue_repo="$temporary_dir/web continue fixture"
web_abort_repo="$temporary_dir/web abort fixture"
binary="$temporary_dir/branchdock"
artifact_dir="$repo_root/artifacts/revert-commit-preview"
mkdir -p "$artifact_dir"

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
  git -C "$repository" commit --quiet -m '冒烟测试基准提交'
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
if ! command -v python3 >/dev/null 2>&1; then
  fail 'python3 was not found'
fi
if ! python3 -c 'from playwright.sync_api import sync_playwright' >/dev/null 2>&1; then
  fail 'Python Playwright was not found'
fi

printf 'Building Branchdock...\n'
(cd "$repo_root" && go build -o "$binary" .)

printf 'Preparing a clean commit whose reverse patch is previewed...\n'
init_fixture "$success_repo"
printf 'before\ntarget line\nafter\n' > "$success_repo/story.txt"
printf 'added by target commit\n' > "$success_repo/target-only.txt"
git -C "$success_repo" add story.txt target-only.txt
git -C "$success_repo" commit --quiet -m '冒烟测试目标变更'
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
if [[ "$(git -C "$success_repo" show -s --format=%s HEAD)" != "撤销提交：${target_commit:0:12}" ]]; then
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
git -C "$conflict_repo" commit --quiet -m '冒烟测试冲突目标变更'
conflicting_commit="$(git -C "$conflict_repo" rev-parse HEAD)"
printf 'before\nlater line\nafter\n' > "$conflict_repo/story.txt"
git -C "$conflict_repo" add story.txt
git -C "$conflict_repo" commit --quiet -m '冒烟测试后续冲突变更'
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

printf '\nPreparing isolated repositories for browser acceptance...\n'
init_fixture "$web_success_repo"
printf 'before\ntarget line\nafter\n' > "$web_success_repo/story.txt"
printf 'added by browser target commit\n' > "$web_success_repo/browser-only.txt"
git -C "$web_success_repo" add story.txt browser-only.txt
git -C "$web_success_repo" commit --quiet -m '浏览器冒烟测试目标变更'
web_success_commit="$(git -C "$web_success_repo" rev-parse HEAD)"

for web_repo in "$web_continue_repo" "$web_abort_repo"; do
  init_fixture "$web_repo"
  printf 'before\ntarget line\nafter\n' > "$web_repo/story.txt"
  git -C "$web_repo" add story.txt
  git -C "$web_repo" commit --quiet -m '浏览器冒烟测试冲突目标'
  printf 'before\nlater line\nafter\n' > "$web_repo/story.txt"
  git -C "$web_repo" add story.txt
  git -C "$web_repo" commit --quiet -m '浏览器冒烟测试后续冲突变更'
done
web_continue_commit="$(git -C "$web_continue_repo" rev-parse HEAD^1)"
web_abort_commit="$(git -C "$web_abort_repo" rev-parse HEAD^1)"

SMOKE_REPO_ROOT="$repo_root" \
SMOKE_TEMPORARY_DIR="$temporary_dir" \
SMOKE_ARTIFACT_DIR="$artifact_dir" \
SMOKE_BINARY="$binary" \
SMOKE_WEB_SUCCESS_REPO="$web_success_repo" \
SMOKE_WEB_SUCCESS_COMMIT="$web_success_commit" \
SMOKE_WEB_CONTINUE_REPO="$web_continue_repo" \
SMOKE_WEB_CONTINUE_COMMIT="$web_continue_commit" \
SMOKE_WEB_ABORT_REPO="$web_abort_repo" \
SMOKE_WEB_ABORT_COMMIT="$web_abort_commit" \
python3 - <<'PY'
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import time
from urllib.error import URLError
from urllib.request import urlopen

from playwright.sync_api import expect, sync_playwright


temporary = Path(os.environ["SMOKE_TEMPORARY_DIR"])
artifacts = Path(os.environ["SMOKE_ARTIFACT_DIR"])
binary = Path(os.environ["SMOKE_BINARY"])
repositories = {
    "success": Path(os.environ["SMOKE_WEB_SUCCESS_REPO"]),
    "continue": Path(os.environ["SMOKE_WEB_CONTINUE_REPO"]),
    "abort": Path(os.environ["SMOKE_WEB_ABORT_REPO"]),
}
commits = {
    "success": os.environ["SMOKE_WEB_SUCCESS_COMMIT"],
    "continue": os.environ["SMOKE_WEB_CONTINUE_COMMIT"],
    "abort": os.environ["SMOKE_WEB_ABORT_COMMIT"],
}
log_path = artifacts / "smoke.log"
server_log_path = artifacts / "web-server.log"
page_errors = []
console_errors = []
server_errors = []
server = None
browser = None


def report(message):
    print(message, flush=True)
    with log_path.open("a", encoding="utf-8") as log:
        log.write(message + "\n")


def record_console_error(message):
    if message.type != "error":
        return
    error = {"text": message.text, **message.location}
    console_errors.append(error)
    report("  console.error " + json.dumps(error, ensure_ascii=False, sort_keys=True))


def run(arguments, *, cwd=None):
    result = subprocess.run(
        [str(argument) for argument in arguments],
        cwd=cwd,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    if result.returncode:
        raise RuntimeError(
            "command failed: " + " ".join(str(argument) for argument in arguments)
            + "\n" + result.stderr.decode("utf-8", errors="replace")
        )
    return result.stdout


def git(repository, *arguments):
    return run(["git", "-C", repository, *arguments]).decode("utf-8").strip()


def repository_state(repository):
    index = Path(git(repository, "rev-parse", "--git-path", "index"))
    if not index.is_absolute():
        index = repository / index
    files = {}
    for current, directories, filenames in os.walk(repository, followlinks=False):
        if Path(current) == repository:
            directories[:] = [name for name in directories if name != ".git"]
        for name in sorted(directories + filenames):
            path = Path(current) / name
            relative = str(path.relative_to(repository))
            if path.is_symlink():
                files[relative] = ("symlink", os.readlink(path))
            elif path.is_file():
                files[relative] = ("file", hashlib.sha256(path.read_bytes()).hexdigest())
            elif path.is_dir():
                files[relative] = ("directory",)
    return {
        "head": git(repository, "rev-parse", "HEAD"),
        "branch": git(repository, "symbolic-ref", "--quiet", "--short", "HEAD"),
        "refs": git(repository, "for-each-ref", "--sort=refname", "--format=%(refname) %(objectname)", "refs"),
        "status": git(repository, "status", "--porcelain=v2", "--untracked-files=all"),
        "index_entries": git(repository, "ls-files", "--stage"),
        "unmerged": git(repository, "ls-files", "--unmerged"),
        "staged_diff": run(["git", "-C", repository, "diff", "--cached", "--binary", "--full-index", "--no-ext-diff"]).decode("utf-8"),
        "unstaged_diff": run(["git", "-C", repository, "diff", "--binary", "--full-index", "--no-ext-diff"]).decode("utf-8"),
        "index_sha256": hashlib.sha256(index.read_bytes()).hexdigest() if index.exists() else "missing",
        "files": files,
    }


def save_panel(page, name):
    panel = page.locator("[data-file-history-revert-panel]")
    replacements = [(str(path.resolve()), "临时演练仓库") for path in repositories.values()]
    replacements.extend([
        (str(temporary.resolve()), "临时演练目录"),
        (str(Path(os.environ["SMOKE_REPO_ROOT"]).resolve()), "项目目录"),
    ])
    replacements.sort(key=lambda item: -len(item[0]))
    panel.evaluate(
        """(panel, replacements) => {
            const walker = document.createTreeWalker(panel, NodeFilter.SHOW_TEXT);
            let node;
            while ((node = walker.nextNode())) {
                for (const [source, replacement] of replacements) {
                    node.nodeValue = node.nodeValue.replaceAll(source, replacement);
                }
            }
        }""",
        replacements,
    )
    screenshot_text = panel.inner_text()
    if any(source in screenshot_text for source, _ in replacements):
        raise AssertionError("browser screenshot still contains an absolute fixture or project path")
    panel.screenshot(
        path=str(artifacts / name),
        animations="disabled",
    )


def open_commit(page, repository, subject, commit):
    page.locator("#file-history-worktree").select_option(value=str(repository))
    page.locator("#file-history-file").fill("story.txt")
    page.locator("#file-history-form").locator('button[type="submit"]').click()
    entries = page.locator("#file-history-entries button[data-file-history-index]")
    expect(entries.filter(has_text=subject)).to_have_count(1, timeout=20000)
    entries.filter(has_text=subject).click()
    preview_button = page.locator("#file-history-diff button[data-file-history-revert-preview]")
    preview_button.wait_for(state="visible", timeout=20000)
    if preview_button.get_attribute("data-file-history-revert-preview") != commit:
        raise AssertionError("selected file history entry did not match the expected commit")


def show_preview(page):
    panel = page.locator("[data-file-history-revert-panel]")
    before = repository_state(Path(page.locator("#file-history-worktree").input_value()))
    page.locator("#file-history-diff button[data-file-history-revert-preview]").click()
    apply_button = panel.locator('[data-file-history-revert-action="apply"]')
    apply_button.wait_for(state="visible", timeout=20000)
    expect(panel).to_contain_text("撤销提交预览")
    expect(panel).to_contain_text("当前没有未完成的 Git 操作")
    after = repository_state(Path(page.locator("#file-history-worktree").input_value()))
    if before != after:
        raise AssertionError("browser revert preview changed the repository state")
    return panel


def create_server(repository):
    global server
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    address = f"127.0.0.1:{port}"
    base_url = f"http://{address}"
    with server_log_path.open("wb") as server_log:
        server = subprocess.Popen(
            [str(binary), "serve", "--repo", str(repository), "--addr", address],
            stdout=server_log,
            stderr=subprocess.STDOUT,
            env=os.environ.copy(),
        )
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        if server.poll() is not None:
            raise RuntimeError("web server exited before becoming ready; see web-server.log")
        try:
            with urlopen(base_url, timeout=1) as response:
                if response.status == 200:
                    return base_url
        except (OSError, URLError):
            time.sleep(0.2)
    raise RuntimeError("web server did not become ready; see web-server.log")


def stop_server():
    global server
    if server is not None:
        server.terminate()
        try:
            server.wait(timeout=5)
        except subprocess.TimeoutExpired:
            server.kill()
            server.wait(timeout=5)
        server = None


def accept_confirmation(page):
    prompt = []

    def accept(dialog):
        prompt.append(dialog.message)
        dialog.accept()

    page.once("dialog", accept)
    page.locator('[data-file-history-revert-action="apply"]').click()
    if not prompt or "确认在此工作区撤销提交" not in prompt[0]:
        raise AssertionError("browser revert did not ask for explicit confirmation")


def run_browser_acceptance():
    global browser
    log_path.write_text("Browser acceptance for web revert preview and recovery.\n", encoding="utf-8")
    base_url = create_server(repositories["success"])
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True)
        page = browser.new_page(viewport={"width": 1500, "height": 1100})
        page.on("pageerror", lambda error: page_errors.append(str(error)))
        page.on("console", record_console_error)
        page.on("response", lambda response: server_errors.append(
            f"{response.status} {response.url}"
        ) if response.status >= 500 else None)
        response = page.goto(base_url, wait_until="networkidle", timeout=20000)
        if response is None or response.status != 200:
            raise AssertionError("web application did not load successfully")

        success_repo = repositories["success"]
        open_commit(page, success_repo, "浏览器冒烟测试目标变更", commits["success"])
        panel = show_preview(page)
        expect(panel).to_contain_text("-target line")
        expect(panel).to_contain_text("+base line")
        expect(panel).to_contain_text("browser-only.txt")
        save_panel(page, "browser-success-preview.png")
        accept_confirmation(page)
        expect(panel).to_contain_text("已成功撤销提交", timeout=20000)
        if panel.locator('[data-file-history-revert-action="apply"]').count():
            raise AssertionError("successful browser revert left the confirmation action available")
        success_head = git(success_repo, "rev-parse", "HEAD")
        if success_head == commits["success"]:
            raise AssertionError("browser confirmation did not create a revert commit")
        if git(success_repo, "rev-parse", success_head + "^1") != commits["success"]:
            raise AssertionError("browser revert commit does not follow the selected commit")
        if git(success_repo, "show", "-s", "--format=%s", "HEAD") != "撤销提交：" + commits["success"][:12]:
            raise AssertionError("browser revert commit has an unexpected subject")
        if (success_repo / "story.txt").read_text(encoding="utf-8") != "before\nbase line\nafter\n":
            raise AssertionError("browser confirmation did not restore story.txt")
        if (success_repo / "browser-only.txt").exists():
            raise AssertionError("browser confirmation did not remove the added file")
        if git(success_repo, "status", "--porcelain=v1", "--untracked-files=all"):
            raise AssertionError("browser confirmation left the success repository dirty")
        save_panel(page, "browser-success-confirmed.png")
        report("  ✓ browser preview was read-only and explicit confirmation created the expected revert commit")
        stop_server()

        base_url = create_server(repositories["continue"])
        response = page.goto(base_url, wait_until="networkidle", timeout=20000)
        if response is None or response.status != 200:
            raise AssertionError("web application did not reload for the continue fixture")
        continue_repo = repositories["continue"]
        continue_head_before = git(continue_repo, "rev-parse", "HEAD")
        open_commit(page, continue_repo, "浏览器冒烟测试冲突目标", commits["continue"])
        panel = show_preview(page)
        save_panel(page, "browser-conflict-preview.png")
        accept_confirmation(page)
        panel.locator('[data-file-history-revert-action="abort"]').wait_for(state="visible", timeout=20000)
        expect(panel).to_contain_text("story.txt")
        if git(continue_repo, "rev-parse", "HEAD") != continue_head_before:
            raise AssertionError("conflicting browser revert moved HEAD before resolution")
        if not git(continue_repo, "ls-files", "--unmerged", "--", "story.txt"):
            raise AssertionError("conflicting browser revert did not leave story.txt unmerged")
        save_panel(page, "browser-conflict-pending.png")
        (continue_repo / "story.txt").write_text("before\nbase line\nafter\n", encoding="utf-8")
        run(["git", "-C", continue_repo, "add", "story.txt"])
        panel.locator('[data-file-history-revert-action="continue"]').click()
        expect(panel).to_contain_text("已继续并完成撤销提交", timeout=20000)
        if panel.locator('[data-file-history-revert-action="apply"]').count():
            raise AssertionError("continued browser revert left the confirmation action available")
        if git(continue_repo, "rev-parse", "HEAD") == continue_head_before:
            raise AssertionError("browser continue did not create the completed revert commit")
        if git(continue_repo, "rev-parse", "HEAD^1") != continue_head_before:
            raise AssertionError("browser continue did not preserve the original history")
        if git(continue_repo, "show", "-s", "--format=%s", "HEAD") != "撤销提交：" + commits["continue"][:12]:
            raise AssertionError("browser continue created a revert commit with an unexpected subject")
        if (continue_repo / "story.txt").read_text(encoding="utf-8") != "before\nbase line\nafter\n":
            raise AssertionError("browser continue did not preserve the resolved file contents")
        if git(continue_repo, "status", "--porcelain=v1", "--untracked-files=all"):
            raise AssertionError("browser continue left the conflict repository dirty")
        save_panel(page, "browser-conflict-continued.png")
        report("  ✓ browser conflict controls identified story.txt and continued after resolution and staging")
        stop_server()

        base_url = create_server(repositories["abort"])
        response = page.goto(base_url, wait_until="networkidle", timeout=20000)
        if response is None or response.status != 200:
            raise AssertionError("web application did not reload for the abort fixture")
        abort_repo = repositories["abort"]
        abort_head_before = git(abort_repo, "rev-parse", "HEAD")
        abort_file_before = (abort_repo / "story.txt").read_bytes()
        open_commit(page, abort_repo, "浏览器冒烟测试冲突目标", commits["abort"])
        panel = show_preview(page)
        accept_confirmation(page)
        panel.locator('[data-file-history-revert-action="abort"]').wait_for(state="visible", timeout=20000)
        page.once("dialog", lambda dialog: dialog.accept())
        panel.locator('[data-file-history-revert-action="abort"]').click()
        expect(panel).to_contain_text("已放弃本次 revert", timeout=20000)
        if git(abort_repo, "rev-parse", "HEAD") != abort_head_before:
            raise AssertionError("browser abort changed the original HEAD")
        if (abort_repo / "story.txt").read_bytes() != abort_file_before:
            raise AssertionError("browser abort did not restore the original file")
        if git(abort_repo, "ls-files", "--unmerged"):
            raise AssertionError("browser abort left unmerged index entries")
        if git(abort_repo, "status", "--porcelain=v1", "--untracked-files=all"):
            raise AssertionError("browser abort did not restore a clean repository")
        save_panel(page, "browser-conflict-aborted.png")
        report("  ✓ browser abort confirmation restored the conflict fixture's original HEAD and file state")

        report(
            f"  Browser diagnostics total console.error={len(console_errors)}, "
            f"page errors={len(page_errors)}, HTTP5xx={len(server_errors)}"
        )
        if page_errors:
            raise AssertionError("browser reported JavaScript errors: " + " | ".join(page_errors))
        if console_errors:
            raise AssertionError("browser reported console errors: " + json.dumps(console_errors))
        if server_errors:
            raise AssertionError("browser received HTTP 5xx responses: " + " | ".join(server_errors))
        report("  ✓ no browser console errors, page errors, or HTTP 5xx responses")
        report("  ✓ all six browser screenshots use redacted fixture paths")
        browser.close()
        browser = None


try:
    run_browser_acceptance()
finally:
    stop_server()
PY

printf '\nRevert commit preview smoke test passed.\n'
