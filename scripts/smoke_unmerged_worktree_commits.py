#!/usr/bin/env python3
"""Verify unmerged worktree commits through the official CLI and web UI."""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import shutil
import socket
import subprocess
import tempfile
import time
from pathlib import Path
from typing import Any
from urllib.error import URLError
from urllib.parse import urlencode
from urllib.request import urlopen


FIXTURE_AUTHOR = "Branchdock Unmerged Worktree Smoke"
FIXTURE_EMAIL = "branchdock-unmerged-smoke@example.invalid"
BASE_BRANCH = "main"
ALTERNATE_BASE = "ahead"
MERGED_BRANCH = "merged"
DIVERGED_BRANCH = "diverged"
DIRTY_BRANCH = "dirty"
SUBJECTS = {
    "merged": "已合入分支：保留历史提交",
    "main": "主线独有提交：更新主线文件",
    "ahead": "工作区领先提交：增加领先文件",
    "diverged": "分叉工作区提交：增加分叉文件",
}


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
    result = subprocess.run(
        command,
        cwd=cwd,
        env=command_environment(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
        timeout=timeout,
    )
    if check and result.returncode:
        raise RuntimeError(
            f"命令退出码 {result.returncode}：{' '.join(command)}\n"
            f"{result.stderr.decode('utf-8', errors='replace')}"
        )
    return result


def git(repository: Path, *arguments: str) -> bytes:
    return run(["git", "--no-optional-locks", "-C", repository, *arguments]).stdout


def git_text(repository: Path, *arguments: str) -> str:
    return git(repository, *arguments).decode("utf-8", errors="replace").strip()


def commit(repository: Path, subject: str) -> str:
    run(["git", "-C", repository, "commit", "--quiet", "-m", subject])
    return git_text(repository, "rev-parse", "HEAD")


def create_fixture(repository: Path, temporary: Path) -> dict[str, Path]:
    worktrees = {
        "main": repository,
        "merged": temporary / "worktree merged",
        "ahead": temporary / "worktree ahead",
        "diverged": temporary / "worktree diverged",
        "dirty": temporary / "worktree dirty",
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

    (repository / "base.txt").write_text("公共基线\n", encoding="utf-8")
    git(repository, "add", "--", "base.txt")
    commit(repository, "公共基线：创建初始提交")
    base0 = git_text(repository, "rev-parse", "HEAD")

    run(["git", "-C", repository, "worktree", "add", "--quiet", "-b", MERGED_BRANCH, worktrees["merged"], base0])
    (worktrees["merged"] / "merged.txt").write_text("该提交已由主线合入\n", encoding="utf-8")
    git(worktrees["merged"], "add", "--", "merged.txt")
    commit(worktrees["merged"], SUBJECTS["merged"])
    run(["git", "-C", repository, "merge", "--quiet", "--no-ff", MERGED_BRANCH, "-m", "合入提交：合并 merged 分支"])

    (repository / "main-only.txt").write_text("主线独有文件\n", encoding="utf-8")
    git(repository, "add", "--", "main-only.txt")
    commit(repository, SUBJECTS["main"])

    run(["git", "-C", repository, "worktree", "add", "--quiet", "-b", ALTERNATE_BASE, worktrees["ahead"], "HEAD"])
    (worktrees["ahead"] / "ahead-only.txt").write_text("领先分支独有文件\n", encoding="utf-8")
    git(worktrees["ahead"], "add", "--", "ahead-only.txt")
    commit(worktrees["ahead"], SUBJECTS["ahead"])

    run(["git", "-C", repository, "worktree", "add", "--quiet", "-b", DIVERGED_BRANCH, worktrees["diverged"], base0])
    (worktrees["diverged"] / "diverged-only.txt").write_text("分叉分支独有文件\n", encoding="utf-8")
    git(worktrees["diverged"], "add", "--", "diverged-only.txt")
    commit(worktrees["diverged"], SUBJECTS["diverged"])

    run(["git", "-C", repository, "worktree", "add", "--quiet", "-b", DIRTY_BRANCH, worktrees["dirty"], "HEAD"])
    with (worktrees["dirty"] / "base.txt").open("a", encoding="utf-8") as stream:
        stream.write("工作区中的未提交跟踪改动\n")
    (worktrees["dirty"] / "untracked-note.txt").write_text("未跟踪文件内容\n", encoding="utf-8")
    return worktrees


def index_path(repository: Path) -> Path:
    path = Path(git_text(repository, "rev-parse", "--git-path", "index"))
    return path if path.is_absolute() else repository / path


def raw_worktree_files(repository: Path) -> dict[str, tuple[str, bytes | str]]:
    files: dict[str, tuple[str, bytes | str]] = {}
    for directory, directory_names, file_names in os.walk(repository, topdown=True, followlinks=False):
        current_directory = Path(directory)
        directory_names[:] = [
            name for name in directory_names
            if name != ".git" and not (current_directory / name).is_symlink()
        ]
        for name in sorted(file_names):
            path = current_directory / name
            relative = path.relative_to(repository)
            if path.is_symlink():
                files[relative.as_posix()] = ("symlink", os.readlink(path))
            elif path.is_file():
                files[relative.as_posix()] = ("file", path.read_bytes())
    return files


def worktree_snapshot(repository: Path) -> dict[str, Any]:
    index = index_path(repository)
    metadata = index.stat()
    return {
        "head": git_text(repository, "rev-parse", "HEAD"),
        "symbolic_head": git(repository, "symbolic-ref", "-q", "HEAD"),
        "refs": git(repository, "for-each-ref", "--format=%(refname)%00%(objectname)%00%(symref)"),
        "index_sha256": hashlib.sha256(index.read_bytes()).hexdigest(),
        "index_mtime_ns": metadata.st_mtime_ns,
        "status_v2": git(repository, "status", "--porcelain=v2", "--untracked-files=all", "-z"),
        "files": raw_worktree_files(repository),
    }


def all_worktree_snapshots(worktrees: dict[str, Path]) -> dict[str, dict[str, Any]]:
    return {label: worktree_snapshot(repository) for label, repository in worktrees.items()}


def parse_status(repository: Path) -> list[dict[str, Any]]:
    output = git(repository, "status", "--porcelain=v1", "--untracked-files=all", "-z")
    expected: list[dict[str, Any]] = []
    for record in output.split(b"\0"):
        if len(record) < 3:
            continue
        status = record[:2].decode("ascii")
        expected.append(
            {
                "path": os.fsdecode(record[3:]),
                "status": status,
                "staged": status[0] not in " ?",
                "unstaged": status[1] != " ",
                "untracked": status == "??",
            }
        )
    return expected


def oracle(repository: Path, worktree: Path, base: str) -> dict[str, Any]:
    counts = git_text(worktree, "rev-list", "--left-right", "--count", f"{base}...HEAD").split()
    if len(counts) != 2:
        raise AssertionError(f"Git returned invalid ahead/behind counts for {worktree}")
    behind, ahead = map(int, counts)
    log = git(worktree, "log", "--no-decorate", "--no-notes", "--format=%H%x00%s", "-z", f"{base}..HEAD")
    fields = log.split(b"\0") if log else []
    if fields and fields[-1] == b"":
        fields.pop()
    if len(fields) % 2:
        raise AssertionError(f"Git returned invalid commit summaries for {worktree}")
    commits = [
        {"hash": fields[index].decode("ascii"), "subject": fields[index + 1].decode("utf-8")}
        for index in range(0, len(fields), 2)
    ]
    files = parse_status(worktree)
    return {
        "base_ref": base,
        "head": git_text(worktree, "rev-parse", "HEAD"),
        "ahead": ahead,
        "behind": behind,
        "ahead_commits": commits,
        "uncommitted_files": files,
        "changes": len(files),
        "dirty": bool(files),
    }


def expected_by_branch(worktrees: dict[str, Path], base: str) -> dict[str, dict[str, Any]]:
    repository = worktrees["main"]
    expected: dict[str, dict[str, Any]] = {}
    for label, path in worktrees.items():
        info = oracle(repository, path, base)
        info["branch"] = "main" if label == "main" else label
        expected[label] = info
    return expected


def assert_worktree_payload(payload: Any, expected: dict[str, dict[str, Any]], worktrees: dict[str, Path], base: str) -> None:
    if not isinstance(payload, list):
        raise AssertionError(f"worktree comparison should be an array, got {type(payload).__name__}")
    by_path = {item.get("path"): item for item in payload if isinstance(item, dict)}
    if set(by_path) != {str(path) for path in worktrees.values()}:
        raise AssertionError(f"returned worktree paths differ: {sorted(by_path)}")

    for label, path in worktrees.items():
        item = by_path[str(path)]
        oracle_item = expected[label]
        for field in ("ahead", "behind", "changes", "dirty", "base_ref"):
            if item.get(field) != oracle_item[field]:
                raise AssertionError(f"{label} {field}={item.get(field)!r}, expected {oracle_item[field]!r}")
        if item.get("branch") != oracle_item["branch"]:
            raise AssertionError(f"{label} branch={item.get('branch')!r}, expected {oracle_item['branch']!r}")
        actual_commits = item.get("ahead_commits", [])
        if actual_commits != oracle_item["ahead_commits"]:
            raise AssertionError(f"{label} ahead commits differ from Git oracle: {actual_commits!r}")
        actual_files = item.get("uncommitted_files", [])
        if actual_files != oracle_item["uncommitted_files"]:
            raise AssertionError(f"{label} uncommitted files differ from Git oracle: {actual_files!r}")


def assert_browser_comparisons(page: Any, expected: dict[str, dict[str, Any]], worktrees: dict[str, Path], base: str) -> None:
    expected_status = f"已按 {base} 比较 {len(worktrees)} 个工作区。"
    page.wait_for_function(
        "expected => document.querySelector('#unmerged-worktree-commits-status')?.textContent === expected",
        arg=expected_status,
        timeout=20000,
    )
    selected_base = page.locator("#unmerged-worktree-commits-base").input_value()
    if selected_base != base:
        raise AssertionError(f"browser selected base {selected_base!r}, expected {base!r}")

    rows = page.locator("#worktree-overview-rows tr")
    page.wait_for_function(
        "expected => document.querySelectorAll('#worktree-overview-rows tr').length === expected",
        arg=len(worktrees),
        timeout=20000,
    )
    rows_by_path: dict[str, Any] = {}
    for index in range(rows.count()):
        row = rows.nth(index)
        cells = row.locator("td")
        if cells.count() != 7:
            raise AssertionError(f"browser worktree row has {cells.count()} cells, expected 7")
        rows_by_path[cells.nth(0).inner_text()] = row
    if set(rows_by_path) != {str(path) for path in worktrees.values()}:
        raise AssertionError(f"browser worktree paths differ: {sorted(rows_by_path)}")

    for label, path in worktrees.items():
        item = expected[label]
        row = rows_by_path[str(path)]
        branch = "main" if label == "main" else label
        rendered_branch = row.locator("td").nth(1).inner_text()
        if rendered_branch != branch:
            raise AssertionError(f"browser branch for {label} is {rendered_branch!r}, expected {branch!r}")

        comparison_cell = row.locator("td").nth(4)
        counts = f"领先 {item['ahead']} · 落后 {item['behind']}"
        if counts not in comparison_cell.inner_text():
            raise AssertionError(f"browser {label} counts omitted {counts!r}: {comparison_cell.inner_text()!r}")

        details = comparison_cell.locator("details")
        summary = details.locator("summary")
        expected_summary = f"详情（{len(item['ahead_commits'])} 个基准分支不可达的提交，{len(item['uncommitted_files'])} 个未提交文件）"
        if summary.inner_text() != expected_summary:
            raise AssertionError(f"browser {label} detail summary is {summary.inner_text()!r}, expected {expected_summary!r}")
        if not details.evaluate("element => element.open"):
            summary.click()

        sections = details.locator("section")
        if sections.count() != 2:
            raise AssertionError(f"browser {label} details has {sections.count()} sections, expected commit and file lists")
        commit_items = sections.nth(0).locator("li")
        if commit_items.count() != len(item["ahead_commits"]):
            raise AssertionError(f"browser {label} lists {commit_items.count()} commits, expected {len(item['ahead_commits'])}")
        for index, commit_item in enumerate(item["ahead_commits"]):
            rendered_commit = commit_items.nth(index)
            hash_node = rendered_commit.locator("code")
            if hash_node.inner_text() != commit_item["hash"][:12] or hash_node.get_attribute("title") != commit_item["hash"]:
                raise AssertionError(f"browser {label} commit hash differs from Git oracle: {rendered_commit.inner_text()!r}")
            if commit_item["subject"] not in rendered_commit.inner_text():
                raise AssertionError(f"browser {label} omitted commit subject {commit_item['subject']!r}")

        file_items = sections.nth(1).locator("li")
        if file_items.count() != len(item["uncommitted_files"]):
            raise AssertionError(f"browser {label} lists {file_items.count()} files, expected {len(item['uncommitted_files'])}")
        for index, file_item in enumerate(item["uncommitted_files"]):
            rendered_file = file_items.nth(index)
            if rendered_file.locator("code").inner_text() != file_item["path"]:
                raise AssertionError(f"browser {label} file path differs from Git oracle: {rendered_file.inner_text()!r}")


def redact_text(value: str, replacements: dict[str, str]) -> str:
    for source, replacement in sorted(replacements.items(), key=lambda item: len(item[0]), reverse=True):
        value = value.replace(source, replacement)
    return value


def redact_value(value: Any, replacements: dict[str, str]) -> Any:
    if isinstance(value, str):
        return redact_text(value, replacements)
    if isinstance(value, list):
        return [redact_value(item, replacements) for item in value]
    if isinstance(value, dict):
        return {key: redact_value(item, replacements) for key, item in value.items()}
    return value


def redact_browser_page(page: Any, replacements: dict[str, str]) -> None:
    entries = sorted(
        [[source, replacement] for source, replacement in replacements.items()],
        key=lambda item: len(item[0]),
        reverse=True,
    )
    page.evaluate(
        """(entries) => {
          const replace = value => entries.reduce(
            (result, [source, replacement]) => result.split(source).join(replacement), value
          );
          const walker = document.createTreeWalker(document.documentElement, NodeFilter.SHOW_TEXT);
          let node;
          while ((node = walker.nextNode())) node.nodeValue = replace(node.nodeValue);
          for (const element of document.querySelectorAll('*')) {
            for (const attribute of Array.from(element.attributes)) {
              element.setAttribute(attribute.name, replace(attribute.value));
            }
          }
        }""",
        entries,
    )
    serialized = page.locator("html").evaluate("element => element.outerHTML")
    if any(source in serialized for source in replacements):
        raise AssertionError("screenshot page still contains a temporary absolute path after redaction")


def reserve_local_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.bind(("127.0.0.1", 0))
        return int(listener.getsockname()[1])


def wait_for_server(server: subprocess.Popen[bytes], base_url: str) -> None:
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        if server.poll() is not None:
            raise RuntimeError(f"Branchdock web server exited with code {server.returncode}")
        try:
            with urlopen(base_url + "/", timeout=1) as response:
                if response.status == 200:
                    return
        except (OSError, URLError):
            time.sleep(0.1)
    raise RuntimeError("Branchdock web server did not become ready")


def fetch_json(url: str) -> Any:
    with urlopen(url, timeout=15) as response:
        if response.status != 200:
            raise AssertionError(f"HTTP request returned status {response.status}: {url}")
        return json.loads(response.read().decode("utf-8"))


def main() -> int:
    parser = argparse.ArgumentParser(description="Verify unmerged worktree commits through CLI and web UI")
    parser.add_argument("--output-dir", type=Path, help="directory for captured CLI output, screenshot, and report")
    arguments = parser.parse_args()

    project_root = Path(__file__).resolve().parents[1]
    output_dir = arguments.output_dir.expanduser().resolve() if arguments.output_dir else Path(
        tempfile.mkdtemp(prefix="branchdock-unmerged-worktree-commits-artifacts-")
    )
    output_dir.mkdir(parents=True, exist_ok=True)
    report_path = output_dir / "smoke-report.json"
    screenshot_path = output_dir / "unmerged-worktree-commits.png"
    text_output_path = output_dir / "cli-main.txt"
    json_output_path = output_dir / "cli-main.json"
    result: dict[str, Any] = {"status": "running", "checks": [], "screenshots": [], "read_only_verified": False}
    server: subprocess.Popen[bytes] | None = None
    server_log = None
    browser = None
    failure: Exception | None = None

    with tempfile.TemporaryDirectory(prefix="branchdock-unmerged-worktree-commits-") as temporary_name:
        temporary = Path(temporary_name).resolve()
        repository = temporary / "fixture repository"
        binary = temporary / "branchdock"
        worktrees: dict[str, Path] = {}
        replacements: dict[str, str] = {str(temporary): "<temporary>", str(repository): "<main-worktree>"}
        try:
            missing = [name for name in ("git", "go") if shutil.which(name) is None]
            if missing:
                raise RuntimeError("missing required commands: " + ", ".join(missing))
            try:
                from playwright.sync_api import Error as PlaywrightError
                from playwright.sync_api import sync_playwright
            except ImportError:
                raise RuntimeError("Playwright Python package is unavailable; this script does not install packages or browsers") from None

            os.environ.setdefault("PLAYWRIGHT_BROWSERS_PATH", "/root/.cache/ms-playwright")
            worktrees = create_fixture(repository, temporary)
            replacements.update({str(path): f"<worktree-{label}>" for label, path in worktrees.items() if label != "main"})
            build = run(["go", "build", "-o", binary, "."], cwd=project_root, timeout=120)
            if build.returncode:
                raise RuntimeError("failed to build Branchdock: " + build.stderr.decode("utf-8", errors="replace"))
            before = all_worktree_snapshots(worktrees)
            result["checks"].append("created merged, ahead, diverged, and dirty linked worktrees and captured Git state")

            expected_main = expected_by_branch(worktrees, BASE_BRANCH)
            result["scenario_matrix"] = {
                "comparison_base": BASE_BRANCH,
                "cases": [
                    {
                        "case": "全部合入",
                        "worktree": "merged",
                        "branch": expected_main["merged"]["branch"],
                        "ahead": expected_main["merged"]["ahead"],
                        "behind": expected_main["merged"]["behind"],
                        "unmerged_commits": expected_main["merged"]["ahead_commits"],
                        "uncommitted_files": expected_main["merged"]["uncommitted_files"],
                    },
                    {
                        "case": "仅领先",
                        "worktree": "ahead",
                        "branch": expected_main["ahead"]["branch"],
                        "ahead": expected_main["ahead"]["ahead"],
                        "behind": expected_main["ahead"]["behind"],
                        "unmerged_commits": expected_main["ahead"]["ahead_commits"],
                        "uncommitted_files": expected_main["ahead"]["uncommitted_files"],
                    },
                    {
                        "case": "双方分叉",
                        "worktree": "diverged",
                        "branch": expected_main["diverged"]["branch"],
                        "ahead": expected_main["diverged"]["ahead"],
                        "behind": expected_main["diverged"]["behind"],
                        "unmerged_commits": expected_main["diverged"]["ahead_commits"],
                        "uncommitted_files": expected_main["diverged"]["uncommitted_files"],
                    },
                    {
                        "case": "未提交文件",
                        "worktree": "dirty",
                        "branch": expected_main["dirty"]["branch"],
                        "ahead": expected_main["dirty"]["ahead"],
                        "behind": expected_main["dirty"]["behind"],
                        "unmerged_commits": expected_main["dirty"]["ahead_commits"],
                        "uncommitted_files": expected_main["dirty"]["uncommitted_files"],
                    },
                ],
            }
            cli_json = run([binary, "unmerged-worktree-commits", "--repo", repository, "--base", BASE_BRANCH, "--json"])
            cli_payload = json.loads(cli_json.stdout.decode("utf-8"))
            assert_worktree_payload(cli_payload, expected_main, worktrees, BASE_BRANCH)
            cli_text_result = run([binary, "unmerged-worktree-commits", "--repo", repository, "--base", BASE_BRANCH])
            cli_text = cli_text_result.stdout.decode("utf-8", errors="replace")
            for label, item in expected_main.items():
                for expected_text in (item["branch"], str(item["ahead"]), str(item["behind"])):
                    if expected_text not in cli_text:
                        raise AssertionError(f"CLI text output omitted {expected_text!r}: {cli_text}")
                for commit_item in item["ahead_commits"]:
                    if commit_item["hash"] not in cli_text or commit_item["subject"] not in cli_text:
                        raise AssertionError(f"CLI text output omitted commit {commit_item!r}")
            for file_name in ("base.txt", "untracked-note.txt"):
                if file_name not in cli_text:
                    raise AssertionError(f"CLI text output omitted dirty file {file_name!r}")
            redacted_cli_text = redact_text(cli_text, replacements)
            redacted_cli_payload = redact_value(cli_payload, replacements)
            text_output_path.write_text(redacted_cli_text, encoding="utf-8")
            json_output_path.write_text(json.dumps(redacted_cli_payload, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
            if all_worktree_snapshots(worktrees) != before:
                raise AssertionError("CLI query changed worktree state")
            result["cli_output"] = {
                "text_file": text_output_path.name,
                "json_file": json_output_path.name,
                "text": redacted_cli_text,
            }
            result["checks"].append("CLI JSON and text match independent Git ahead/behind, commit, and dirty-file data")

            port = reserve_local_port()
            server_log = tempfile.TemporaryFile()
            server = subprocess.Popen(
                [binary, "web", "--root", repository, "--addr", f"127.0.0.1:{port}"],
                stdout=server_log,
                stderr=subprocess.STDOUT,
                env=command_environment(),
            )
            base_url = f"http://127.0.0.1:{port}"
            wait_for_server(server, base_url)
            api_path = "/api/worktrees/unmerged-commits?" + urlencode({"base": BASE_BRANCH})
            api_payload = fetch_json(base_url + api_path)
            assert_worktree_payload(api_payload, expected_main, worktrees, BASE_BRANCH)
            expected_alternate = expected_by_branch(worktrees, ALTERNATE_BASE)
            alternate_payload = fetch_json(base_url + "/api/worktrees/unmerged-commits?" + urlencode({"base": ALTERNATE_BASE}))
            assert_worktree_payload(alternate_payload, expected_alternate, worktrees, ALTERNATE_BASE)
            if all_worktree_snapshots(worktrees) != before:
                raise AssertionError("HTTP API query changed worktree state")
            result["api"] = {"route": "/api/worktrees/unmerged-commits", "bases": [BASE_BRANCH, ALTERNATE_BASE]}
            result["checks"].append("HTTP API returns oracle-matching comparisons for main and alternate base branches")

            page_errors: list[str] = []
            console_errors: list[str] = []
            server_errors: list[str] = []
            with sync_playwright() as playwright:
                try:
                    browser = playwright.chromium.launch(headless=True)
                except PlaywrightError as error:
                    raise RuntimeError("could not launch an installed Playwright Chromium browser") from error
                page = browser.new_page(viewport={"width": 1440, "height": 1100}, device_scale_factor=1)
                page.on("pageerror", lambda error: page_errors.append(str(error)))
                page.on("console", lambda message: console_errors.append(message.text) if message.type == "error" else None)
                page.on(
                    "response",
                    lambda response: server_errors.append(f"HTTP {response.status} {response.url}")
                    if response.status >= 500
                    else None,
                )
                response = page.goto(base_url + "/", wait_until="domcontentloaded", timeout=20000)
                if response is None or response.status != 200:
                    raise AssertionError("Branchdock web home page failed to load")

                page.locator("#unmerged-worktree-commits").wait_for(timeout=20000)
                assert_browser_comparisons(page, expected_main, worktrees, BASE_BRANCH)
                result["checks"].append("browser renders oracle-matching main comparison rows, counts, commits, and dirty files")

                base_selector = page.locator("#unmerged-worktree-commits-base")
                alternate_url = base_url + "/api/worktrees/unmerged-commits?" + urlencode({"base": ALTERNATE_BASE})
                with page.expect_response(lambda item: item.url == alternate_url, timeout=20000) as alternate_response_info:
                    base_selector.select_option(ALTERNATE_BASE)
                if alternate_response_info.value.status != 200:
                    raise AssertionError(f"browser alternate-base request returned HTTP {alternate_response_info.value.status}")
                assert_browser_comparisons(page, expected_alternate, worktrees, ALTERNATE_BASE)

                refresh_url = base_url + "/api/worktrees/unmerged-commits?" + urlencode({"base": ALTERNATE_BASE})
                with page.expect_response(lambda item: item.url == refresh_url, timeout=20000) as refresh_response_info:
                    page.locator("#unmerged-worktree-commits-refresh").click()
                if refresh_response_info.value.status != 200:
                    raise AssertionError(f"browser refresh request returned HTTP {refresh_response_info.value.status}")
                assert_browser_comparisons(page, expected_alternate, worktrees, ALTERNATE_BASE)
                if page_errors:
                    raise AssertionError("page JavaScript errors: " + "; ".join(page_errors))
                if console_errors:
                    raise AssertionError("browser console errors: " + "; ".join(console_errors))
                if server_errors:
                    raise AssertionError("browser HTTP 5xx responses: " + "; ".join(server_errors))
                result["checks"].append("browser switches from main to ahead, refreshes ahead, and has no pageerror, console.error, or HTTP 5xx")
                with page.expect_response(lambda item: item.url.endswith("?base=main"), timeout=20000) as main_response_info:
                    base_selector.select_option(BASE_BRANCH)
                if main_response_info.value.status != 200:
                    raise AssertionError(f"browser main-base request returned HTTP {main_response_info.value.status}")
                assert_browser_comparisons(page, expected_main, worktrees, BASE_BRANCH)
                redact_browser_page(page, replacements)
                page.locator("section.worktree-overview details.unmerged-worktree-detail").evaluate_all(
                    "details => details.forEach(detail => detail.open = true)"
                )
                page.locator("section.worktree-overview").screenshot(path=str(screenshot_path), animations="disabled")
                result["screenshots"].append(screenshot_path.name)
                result["screenshot_base"] = BASE_BRANCH
                browser.close()
                browser = None

            if all_worktree_snapshots(worktrees) != before:
                raise AssertionError("browser query changed worktree state")
            result["read_only_verified"] = True
            result["checks"].append("CLI, HTTP, and browser queries preserve HEAD, refs, index, status, and raw files")
        except Exception as error:
            failure = error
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
            result["status"] = "failed" if failure else "passed"
            if failure is not None:
                result["error"] = str(failure).replace(str(temporary), "<temporary>")
            for key in ("cli_output",):
                if key in result and isinstance(result[key], dict) and "text" in result[key]:
                    result[key]["text"] = result[key]["text"].replace(str(temporary), "<temporary>")
            if text_output_path.exists():
                text_output_path.write_text(text_output_path.read_text(encoding="utf-8").replace(str(temporary), "<temporary>"), encoding="utf-8")
            report_path.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    print(f"report: {report_path}")
    if result["screenshots"]:
        print(f"screenshot: {screenshot_path}")
    if failure:
        print(f"failed: {result['error']}")
        return 1
    print("passed: CLI, API, browser, and read-only checks completed")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
