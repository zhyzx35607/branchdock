#!/usr/bin/env python3
"""End-to-end smoke test for recovering a reset-away commit in Branchdock."""

from __future__ import annotations

import os
import pty
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from dataclasses import dataclass
from pathlib import Path
from typing import Any


PLAYWRIGHT_BROWSERS_PATH = "/root/.cache/ms-playwright"
TARGET_MARKER = "recoverable-target-payload"
STAGED_MARKER = "staged-local-marker"
UNSTAGED_MARKER = "unstaged-local-marker"
UNTRACKED_MARKER = "untracked-local-marker"


@dataclass(frozen=True)
class RepoSnapshot:
    branch: str
    head: str
    staged_diff: bytes
    unstaged_diff: bytes
    untracked_files: tuple[tuple[str, bytes], ...]


def command_env() -> dict[str, str]:
    env = os.environ.copy()
    env.update(
        {
            "GIT_AUTHOR_NAME": "Branchdock Smoke Test",
            "GIT_AUTHOR_EMAIL": "branchdock-smoke@example.invalid",
            "GIT_COMMITTER_NAME": "Branchdock Smoke Test",
            "GIT_COMMITTER_EMAIL": "branchdock-smoke@example.invalid",
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_TERMINAL_PROMPT": "0",
            "PLAYWRIGHT_BROWSERS_PATH": PLAYWRIGHT_BROWSERS_PATH,
        }
    )
    return env


def run(
    args: list[str],
    *,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
    input_text: str | None = None,
    check: bool = True,
) -> subprocess.CompletedProcess[str]:
    result = subprocess.run(
        args,
        cwd=cwd,
        env=env,
        input=input_text,
        text=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    if check and result.returncode != 0:
        rendered = " ".join(args)
        raise RuntimeError(
            f"Command failed ({result.returncode}): {rendered}\n"
            f"stdout:\n{result.stdout}\nstderr:\n{result.stderr}"
        )
    return result


def run_interactive(
    args: list[str],
    *,
    env: dict[str, str] | None = None,
    input_text: str,
    check: bool = True,
) -> subprocess.CompletedProcess[str]:
    master_fd, slave_fd = pty.openpty()
    try:
        process = subprocess.Popen(
            args,
            env=env,
            stdin=slave_fd,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=False,
        )
    finally:
        os.close(slave_fd)

    try:
        os.write(master_fd, input_text.encode())
        stdout, stderr = process.communicate(timeout=15)
    finally:
        os.close(master_fd)

    result = subprocess.CompletedProcess(
        args,
        process.returncode,
        stdout.decode(errors="replace"),
        stderr.decode(errors="replace"),
    )
    if check and result.returncode != 0:
        rendered = " ".join(args)
        raise RuntimeError(
            f"Command failed ({result.returncode}): {rendered}\n"
            f"stdout:\n{result.stdout}\nstderr:\n{result.stderr}"
        )
    return result


def git(repo: Path, *args: str, check: bool = True) -> str:
    return run(
        ["git", "-C", str(repo), *args], env=command_env(), check=check
    ).stdout.strip()


def git_bytes(repo: Path, *args: str) -> bytes:
    result = subprocess.run(
        ["git", "-C", str(repo), *args],
        env=command_env(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    if result.returncode != 0:
        raise RuntimeError(
            f"git {' '.join(args)} failed: {result.stderr.decode(errors='replace')}"
        )
    return result.stdout


def snapshot(repo: Path) -> RepoSnapshot:
    branch = git(repo, "symbolic-ref", "--quiet", "--short", "HEAD")
    head = git(repo, "rev-parse", "HEAD")
    staged_diff = git_bytes(repo, "diff", "--cached", "--binary", "--full-index")
    unstaged_diff = git_bytes(repo, "diff", "--binary", "--full-index")
    untracked_paths = git_bytes(
        repo, "ls-files", "--others", "--exclude-standard", "-z"
    )
    untracked_files = tuple(
        sorted(
            (os.fsdecode(path), (repo / os.fsdecode(path)).read_bytes())
            for path in untracked_paths.split(b"\0")
            if path
        )
    )
    return RepoSnapshot(branch, head, staged_diff, unstaged_diff, untracked_files)


def assert_unchanged(repo: Path, before: RepoSnapshot, label: str) -> None:
    after = snapshot(repo)
    if before == after:
        return
    changed = [
        field
        for field in (
            "branch",
            "head",
            "staged_diff",
            "unstaged_diff",
            "untracked_files",
        )
        if getattr(before, field) != getattr(after, field)
    ]
    raise AssertionError(f"{label} changed local worktree state: {', '.join(changed)}")


def branch_hash(repo: Path, branch: str) -> str | None:
    result = run(
        ["git", "-C", str(repo), "rev-parse", "--verify", f"refs/heads/{branch}"],
        env=command_env(),
        check=False,
    )
    return result.stdout.strip() if result.returncode == 0 else None


def create_fixture(repo: Path) -> tuple[str, str]:
    run(["git", "init", "--quiet", str(repo)], env=command_env())
    git(repo, "checkout", "--quiet", "-b", "main")
    git(repo, "config", "user.name", "Branchdock Smoke Test")
    git(repo, "config", "user.email", "branchdock-smoke@example.invalid")

    (repo / "story.txt").write_text("starting line\n", encoding="utf-8")
    git(repo, "add", "story.txt")
    git(repo, "commit", "--quiet", "-m", "冒烟演练：创建初始提交")
    initial = git(repo, "rev-parse", "HEAD")

    (repo / "story.txt").write_text(
        f"starting line\n{TARGET_MARKER}\n", encoding="utf-8"
    )
    (repo / "recovered.txt").write_text(
        f"{TARGET_MARKER} in a new file\n", encoding="utf-8"
    )
    git(repo, "add", "story.txt", "recovered.txt")
    git(repo, "commit", "--quiet", "-m", "冒烟演练：提交待找回的重要改动")
    target = git(repo, "rev-parse", "HEAD")

    (repo / "later.txt").write_text("later forgotten commit\n", encoding="utf-8")
    git(repo, "add", "later.txt")
    git(repo, "commit", "--quiet", "-m", "冒烟演练：创建后续提交")
    if git(repo, "rev-list", "--all", "--count") != "3":
        raise AssertionError("fixture must contain exactly three commits before reset")

    git(repo, "reset", "--hard", initial)
    (repo / "story.txt").write_text(
        f"starting line\n{STAGED_MARKER}\n", encoding="utf-8"
    )
    git(repo, "add", "story.txt")
    (repo / "story.txt").write_text(
        f"starting line\n{STAGED_MARKER}\n{UNSTAGED_MARKER}\n",
        encoding="utf-8",
    )
    (repo / "local-untracked.txt").write_text(
        f"{UNTRACKED_MARKER}\n", encoding="utf-8"
    )

    git(repo, "branch", "already-exists", initial)
    if git(repo, "cat-file", "-t", target) != "commit":
        raise AssertionError("recorded recovery target is not a commit object")
    return target, initial


def verify_cli(binary: Path, repo: Path, target: str, initial: str) -> None:
    before = snapshot(repo)
    listed = run(
        [str(binary), "recover", "list", "--path", str(repo)], env=command_env()
    )
    list_text = listed.stdout + listed.stderr
    if target[:7] not in list_text or "冒烟演练：提交待找回的重要改动" not in list_text:
        raise AssertionError(
            "recover list did not show the reset-away target commit and subject:\n"
            f"{list_text}"
        )
    assert_unchanged(repo, before, "recover list")

    preview = run(
        [
            str(binary),
            "recover",
            "preview",
            "--path",
            str(repo),
            "--commit",
            target,
        ],
        env=command_env(),
    )
    preview_text = preview.stdout + preview.stderr
    if TARGET_MARKER not in preview_text or "recovered.txt" not in preview_text:
        raise AssertionError(
            "recover preview did not show the target's text diff:\n" f"{preview_text}"
        )
    assert_unchanged(repo, before, "recover preview")

    collision = run(
        [
            str(binary),
            "recover",
            "create",
            "--path",
            str(repo),
            "--commit",
            target,
            "--branch",
            "already-exists",
            "--yes",
        ],
        env=command_env(),
        check=False,
    )
    if collision.returncode == 0:
        raise AssertionError("recover create accepted an existing branch name")
    if branch_hash(repo, "already-exists") != initial:
        raise AssertionError("existing branch moved after the name-collision refusal")
    assert_unchanged(repo, before, "existing-branch refusal")

    cancelled_branch = "smoke-cancelled-recovery"
    cancelled = run_interactive(
        [
            str(binary),
            "recover",
            "create",
            "--path",
            str(repo),
            "--commit",
            target,
            "--branch",
            cancelled_branch,
        ],
        env=command_env(),
        input_text="n\n",
        check=False,
    )
    cancellation_text = cancelled.stdout + cancelled.stderr
    if cancelled.returncode != 0 or not re.search(
        r"取消|cancel", cancellation_text, re.IGNORECASE
    ):
        raise AssertionError(
            "recover create did not report a clean user cancellation:\n"
            f"{cancellation_text}"
        )
    if branch_hash(repo, cancelled_branch) is not None:
        raise AssertionError("cancelled recovery unexpectedly created a branch")
    assert_unchanged(repo, before, "cancelled recovery")

    recovered_branch = "smoke-cli-recovered"
    recovered = run(
        [
            str(binary),
            "recover",
            "create",
            "--path",
            str(repo),
            "--commit",
            target,
            "--branch",
            recovered_branch,
            "--yes",
        ],
        env=command_env(),
    )
    if "已创建找回分支" not in recovered.stdout or recovered_branch not in recovered.stdout:
        raise AssertionError(
            "confirmed CLI recovery did not report success:\n"
            f"{recovered.stdout}\n{recovered.stderr}"
        )
    if branch_hash(repo, recovered_branch) != target:
        raise AssertionError(
            f"CLI recovery branch points to {branch_hash(repo, recovered_branch)}, "
            f"expected {target}"
        )
    assert_unchanged(repo, before, "CLI recovery branch creation")
    print(f"CLI 候选、差异预览、同名拒绝及确认恢复：通过（{recovered_branch} -> {target}）")


def free_local_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.bind(("127.0.0.1", 0))
        return int(listener.getsockname()[1])


def wait_for_server(
    process: subprocess.Popen[bytes], url: str, log_path: Path, timeout: float = 20
) -> None:
    deadline = time.monotonic() + timeout
    last_error: Exception | None = None
    while time.monotonic() < deadline:
        if process.poll() is not None:
            break
        try:
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
            with opener.open(url, timeout=0.5) as response:
                if response.status == 200:
                    return
        except (OSError, urllib.error.URLError) as error:
            last_error = error
            time.sleep(0.1)
    server_log = log_path.read_text(encoding="utf-8", errors="replace")
    raise RuntimeError(
        f"Branchdock server did not become ready ({last_error}).\n{server_log}"
    )


def open_recovery_section(page: Any, repo: Path) -> Any:
    worktree = page.locator(".worktree").filter(has_text=str(repo)).first
    if worktree.count() == 0:
        body = page.locator("body").inner_text()
        raise AssertionError(
            f"the served Branchdock UI has no worktree for {repo}; "
            f"page text starts with: {body[:1200]}"
        )

    recovery_button = worktree.locator('button[data-action="recovery"]')
    if recovery_button.count() == 0:
        raise AssertionError(f"worktree {repo} has no commit-recovery action")
    recovery_button.click()

    section = page.locator("#details-section")
    section.wait_for(state="visible")
    section.locator(".recovery-candidate").first.wait_for(state="visible")
    return section


def click_candidate_preview(section: Any, short_hash: str) -> None:
    candidate = section.locator(".recovery-candidate").filter(
        has_text=re.compile(re.escape(short_hash))
    ).first
    if candidate.count() == 0:
        raise AssertionError(f"recovery candidate {short_hash} is not visible in the UI")

    button = candidate.locator('button[data-recovery-action="preview"]')
    if button.count() == 0:
        raise AssertionError(
            f"candidate {short_hash} has no visible preview/diff button"
        )
    button.click()


def fill_recovery_branch_name(section: Any, branch_name: str) -> None:
    field = section.locator('#recovery-confirm-form input[name="branch"]')
    if field.count() == 0:
        raise AssertionError("recovery preview has no branch-name field")
    field.fill(branch_name)


def click_recovery_create(section: Any) -> None:
    button = section.locator('#recovery-confirm-form button[type="submit"]')
    if button.count() == 0:
        raise AssertionError("recovery preview has no branch-creation button")
    button.click()


def run_browser_test(
    binary: Path, repo: Path, target: str, initial: str, temp_root: Path
) -> Path:
    try:
        from playwright.sync_api import sync_playwright
    except ImportError as error:
        raise RuntimeError(
            "Playwright Python is required for this browser smoke test. Install the "
            "Python package with `python3 -m pip install playwright`; this script does "
            f"not install browsers, which must already exist at {PLAYWRIGHT_BROWSERS_PATH}."
        ) from error

    url = f"http://127.0.0.1:{free_local_port()}"
    log_path = temp_root / "server.log"
    log_file = log_path.open("wb")
    process = subprocess.Popen(
        [str(binary), "serve", "--repo", str(repo), "--addr", url.removeprefix("http://")],
        cwd=repo,
        env=command_env(),
        stdout=log_file,
        stderr=subprocess.STDOUT,
        start_new_session=True,
    )
    try:
        wait_for_server(process, url, log_path)
        before = snapshot(repo)
        artifact_dir = Path(tempfile.mkdtemp(
            prefix="branchdock-recovery-smoke-artifacts-", dir=tempfile.gettempdir()
        ))
        screenshot_path = artifact_dir / "recovery-preview-sanitized.png"
        with sync_playwright() as playwright:
            try:
                browser = playwright.chromium.launch(headless=True)
            except Exception as error:
                raise RuntimeError(
                    "Could not launch the preinstalled Playwright Chromium browser. "
                    f"Expected browser files under {PLAYWRIGHT_BROWSERS_PATH}; "
                    "the smoke script never downloads or installs browsers."
                ) from error
            try:
                page = browser.new_page(viewport={"width": 1440, "height": 1100})
                page.set_default_timeout(10_000)
                console_errors: list[str] = []
                page_errors: list[str] = []
                server_errors: list[str] = []
                recovery_requests: list[str] = []
                dialogs: list[str] = []
                page.on(
                    "console",
                    lambda message: console_errors.append(message.text)
                    if message.type == "error"
                    else None,
                )
                page.on("pageerror", lambda error: page_errors.append(str(error)))
                def is_recovery_api(url: str) -> bool:
                    return "/api/worktrees/recovery" in url or "/api/worktrees/branches" in url

                page.on(
                    "request",
                    lambda request: recovery_requests.append(
                        f"request {request.method} {request.url}"
                    )
                    if is_recovery_api(request.url)
                    else None,
                )
                page.on(
                    "requestfailed",
                    lambda request: recovery_requests.append(
                        f"failed {request.method} {request.url}: {request.failure}"
                    )
                    if is_recovery_api(request.url)
                    else None,
                )
                page.on(
                    "response",
                    lambda response: recovery_requests.append(
                        f"response {response.status} {response.url}"
                    )
                    if is_recovery_api(response.url)
                    else None,
                )
                page.on(
                    "response",
                    lambda response: server_errors.append(
                        f"{response.status} {response.url}"
                    )
                    if response.status >= 500
                    else None,
                )
                page.add_init_script(
                    """(() => {
                      window.__smokeFetchTrace = [];
                      const originalFetch = window.fetch.bind(window);
                      window.fetch = (...args) => {
                        window.__smokeFetchTrace.push(String(args[0]));
                        return originalFetch(...args);
                      };
                    })();"""
                )
                page.goto(url, wait_until="networkidle")
                section = open_recovery_section(page, repo)
                short_hash = target[:7]
                body_text = section.inner_text()
                if (
                    short_hash not in body_text
                    or "冒烟演练：提交待找回的重要改动" not in body_text
                ):
                    raise AssertionError(
                        "browser recovery candidate list omitted the target hash or subject:\n"
                        f"{body_text}"
                    )

                click_candidate_preview(section, short_hash)
                preview_files = section.locator(".preview-file")
                preview_files.first.wait_for(state="visible")
                for index in range(preview_files.count()):
                    preview_files.nth(index).locator("summary").click()
                section.locator(".recovery-files").get_by_text(
                    re.compile(re.escape(TARGET_MARKER)), exact=False
                ).first.wait_for(state="visible")
                page_text = page.locator("body").inner_text()
                if "recovered.txt" not in page_text or TARGET_MARKER not in page_text:
                    raise AssertionError(
                        "browser preview did not display the target text diff:\n"
                        f"{page_text[:5000]}"
                    )
                assert_unchanged(repo, before, "browser candidate list and preview")
                if not any(
                    "response 200 " in event and "/api/worktrees/recovery?" in event
                    for event in recovery_requests
                ) or not any(
                    "response 200 " in event and "/api/worktrees/recovery/preview?" in event
                    for event in recovery_requests
                ):
                    raise AssertionError(
                        "candidate or preview service did not return HTTP 200:\n"
                        f"{recovery_requests}"
                    )
                print("网页候选查看及文本差异预览：通过（服务响应 HTTP 200）")

                page.evaluate(
                    """repoPath => {
                      const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
                      let node;
                      while ((node = walker.nextNode())) {
                        node.textContent = node.textContent.split(repoPath).join('[temporary repository]');
                      }
                    }""",
                    str(repo),
                )
                page.screenshot(
                    path=str(screenshot_path), full_page=True, animations="disabled"
                )

                collision_branch = "already-exists"
                fill_recovery_branch_name(section, collision_branch)
                click_recovery_create(section)
                collision_message = section.locator("#recovery-message")
                page.wait_for_function(
                    """() => {
                      const message = document.getElementById('recovery-message');
                      return message && message.classList.contains('error') && message.textContent.trim();
                    }"""
                )
                collision_message_text = collision_message.inner_text()
                if "已存在" not in collision_message_text and "未覆盖" not in collision_message_text:
                    raise AssertionError(
                        "browser recovery did not explain the existing-branch conflict: "
                        f"{collision_message_text}"
                    )
                if branch_hash(repo, collision_branch) != initial:
                    raise AssertionError("browser collision handling moved the existing branch")
                assert_unchanged(repo, before, "browser existing-branch refusal")
                if not any(
                    "response 200 " in event and "/api/worktrees/branches?" in event
                    for event in recovery_requests
                ):
                    raise AssertionError(
                        "branch-list service did not return HTTP 200:\n"
                        f"{recovery_requests}"
                    )
                if any(
                    "request POST " in event and "/api/worktrees/recovery/recover" in event
                    for event in recovery_requests
                ):
                    raise AssertionError(
                        "browser submitted a recovery POST despite the existing-branch refusal"
                    )
                print("网页同名分支拒绝且原分支未移动：通过")

                cancelled_branch = "smoke-browser-cancelled"
                fill_recovery_branch_name(section, cancelled_branch)
                with page.expect_event("dialog") as dismissal_info:
                    click_recovery_create(section)
                dismissal_dialog = dismissal_info.value
                dialogs.append(
                    f"dismissed {dismissal_dialog.type}: {dismissal_dialog.message}"
                )
                if (
                    dismissal_dialog.type != "confirm"
                    or cancelled_branch not in dismissal_dialog.message
                    or target[:12] not in dismissal_dialog.message
                ):
                    dismissal_dialog.dismiss()
                    raise AssertionError(
                        "browser presented an unexpected cancellation confirmation: "
                        f"{dialogs}"
                    )
                dismissal_dialog.dismiss()
                if branch_hash(repo, cancelled_branch) is not None:
                    raise AssertionError("cancelled browser confirmation created a branch")
                assert_unchanged(repo, before, "browser confirmation cancellation")
                if any(
                    "request POST " in event
                    and "/api/worktrees/recovery/recover" in event
                    for event in recovery_requests
                ):
                    raise AssertionError(
                        "browser submitted a recovery POST after confirmation was dismissed"
                    )

                section.locator('button[data-recovery-action="cancel"]').click()
                section.locator(".recovery-candidate").first.wait_for(state="visible")
                if branch_hash(repo, cancelled_branch) is not None:
                    raise AssertionError("cancelled browser recovery unexpectedly created a branch")
                assert_unchanged(repo, before, "browser recovery cancellation")

                click_candidate_preview(section, short_hash)
                section.locator("#recovery-confirm-form").wait_for(state="visible")
                recovery_branch = "smoke-browser-recovered"
                fill_recovery_branch_name(section, recovery_branch)

                def confirm_branch_creation(dialog: Any) -> None:
                    dialogs.append(f"accepted {dialog.type}: {dialog.message}")
                    dialog.accept()

                page.on("dialog", confirm_branch_creation)
                try:
                    with page.expect_response(
                        lambda response: "/api/worktrees/recovery/recover" in response.url
                        and response.request.method == "POST",
                        timeout=10_000,
                    ) as response_info:
                        click_recovery_create(section)
                    recovery_response = response_info.value
                except Exception as error:
                    raise AssertionError(
                        "browser confirmation did not complete the recovery POST; "
                        f"cause: {error}\n"
                        f"request trace: {recovery_requests}\n"
                        f"dialog trace: {dialogs}\n"
                        f"fetch trace: {page.evaluate('window.__smokeFetchTrace || []')}\n"
                        f"console errors: {console_errors}\n"
                        f"page errors: {page_errors}\n"
                        f"server log:\n{log_path.read_text(encoding='utf-8', errors='replace')}\n"
                        f"page text:\n{page.locator('body').inner_text()[:5000]}"
                    ) from error
                if recovery_response.status != 200:
                    raise AssertionError(
                        "browser recovery service returned "
                        f"HTTP {recovery_response.status}: {recovery_response.text()}\n"
                        f"request trace: {recovery_requests}\n"
                        f"server log:\n{log_path.read_text(encoding='utf-8', errors='replace')}"
                    )
                result = recovery_response.json()
                if result.get("hash") != target or result.get("branch") != recovery_branch:
                    raise AssertionError(
                        f"recovery service returned unexpected result: {result}"
                    )
                if not any(
                    event.startswith("accepted confirm:")
                    and recovery_branch in event
                    and target[:12] in event
                    for event in dialogs
                ):
                    raise AssertionError(
                        "browser did not accept the expected confirmation dialog: "
                        f"{dialogs}"
                    )
                success_message = section.locator("#recovery-message.success")
                success_message.wait_for(state="visible")
                if recovery_branch not in success_message.inner_text() or target not in success_message.inner_text():
                    raise AssertionError(
                        "browser UI did not display the completed recovery result: "
                        f"{success_message.inner_text()}"
                    )
                recovered_hash = branch_hash(repo, recovery_branch)
                if recovered_hash != target:
                    raise AssertionError(
                        f"recovery branch points to {recovered_hash}, expected {target}"
                    )
                assert_unchanged(repo, before, "browser recovery branch creation")
                print(
                    "网页确认、恢复 POST 与成功提示：通过 "
                    f"（HTTP {recovery_response.status}，{recovery_branch} -> {recovered_hash}）"
                )
                if console_errors or page_errors or server_errors:
                    raise AssertionError(
                        "browser session reported errors: "
                        f"console={console_errors}, page={page_errors}, http={server_errors}"
                    )
            finally:
                browser.close()
        return screenshot_path
    finally:
        if process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=5)
        log_file.close()


def main() -> int:
    missing = [name for name in ("git", "go") if shutil.which(name) is None]
    if missing:
        print(f"Missing required executable(s): {', '.join(missing)}", file=sys.stderr)
        return 2

    try:
        from playwright.sync_api import sync_playwright as _sync_playwright  # noqa: F401
    except ImportError:
        print(
            "Playwright Python is required for the browser portion. Install the "
            "Python package with `python3 -m pip install playwright`; this script "
            f"does not install browsers, which must already exist at {PLAYWRIGHT_BROWSERS_PATH}.",
            file=sys.stderr,
        )
        return 2

    os.environ["PLAYWRIGHT_BROWSERS_PATH"] = PLAYWRIGHT_BROWSERS_PATH
    try:
        with tempfile.TemporaryDirectory(
            prefix="branchdock-recovery-smoke-", dir=tempfile.gettempdir()
        ) as temp_dir:
            temp_root = Path(temp_dir)
            cli_repo = temp_root / "cli-fixture-repository"
            browser_repo = temp_root / "browser-fixture-repository"
            cli_repo.mkdir()
            browser_repo.mkdir()
            cli_target, cli_initial = create_fixture(cli_repo)
            browser_target, browser_initial = create_fixture(browser_repo)
            binary = temp_root / "branchdock"
            build = run(
                ["go", "build", "-o", str(binary), "."],
                cwd=Path(__file__).resolve().parents[1],
                env=command_env(),
            )
            if build.returncode != 0:
                raise RuntimeError(f"go build failed:\n{build.stderr}")

            before = snapshot(cli_repo)
            verify_cli(binary, cli_repo, cli_target, cli_initial)
            assert_unchanged(cli_repo, before, "CLI recovery checks")

            screenshot = run_browser_test(
                binary, browser_repo, browser_target, browser_initial, temp_root
            )
            if git(browser_repo, "cat-file", "--batch-all-objects", "--batch-check=%(objecttype)").split().count("commit") != 3:
                raise AssertionError("browser smoke fixture must contain exactly three commits")
            recovered = branch_hash(browser_repo, "smoke-browser-recovered")
            if recovered != browser_target:
                raise AssertionError(
                    f"recovery ref resolves to {recovered}, expected target {browser_target}"
                )
            print("Commit recovery smoke test passed.")
            print(f"CLI 目标提交：{cli_target}")
            print(f"网页目标提交：{browser_target}")
            print(f"Recovered branch: smoke-browser-recovered -> {recovered}")
            print(f"Sanitized browser screenshot: {screenshot}")
        return 0
    except Exception as error:
        print(f"Commit recovery smoke test failed: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
