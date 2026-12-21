#!/usr/bin/env python3
"""Exercise net-patch exports through the CLI and the real web UI."""

from __future__ import annotations

import base64
import hashlib
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Any
from urllib.error import URLError
from urllib.parse import parse_qs, urlparse
from urllib.request import urlopen


FIXTURE_AUTHOR = "Branchdock Net Patch Smoke"
FIXTURE_EMAIL = "branchdock-net-patch@example.invalid"
CLI_BRANCH = "smoke/net-patch-cli"
WEB_BRANCH = "smoke/net-patch-web"
EMPTY_BRANCH = "smoke/net-patch-empty"
EXPECTED_FILES = {
    "changed.txt",
    "staged-new.txt",
    "unstaged.txt",
    "deleted.txt",
    "二进制 文件.bin",
}
EXPECTED_STATUSES = {
    "changed.txt": "M",
    "staged-new.txt": "A",
    "unstaged.txt": "M",
    "deleted.txt": "D",
    "二进制 文件.bin": "M",
}
EXPECTED_UNTRACKED = {"untracked-note.txt"}
ARTIFACT_ROOT = Path("artifacts/worktree-patch-export")
LOG_STREAM: Any = None
REDACT_ROOT: str | None = None


def record(message: str) -> None:
    if REDACT_ROOT:
        message = message.replace(REDACT_ROOT, "<temporary workspace>")
    print(message, flush=True)
    if LOG_STREAM is not None:
        LOG_STREAM.write(message + "\n")
        LOG_STREAM.flush()


def redact_text(value: str) -> str:
    return value.replace(REDACT_ROOT, "<temporary workspace>") if REDACT_ROOT else value


def command_environment() -> dict[str, str]:
    environment = os.environ.copy()
    for key in (
        "GIT_DIR",
        "GIT_WORK_TREE",
        "GIT_COMMON_DIR",
        "GIT_INDEX_FILE",
        "GIT_OBJECT_DIRECTORY",
        "GIT_ALTERNATE_OBJECT_DIRECTORIES",
    ):
        environment.pop(key, None)
    environment.update(
        {
            "GIT_AUTHOR_NAME": FIXTURE_AUTHOR,
            "GIT_AUTHOR_EMAIL": FIXTURE_EMAIL,
            "GIT_COMMITTER_NAME": FIXTURE_AUTHOR,
            "GIT_COMMITTER_EMAIL": FIXTURE_EMAIL,
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_OPTIONAL_LOCKS": "0",
            "GIT_TERMINAL_PROMPT": "0",
            "LC_ALL": "C.UTF-8",
            "TZ": "UTC",
        }
    )
    return environment


def run(
    arguments: list[str | Path],
    *,
    cwd: Path | None = None,
    timeout: float = 30,
    check: bool = True,
) -> subprocess.CompletedProcess[bytes]:
    command = [str(argument) for argument in arguments]
    record("$ " + " ".join(command))
    result = subprocess.run(
        command,
        cwd=cwd,
        env=command_environment(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
        timeout=timeout,
    )
    if result.stdout:
        record(result.stdout.decode("utf-8", errors="replace").rstrip())
    if result.stderr:
        record(result.stderr.decode("utf-8", errors="replace").rstrip())
    if check and result.returncode:
        raise RuntimeError(f"command exited {result.returncode}: {' '.join(command)}")
    return result


def git(repository: Path, *arguments: str) -> bytes:
    return run(["git", "--no-optional-locks", "-C", repository, *arguments]).stdout


def git_text(repository: Path, *arguments: str) -> str:
    return git(repository, *arguments).decode("utf-8", errors="replace").strip()


def git_paths(repository: Path, *arguments: str) -> set[str]:
    return {
        os.fsdecode(path)
        for path in git(repository, *arguments, "-z").split(b"\0")
        if path
    }


def create_fixture(repository: Path, temporary: Path) -> dict[str, Path]:
    worktrees = {
        "main": repository,
        "cli": temporary / "linked worktree CLI",
        "web": temporary / "linked worktree web",
        "empty": temporary / "linked worktree empty net diff",
    }
    run(["git", "init", "--quiet", "--initial-branch=main", repository])
    for key, value in (
        ("user.name", FIXTURE_AUTHOR),
        ("user.email", FIXTURE_EMAIL),
        ("core.hooksPath", os.devnull),
        ("core.autocrlf", "false"),
        ("commit.gpgsign", "false"),
    ):
        git(repository, "config", key, value)

    (repository / "changed.txt").write_text("baseline changed content\n", encoding="utf-8")
    (repository / "staged-new-base.txt").write_text("baseline\n", encoding="utf-8")
    (repository / "unstaged.txt").write_text("baseline unstaged content\n", encoding="utf-8")
    (repository / "deleted.txt").write_text("tracked file to delete\n", encoding="utf-8")
    (repository / "二进制 文件.bin").write_bytes(b"\x00\x01baseline\xff\x80\n")
    git(repository, "add", "--", ".")
    run(["git", "-C", repository, "commit", "--quiet", "-m", "create net patch fixture baseline"])

    for branch, path in (
        (CLI_BRANCH, worktrees["cli"]),
        (WEB_BRANCH, worktrees["web"]),
        (EMPTY_BRANCH, worktrees["empty"]),
    ):
        run(["git", "-C", repository, "worktree", "add", "--quiet", "-b", branch, path, "HEAD"])
        if branch == EMPTY_BRANCH:
            (path / "changed.txt").write_text("staged-only intermediate content\n", encoding="utf-8")
            git(path, "add", "--", "changed.txt")
            (path / "changed.txt").write_text("baseline changed content\n", encoding="utf-8")
            (path / "untracked-note.txt").write_text("untracked beside empty net diff\n", encoding="utf-8")
            continue
        (path / "changed.txt").write_text("staged version\n", encoding="utf-8")
        git(path, "add", "--", "changed.txt")
        (path / "changed.txt").write_text("final staged and unstaged version\n", encoding="utf-8")
        (path / "staged-new.txt").write_text("new tracked staged content\n", encoding="utf-8")
        git(path, "add", "--", "staged-new.txt")
        (path / "unstaged.txt").write_text("unstaged-only final content\n", encoding="utf-8")
        (path / "deleted.txt").unlink()
        (path / "二进制 文件.bin").write_bytes(b"\x00\xfechanged\x00\x81\n")
        (path / "untracked-note.txt").write_text("must never enter exported patch\n", encoding="utf-8")
    return worktrees


def index_path(repository: Path) -> Path:
    path = Path(git_text(repository, "rev-parse", "--git-path", "index"))
    return path if path.is_absolute() else repository / path


def content_digest(repository: Path) -> str:
    digest = hashlib.sha256()
    for current, directories, filenames in os.walk(repository, followlinks=False):
        current_path = Path(current)
        if current_path == repository:
            directories[:] = [name for name in directories if name != ".git"]
        directories.sort()
        filenames.sort()
        for name in directories + filenames:
            path = current_path / name
            relative = path.relative_to(repository).as_posix().encode("utf-8", errors="surrogateescape")
            metadata = path.lstat()
            digest.update(relative + b"\0" + f"{metadata.st_mode}\0".encode("ascii"))
            if path.is_symlink():
                digest.update(b"symlink\0" + os.fsencode(os.readlink(path)))
            elif path.is_file():
                digest.update(b"file\0")
                file_hash = hashlib.sha256()
                with path.open("rb") as stream:
                    for chunk in iter(lambda: stream.read(1024 * 1024), b""):
                        file_hash.update(chunk)
                digest.update(file_hash.digest())
            elif path.is_dir():
                digest.update(b"directory\0")
            else:
                digest.update(b"other\0")
    return digest.hexdigest()


def worktree_snapshot(repository: Path) -> dict[str, str]:
    return {
        "head": git_text(repository, "rev-parse", "HEAD"),
        "index_sha256": hashlib.sha256(index_path(repository).read_bytes()).hexdigest(),
        "status_sha256": hashlib.sha256(
            git(repository, "status", "--porcelain=v2", "--untracked-files=all", "-z")
        ).hexdigest(),
        "staged_diff_sha256": hashlib.sha256(git(repository, "diff", "--cached", "--binary")).hexdigest(),
        "unstaged_diff_sha256": hashlib.sha256(git(repository, "diff", "--binary")).hexdigest(),
        "files_sha256": content_digest(repository),
    }


def snapshots(worktrees: dict[str, Path]) -> dict[str, dict[str, str]]:
    return {label: worktree_snapshot(path) for label, path in worktrees.items()}


def reserve_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.bind(("127.0.0.1", 0))
        return int(listener.getsockname()[1])


def wait_for_server(server: subprocess.Popen[bytes], url: str, timeout: float = 20) -> None:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if server.poll() is not None:
            raise RuntimeError("Branchdock web server exited before becoming ready")
        try:
            with urlopen(url + "/", timeout=1) as response:
                if response.status == 200:
                    return
        except (OSError, URLError):
            time.sleep(0.15)
    raise RuntimeError("timed out waiting for Branchdock web server")


def redact_page(page: Any, source: str) -> None:
    page.evaluate(
        """source => {
          const replace = value => value.split(source).join('<temporary workspace>');
          const walker = document.createTreeWalker(document.documentElement, NodeFilter.SHOW_TEXT);
          let node;
          while ((node = walker.nextNode())) node.nodeValue = replace(node.nodeValue);
          for (const element of document.querySelectorAll('*')) {
            for (const attribute of Array.from(element.attributes)) {
              element.setAttribute(attribute.name, replace(attribute.value));
            }
          }
        }""",
        source,
    )


def apply_and_assert(
    patch: Path, target: Path, expected: dict[str, bytes | None]
) -> dict[str, bytes | None]:
    run(["git", "-C", target, "apply", "--check", "--binary", patch])
    run(["git", "-C", target, "apply", "--binary", patch])
    changed_paths = git_paths(target, "diff", "--name-only", "HEAD")
    untracked_paths = git_paths(target, "ls-files", "--others", "--exclude-standard")
    applied_paths = changed_paths | untracked_paths
    if applied_paths != EXPECTED_FILES:
        raise AssertionError(f"applied paths differ: {sorted(applied_paths)}")
    applied_contents: dict[str, bytes | None] = {}
    for relative, contents in expected.items():
        path = target / relative
        if contents is None:
            if path.exists():
                raise AssertionError(f"deleted file remains after apply: {relative}")
        elif not path.is_file() or path.read_bytes() != contents:
            raise AssertionError(f"unexpected final content after apply: {relative}")
        applied_contents[relative] = path.read_bytes() if path.is_file() else None
    if (target / "untracked-note.txt").exists():
        raise AssertionError("untracked source file unexpectedly exists in the clean apply target")
    return applied_contents


def tracked_net_statuses(repository: Path) -> dict[str, str]:
    fields = git(repository, "diff", "--name-status", "--no-renames", "-z", "HEAD").split(b"\0")
    if fields and fields[-1] == b"":
        fields.pop()
    if len(fields) % 2:
        raise AssertionError(f"unexpected Git name-status output: {fields!r}")
    return {
        os.fsdecode(fields[index + 1]): os.fsdecode(fields[index])
        for index in range(0, len(fields), 2)
    }


def name_status_diff(repository: Path, revision: str) -> dict[str, str]:
    fields = git(repository, "diff", "--name-status", "--no-renames", "-z", revision, "--", ".", ":(exclude)artifacts/**").split(b"\0")
    if fields and fields[-1] == b"":
        fields.pop()
    if len(fields) % 2:
        raise AssertionError(f"unexpected Git name-status output: {fields!r}")
    return {
        os.fsdecode(fields[index + 1]): os.fsdecode(fields[index])
        for index in range(0, len(fields), 2)
    }


def feature_base_commit(repository: Path) -> str:
    for reference in ("main", "origin/main"):
        result = run(["git", "-C", repository, "merge-base", "HEAD", reference], check=False)
        if result.returncode == 0:
            return result.stdout.decode("utf-8", errors="replace").strip()
    return git_text(repository, "rev-parse", "HEAD^")


def read_file_state(path: Path) -> tuple[str, bytes | None] | None:
    if not path.exists() and not path.is_symlink():
        return None
    metadata = path.lstat()
    if path.is_symlink():
        contents = os.fsencode(os.readlink(path))
    elif path.is_file():
        contents = path.read_bytes()
    else:
        raise AssertionError(f"unsupported changed file type: {path.name}")
    return (f"{metadata.st_mode & 0o7777:o}", contents)


def verify_parent_feature_patch(root: Path, artifact_dir: Path, temporary: Path) -> dict[str, Any]:
    parent = feature_base_commit(root)
    feature = git_text(root, "rev-parse", "HEAD")
    patch_path = artifact_dir / "parent-to-feature-code.patch"
    patch_result = subprocess.run(
        [
            "git",
            "-C",
            str(root),
            "diff",
            "--binary",
            "--full-index",
            parent,
            "--",
            ".",
            ":(exclude)artifacts/**",
        ],
        env=command_environment(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
        timeout=30,
    )
    if patch_result.returncode:
        raise RuntimeError("could not generate the parent-to-feature code patch")
    patch_bytes = patch_result.stdout
    if not patch_bytes:
        raise AssertionError("parent-to-feature code patch is empty")
    patch_path.write_bytes(patch_bytes)

    statuses = name_status_diff(root, parent)
    if not statuses:
        raise AssertionError("parent-to-feature code change list is empty")
    for relative in statuses:
        if Path(relative).is_absolute() or ".." in Path(relative).parts:
            raise AssertionError(f"unsafe repository path in feature diff: {relative!r}")

    apply_repository = temporary / "parent feature code apply"
    run(["git", "-C", root, "worktree", "add", "--quiet", "--detach", apply_repository, parent])
    try:
        run(["git", "-C", apply_repository, "apply", "--check", "--binary", patch_path])
        run(["git", "-C", apply_repository, "apply", "--binary", patch_path])
        added_paths = [relative for relative, status in statuses.items() if status == "A"]
        if added_paths:
            run(["git", "-C", apply_repository, "add", "--intent-to-add", "--", *added_paths])
        applied_statuses = name_status_diff(apply_repository, parent)
        if applied_statuses != statuses:
            raise AssertionError(
                "applied parent patch produced a different per-file status list: "
                f"expected={statuses!r}, actual={applied_statuses!r}"
            )

        files: list[dict[str, Any]] = []
        for relative, status in sorted(statuses.items()):
            source_state = read_file_state(root / relative)
            applied_state = read_file_state(apply_repository / relative)
            if source_state != applied_state:
                raise AssertionError(f"applied parent patch differs from working-tree file: {relative}")
            contents = source_state[1] if source_state is not None else None
            files.append(
                {
                    "path": relative,
                    "status": status,
                    "mode_octal": source_state[0] if source_state is not None else None,
                    "bytes": len(contents) if contents is not None else 0,
                    "sha256": hashlib.sha256(contents).hexdigest() if contents is not None else None,
                }
            )
    finally:
        run(["git", "-C", root, "worktree", "remove", "--force", apply_repository], check=False)

    numstat_output = git(root, "diff", "--numstat", parent, "--", ".", ":(exclude)artifacts/**").decode(
        "utf-8", errors="replace"
    )
    test_diff: list[dict[str, Any]] = []
    for line in numstat_output.splitlines():
        fields = line.split("\t", 2)
        if len(fields) == 3 and (
            fields[2].endswith("_test.go") or Path(fields[2]).name.startswith("smoke_")
        ):
            test_diff.append(
                {
                    "path": fields[2],
                    "added": fields[0],
                    "deleted": fields[1],
                    "status": statuses.get(fields[2]),
                    "kind": "go_test" if fields[2].endswith("_test.go") else "smoke_script",
                }
            )

    workflow_path = ".github/workflows/ci.yml"
    parent_workflow = git(root, "show", f"{parent}:{workflow_path}")
    current_workflow = (root / workflow_path).read_bytes()
    workflow_changed = parent_workflow != current_workflow
    workflow_numstat = git(root, "diff", "--numstat", parent, "--", ".github/workflows").decode(
        "utf-8", errors="replace"
    )
    workflow_diff = []
    for line in workflow_numstat.splitlines():
        fields = line.split("\t", 2)
        if len(fields) == 3:
            workflow_diff.append({"path": fields[2], "added": fields[0], "deleted": fields[1]})
    return {
        "parent_commit": parent,
        "feature_commit": feature,
        "patch": {
            "path": str(patch_path.relative_to(root)),
            "bytes": len(patch_bytes),
            "sha256": hashlib.sha256(patch_bytes).hexdigest(),
            "apply_check": "passed",
            "applied_statuses_match": True,
            "per_file_matches_source": True,
            "files": files,
        },
        "test_diff": test_diff,
        "workflow_audit": {
            "path": workflow_path,
            "changed_from_parent": workflow_changed,
            "parent_sha256": hashlib.sha256(parent_workflow).hexdigest(),
            "current_sha256": hashlib.sha256(current_workflow).hexdigest(),
            "diff": workflow_diff,
        },
    }


def file_application_report(
    applied: dict[str, bytes | None], statuses: dict[str, str]
) -> list[dict[str, Any]]:
    return [
        {
            "path": path,
            "status": statuses[path],
            "deleted": contents is None,
            "binary": contents is not None and b"\0" in contents,
            "sha256": hashlib.sha256(contents).hexdigest() if contents is not None else None,
            "bytes": len(contents) if contents is not None else 0,
        }
        for path, contents in sorted(applied.items())
    ]


def main() -> int:
    global LOG_STREAM, REDACT_ROOT
    root = Path(__file__).resolve().parents[1]
    run_id = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    artifact_dir = root / ARTIFACT_ROOT / run_id
    artifact_dir.mkdir(parents=True, exist_ok=False)
    log_path = artifact_dir / "smoke.log"
    LOG_STREAM = log_path.open("w", encoding="utf-8")
    temporary = Path(tempfile.mkdtemp(prefix="branchdock-net-patch-", dir=os.environ.get("TMPDIR", "/tmp")))
    REDACT_ROOT = str(temporary.resolve())
    repository = temporary / "fixture repo"
    cli_patch = artifact_dir / "cli-net.patch"
    web_patch = artifact_dir / "web-net.patch"
    report_path = artifact_dir / "smoke-report.json"
    report: dict[str, Any] = {
        "status": "running",
        "artifacts": {},
        "checks": [],
        "snapshots_before": {},
        "snapshots_after_cli": {},
        "snapshots_after_web": {},
        "exports_unchanged": {},
        "relative_head": {},
        "applied_files": {},
        "no_net_diff": {},
        "parent_feature": {},
    }
    worktrees: dict[str, Path] = {}
    before: dict[str, dict[str, str]] | None = None
    server: subprocess.Popen[bytes] | None = None
    server_log = None
    browser = None
    page = None
    failure: Exception | None = None
    screenshot_path = artifact_dir / "web-export.png"

    try:
        for executable in ("go", "git"):
            if shutil.which(executable) is None:
                raise RuntimeError(f"missing required executable: {executable}")
        try:
            from playwright.sync_api import Error as PlaywrightError
            from playwright.sync_api import expect, sync_playwright
        except ImportError:
            raise RuntimeError("Playwright Python package is required; this script does not install browsers") from None

        configured_browser = os.environ.get("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH", "").strip()
        if configured_browser and not Path(configured_browser).is_file():
            raise RuntimeError("PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH does not point to a file")

        repository.mkdir(parents=True)
        worktrees = create_fixture(repository, temporary)
        report["checks"].append("created clean baseline plus three real linked worktrees")
        build = run(["go", "build", "-o", temporary / "branchdock", "./cmd/branchdock"], cwd=root, timeout=180)
        binary = temporary / "branchdock"
        if build.returncode:
            raise RuntimeError("building branchdock failed")
        report["checks"].append("built the branchdock CLI from this checkout")

        before = snapshots(worktrees)
        report["snapshots_before"] = before
        run(
            [
                binary,
                "working-tree-patch",
                "export-net",
                "--root",
                worktrees["cli"],
                "--output",
                cli_patch,
            ],
            timeout=60,
        )
        if not cli_patch.is_file() or not cli_patch.read_bytes():
            raise AssertionError("CLI did not write a non-empty patch")

        for label in ("cli", "web"):
            statuses = tracked_net_statuses(worktrees[label])
            untracked = git_paths(worktrees[label], "ls-files", "--others", "--exclude-standard")
            if statuses != EXPECTED_STATUSES:
                raise AssertionError(f"{label} relative-to-HEAD statuses differ: {statuses}")
            if untracked != EXPECTED_UNTRACKED:
                raise AssertionError(f"{label} untracked file list differs: {sorted(untracked)}")
            report["relative_head"][label] = {
                "tracked_statuses": statuses,
                "untracked_files": sorted(untracked),
            }

        empty_cli_patch = temporary / "empty-net-diff.patch"
        empty_cli_output = run(
            [
                binary,
                "working-tree-patch",
                "export-net",
                "--root",
                worktrees["empty"],
                "--output",
                empty_cli_patch,
            ],
            timeout=60,
        )
        empty_cli_text = empty_cli_output.stdout.decode("utf-8", errors="replace")
        empty_cli_statuses = tracked_net_statuses(worktrees["empty"])
        empty_cli_untracked = git_paths(worktrees["empty"], "ls-files", "--others", "--exclude-standard")
        if empty_cli_statuses or empty_cli_untracked != EXPECTED_UNTRACKED:
            raise AssertionError(
                f"empty-net CLI fixture status differs: tracked={empty_cli_statuses}, untracked={sorted(empty_cli_untracked)}"
            )
        if "相对 HEAD 没有已跟踪文件净差异，无需导出补丁。" not in empty_cli_text:
            raise AssertionError("CLI omitted the no-net-diff guidance")
        if "未创建补丁文件。" not in empty_cli_text or empty_cli_patch.exists():
            raise AssertionError("CLI created a patch for an empty net diff")
        report["no_net_diff"]["cli"] = {
            "message": "相对 HEAD 没有已跟踪文件净差异，无需导出补丁。",
            "patch_created": False,
            "tracked_statuses": empty_cli_statuses,
            "untracked_files": sorted(empty_cli_untracked),
        }
        after_cli = snapshots(worktrees)
        report["snapshots_after_cli"] = after_cli
        report["exports_unchanged"]["cli"] = before == after_cli
        if before != after_cli:
            raise AssertionError("CLI export changed a source worktree")
        report["checks"].append("CLI export is byte-for-byte read-only across HEAD, index, diffs, status, and files")
        report["checks"].append("CLI reports no net patch for staged content restored to HEAD and preserves its untracked-file list")

        port = reserve_port()
        server_output_path = artifact_dir / "web-server.log"
        server_log = server_output_path.open("wb")
        server = subprocess.Popen(
            [binary, "web", "--root", repository, "--addr", f"127.0.0.1:{port}"],
            stdout=server_log,
            stderr=subprocess.STDOUT,
            env=command_environment(),
        )
        base_url = f"http://127.0.0.1:{port}"
        wait_for_server(server, base_url)

        with sync_playwright() as playwright:
            launch_options: dict[str, Any] = {"headless": True}
            if configured_browser:
                launch_options["executable_path"] = configured_browser
            try:
                browser = playwright.chromium.launch(**launch_options)
            except PlaywrightError as error:
                if "Executable doesn't exist" in str(error):
                    raise RuntimeError(
                        "Playwright Chromium is unavailable; set PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH "
                        "to an installed browser (the script will not install one)"
                    ) from None
                raise
            context = browser.new_context(accept_downloads=True, viewport={"width": 1440, "height": 1000})
            page = context.new_page()
            page_errors: list[str] = []
            console_errors: list[str] = []
            server_errors: list[str] = []
            page.on("pageerror", lambda error: page_errors.append(str(error)))
            page.on(
                "console",
                lambda message: console_errors.append(message.text) if message.type == "error" else None,
            )
            page.on(
                "response",
                lambda response: server_errors.append(f"HTTP {response.status} {response.url}")
                if response.status >= 500
                else None,
            )
            response = page.goto(base_url + "/", wait_until="domcontentloaded", timeout=20000)
            if response is None or response.status != 200:
                raise RuntimeError("web overview failed to load")
            expect(page.locator("#worktree-overview-status")).to_contain_text("共", timeout=20000)
            rows = page.locator("#worktree-overview-rows tr")
            expect(rows).to_have_count(4, timeout=20000)
            web_path = worktrees["web"].resolve()
            matching_rows = [
                row for row in rows.all()
                if row.locator("td").count() == 7
                and row.locator("td").nth(0).locator("code").inner_text().strip() == str(web_path)
            ]
            if len(matching_rows) != 1:
                visible_rows = [row.inner_text() for row in rows.all()]
                raise AssertionError(
                    f"expected one row for web linked worktree {web_path}, got {len(matching_rows)}; "
                    f"visible rows: {visible_rows}"
                )
            with page.expect_response(
                lambda item: "/api/worktrees/files?" in item.url
                and parse_qs(urlparse(item.url).query).get("path") == [str(web_path)]
            ) as files_response_info:
                matching_rows[0].get_by_role("button", name="查看未提交文件").click()
            if files_response_info.value.status != 200:
                raise RuntimeError("worktree file-list request failed")
            expect(page.locator("#worktree-files-status")).to_contain_text("已读取", timeout=15000)

            with page.expect_response(
                lambda item: "/api/worktrees/patch?" in item.url
                and parse_qs(urlparse(item.url).query).get("path") == [str(web_path)]
            ) as patch_response_info:
                with page.expect_download(timeout=20000) as download_info:
                    page.locator("#worktree-net-patch-export").click()
            patch_response = patch_response_info.value
            if patch_response.status != 200:
                raise RuntimeError(f"web net-patch request returned HTTP {patch_response.status}")
            download_info.value.save_as(str(web_patch))
            if not web_patch.is_file() or not web_patch.read_bytes():
                raise AssertionError("web UI did not save a non-empty patch download")
            metadata_header = patch_response.headers.get("x-branchdock-net-patch-metadata", "")
            if not metadata_header:
                raise AssertionError("web patch response omitted metadata header")
            metadata = json.loads(base64.urlsafe_b64decode(metadata_header + "=" * (-len(metadata_header) % 4)))
            if metadata.get("path") != str(web_path):
                raise AssertionError("web patch metadata refers to a different worktree")
            if {item.get("path") for item in metadata.get("files", [])} != EXPECTED_FILES:
                raise AssertionError(f"unexpected web metadata file list: {metadata.get('files')}")
            if "untracked-note.txt" not in metadata.get("untracked_files", []):
                raise AssertionError("web metadata did not report the excluded untracked file")
            expect(page.locator("#worktree-net-patch-result")).to_contain_text("净补丁已下载", timeout=10000)
            expect(page.locator("#worktree-files-status")).to_contain_text("源工作区未被修改", timeout=10000)

            download_events: list[str] = []
            page.on("download", lambda download: download_events.append(download.suggested_filename))
            empty_path = worktrees["empty"].resolve()
            empty_rows = [
                row for row in rows.all()
                if row.locator("td").count() == 7
                and row.locator("td").nth(0).locator("code").inner_text().strip() == str(empty_path)
            ]
            if len(empty_rows) != 1:
                raise AssertionError(f"expected one row for empty-net worktree, got {len(empty_rows)}")
            with page.expect_response(
                lambda item: "/api/worktrees/files?" in item.url
                and parse_qs(urlparse(item.url).query).get("path") == [str(empty_path)]
            ) as empty_files_response_info:
                empty_rows[0].get_by_role("button", name="查看未提交文件").click()
            if empty_files_response_info.value.status != 200:
                raise RuntimeError("empty-net worktree file-list request failed")
            expect(page.locator("#worktree-files-status")).to_contain_text("已读取", timeout=15000)
            download_events.clear()
            with page.expect_response(
                lambda item: "/api/worktrees/patch?" in item.url
                and parse_qs(urlparse(item.url).query).get("path") == [str(empty_path)]
            ) as empty_patch_response_info:
                page.locator("#worktree-net-patch-export").click()
            empty_patch_response = empty_patch_response_info.value
            if empty_patch_response.status != 200 or not empty_patch_response.headers.get("content-type", "").startswith(
                "application/json"
            ):
                raise AssertionError("empty-net web export did not return JSON metadata")
            empty_metadata = empty_patch_response.json()
            if (
                empty_metadata.get("path") != str(empty_path)
                or empty_metadata.get("empty") is not True
                or empty_metadata.get("files") != []
                or empty_metadata.get("untracked_files") != sorted(EXPECTED_UNTRACKED)
            ):
                raise AssertionError(f"unexpected empty-net web metadata: {empty_metadata}")
            expect(page.locator("#worktree-net-patch-result")).to_contain_text("净补丁为空", timeout=10000)
            expect(page.locator("#worktree-net-patch-result")).to_contain_text(
                "没有相对 HEAD 的跟踪文件改动。", timeout=10000
            )
            expect(page.locator("#worktree-files-status")).to_contain_text("无需导出补丁", timeout=10000)
            if download_events:
                raise AssertionError(f"empty-net web export unexpectedly triggered downloads: {download_events}")
            report["no_net_diff"]["web"] = {
                "empty": empty_metadata["empty"],
                "files": empty_metadata["files"],
                "untracked_files": empty_metadata["untracked_files"],
                "download_triggered": bool(download_events),
                "ui_messages": ["净补丁为空", "没有相对 HEAD 的跟踪文件改动。"],
            }
            report["checks"].append(
                "web export reports an empty net diff, preserves untracked metadata, renders guidance, and triggers no download"
            )
            redact_page(page, str(temporary.resolve()))
            page.screenshot(path=str(screenshot_path), full_page=True)
            if page_errors:
                raise AssertionError("browser page errors: " + "; ".join(page_errors))
            if console_errors:
                raise AssertionError("browser console errors: " + "; ".join(console_errors))
            if server_errors:
                raise AssertionError("browser HTTP 5xx responses: " + "; ".join(server_errors))
            context.close()
            browser.close()
            browser = None
        report["checks"].append(
            "real Playwright UI downloaded the linked-worktree net patch and rendered metadata without page errors, console.error, or HTTP 5xx"
        )

        after_web = snapshots(worktrees)
        report["snapshots_after_web"] = after_web
        report["exports_unchanged"]["web"] = before == after_web
        if before != after_web:
            raise AssertionError("web export changed a source worktree")
        report["checks"].append("web export is byte-for-byte read-only across HEAD, index, diffs, status, and files")

        cli_bytes = cli_patch.read_bytes()
        web_bytes = web_patch.read_bytes()
        if cli_bytes != web_bytes:
            raise AssertionError("CLI and web UI exported different patch bytes")
        if b"untracked-note.txt" in cli_bytes or b"must never enter exported patch" in cli_bytes:
            raise AssertionError("untracked file leaked into the exported net patch")
        if b"GIT binary patch" not in cli_bytes:
            raise AssertionError("binary file was not encoded in the exported patch")
        report["checks"].append("CLI and browser patch artifacts are byte-identical and omit untracked content")

        expected = {
            "changed.txt": b"final staged and unstaged version\n",
            "staged-new.txt": b"new tracked staged content\n",
            "unstaged.txt": b"unstaged-only final content\n",
            "deleted.txt": None,
            "二进制 文件.bin": b"\x00\xfechanged\x00\x81\n",
        }
        apply_cli = temporary / "apply CLI patch"
        apply_web = temporary / "apply web patch"
        for target in (apply_cli, apply_web):
            run(["git", "-C", repository, "worktree", "add", "--quiet", "--detach", target, "HEAD"])
        cli_applied = apply_and_assert(cli_patch, apply_cli, expected)
        web_applied = apply_and_assert(web_patch, apply_web, expected)
        if cli_applied != web_applied:
            raise AssertionError("CLI and web patches produced different applied file states")
        report["applied_files"] = {
            "cli": file_application_report(cli_applied, EXPECTED_STATUSES),
            "web": file_application_report(web_applied, EXPECTED_STATUSES),
        }
        report["checks"].append(
            "git apply --check and git apply reproduce identical per-file bytes, SHA-256, additions, modifications, and deletion in independent baseline worktrees"
        )

        report["parent_feature"] = verify_parent_feature_patch(root, artifact_dir, temporary)
        report["artifacts"]["parent_feature_patch"] = report["parent_feature"]["patch"]["path"]
        report["checks"].append(
            "parent-to-feature code diff applies cleanly and each added, modified, and deleted file matches the source bytes and mode"
        )
        report["checks"].append(
            "parent-to-feature test diffs and CI workflow hash are recorded for anti-evasion review"
        )

        report["patches"] = {
            "cli_sha256": hashlib.sha256(cli_bytes).hexdigest(),
            "web_sha256": hashlib.sha256(web_bytes).hexdigest(),
            "bytes": len(cli_bytes),
            "binary_payload_included": True,
        }
        report["status"] = "passed"
    except Exception as error:
        failure = error
        report["status"] = "failed"
        report["error"] = redact_text(f"{type(error).__name__}: {error}")
        if page is not None:
            try:
                redact_page(page, str(temporary.resolve()))
                page.screenshot(path=str(screenshot_path), full_page=True)
            except Exception:
                pass
    finally:
        if browser is not None:
            try:
                browser.close()
            except Exception:
                pass
        if server is not None:
            server.terminate()
            try:
                server.wait(timeout=5)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait(timeout=5)
        if server_log is not None:
            server_log.close()
        server_log_path = artifact_dir / "web-server.log"
        if server_log_path.exists():
            raw_server_log = server_log_path.read_text(encoding="utf-8", errors="replace")
            server_log_path.write_text(redact_text(raw_server_log), encoding="utf-8")
        if before is not None and worktrees:
            try:
                final = snapshots(worktrees)
                report["snapshots_final"] = final
                if final != before:
                    raise AssertionError("final source worktree state differs from initial snapshot")
                report["source_unchanged"] = final == before
            except Exception as error:
                if failure is None:
                    failure = error
                report["status"] = "failed"
                report["error"] = redact_text(f"{type(error).__name__}: {error}")
                report["source_unchanged"] = False
        report["artifacts"] = {
            "cli_patch": str(cli_patch.relative_to(root)) if cli_patch.exists() else None,
            "web_patch": str(web_patch.relative_to(root)) if web_patch.exists() else None,
            "parent_feature_patch": str((artifact_dir / "parent-to-feature-code.patch").relative_to(root))
            if (artifact_dir / "parent-to-feature-code.patch").exists()
            else None,
            "screenshot": str(screenshot_path.relative_to(root)) if screenshot_path.exists() else None,
            "server_log": str((artifact_dir / "web-server.log").relative_to(root)),
            "log": str(log_path.relative_to(root)),
        }
        if failure:
            record(f"FAILED: {report['error']}")
        else:
            record("PASSED: CLI and web net-patch export smoke checks")
        report_path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        record(f"report: {report_path.relative_to(root)}")
        shutil.rmtree(temporary, ignore_errors=True)
        LOG_STREAM.close()
        LOG_STREAM = None

    return 1 if failure else 0


if __name__ == "__main__":
    sys.exit(main())
