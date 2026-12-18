#!/usr/bin/env python3
"""通过正式 CLI 检查工作区列表，并确认查询不改变 Git 状态。"""

from __future__ import annotations

import os
import shlex
import shutil
import stat
import subprocess
import sys
import tempfile
from pathlib import Path
from typing import Any


FIXTURE_AUTHOR = "Branchdock Functional CI Recovery Smoke"
FIXTURE_EMAIL = "branchdock-functional-ci@example.invalid"
STALE_TIME_NS = 946684800_000_000_000


def report(message: str = "") -> None:
    print(message, flush=True)


def display_bytes(value: bytes) -> str:
    text = value.decode("utf-8", errors="backslashreplace")
    if any(ord(character) < 32 and character not in "\n\r\t" for character in text):
        return repr(text)
    return text.rstrip("\n") or "<empty>"


def execute(
    arguments: list[str | Path],
    *,
    cwd: Path | None = None,
    environment: dict[str, str] | None = None,
    check: bool = True,
) -> subprocess.CompletedProcess[bytes]:
    command = [str(argument) for argument in arguments]
    result = subprocess.run(
        command,
        cwd=cwd,
        env=environment,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    report("$ " + shlex.join(command))
    if cwd is not None:
        report("cwd: " + str(cwd))
    report(f"exit code: {result.returncode}")
    report("stdout: " + display_bytes(result.stdout))
    report("stderr: " + display_bytes(result.stderr))
    if check and result.returncode:
        raise RuntimeError(
            f"命令失败，退出码 {result.returncode}：{shlex.join(command)}"
        )
    return result


def command_environment(home: Path) -> dict[str, str]:
    environment = {
        key: value for key, value in os.environ.items() if not key.startswith("GIT_")
    }
    environment.update(
        {
            "HOME": str(home),
            "XDG_CONFIG_HOME": str(home / ".config"),
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_TERMINAL_PROMPT": "0",
            "GIT_OPTIONAL_LOCKS": "0",
            "GIT_ALLOW_PROTOCOL": "",
            "GIT_NO_LAZY_FETCH": "1",
            "GIT_AUTHOR_NAME": FIXTURE_AUTHOR,
            "GIT_AUTHOR_EMAIL": FIXTURE_EMAIL,
            "GIT_COMMITTER_NAME": FIXTURE_AUTHOR,
            "GIT_COMMITTER_EMAIL": FIXTURE_EMAIL,
        }
    )
    return environment


def git(
    executable: str,
    worktree: Path,
    *arguments: str,
    environment: dict[str, str],
    check: bool = True,
) -> bytes:
    result = execute(
        [
            executable,
            "--no-optional-locks",
            "-c",
            "diff.autoRefreshIndex=false",
            "-C",
            worktree,
            *arguments,
        ],
        environment=environment,
        check=check,
    )
    return result.stdout


def git_text(
    executable: str,
    worktree: Path,
    *arguments: str,
    environment: dict[str, str],
) -> str:
    return git(executable, worktree, *arguments, environment=environment).decode(
        "utf-8"
    ).strip()


def working_tree_files(worktree: Path) -> dict[str, tuple[Any, ...]]:
    files: dict[str, tuple[Any, ...]] = {}
    for current, directories, filenames in os.walk(worktree, followlinks=False):
        current_path = Path(current)
        if current_path == worktree:
            directories[:] = [name for name in directories if name != ".git"]
            filenames = [name for name in filenames if name != ".git"]
        for name in sorted(directories + filenames):
            path = current_path / name
            metadata = path.lstat()
            relative = str(path.relative_to(worktree))
            mode = stat.S_IMODE(metadata.st_mode)
            if path.is_symlink():
                files[relative] = ("symlink", mode, os.readlink(path))
            elif path.is_file():
                files[relative] = ("file", mode, path.read_bytes())
            elif path.is_dir():
                files[relative] = ("directory", mode)
            else:
                files[relative] = ("other", mode, metadata.st_size)
    return files


def repository_state(
    executable: str,
    repository: Path,
    worktrees: list[Path],
    environment: dict[str, str],
) -> dict[str, Any]:
    state: dict[str, Any] = {}
    original_indexes: dict[Path, tuple[bytes, int]] = {}
    for worktree in worktrees:
        git_directory = Path(
            git_text(
                executable,
                worktree,
                "rev-parse",
                "--absolute-git-dir",
                environment=environment,
            )
        )
        index_path = git_directory / "index"
        index_metadata = index_path.stat()
        index_bytes = index_path.read_bytes()
        original_indexes[index_path] = (index_bytes, index_metadata.st_mtime_ns)
        state[str(worktree)] = {
            "index_bytes": index_bytes,
            "index_mtime_ns": index_metadata.st_mtime_ns,
            "head_file": (git_directory / "HEAD").read_bytes(),
            "head": git(executable, worktree, "rev-parse", "HEAD", environment=environment),
            "references": git(
                executable,
                worktree,
                "for-each-ref",
                "--sort=refname",
                "--format=%(refname)%00%(objectname)%00%(symref)",
                environment=environment,
            ),
            "status": git(
                executable,
                worktree,
                "status",
                "--porcelain=v2",
                "-z",
                "--untracked-files=all",
                environment=environment,
            ),
            "staged_diff": git(
                executable,
                worktree,
                "-c",
                "diff.autoRefreshIndex=false",
                "diff",
                "--cached",
                "--binary",
                "--full-index",
                "--no-ext-diff",
                "--no-textconv",
                environment=environment,
            ),
            "unstaged_diff": git(
                executable,
                worktree,
                "-c",
                "diff.autoRefreshIndex=false",
                "diff",
                "--binary",
                "--full-index",
                "--no-ext-diff",
                "--no-textconv",
                environment=environment,
            ),
            "working_tree_files": working_tree_files(worktree),
        }
    state["worktree_list"] = git(
        executable,
        repository,
        "worktree",
        "list",
        "--porcelain",
        "-z",
        environment=environment,
    )
    for index_path, (index_bytes, index_mtime_ns) in original_indexes.items():
        metadata = index_path.stat()
        if index_path.read_bytes() != index_bytes or metadata.st_mtime_ns != index_mtime_ns:
            raise AssertionError(f"状态快照命令改写了 Git 索引：{index_path}")
    return state


def assert_unchanged(
    before: dict[str, Any], after: dict[str, Any], worktrees: list[Path]
) -> None:
    for worktree in worktrees:
        key = str(worktree)
        changed = [
            component
            for component in before[key]
            if before[key][component] != after[key][component]
        ]
        if changed:
            raise AssertionError(
                f"CLI 改变了 {worktree} 的 Git 状态：{', '.join(changed)}"
            )
    if before["worktree_list"] != after["worktree_list"]:
        raise AssertionError("CLI 改变了关联工作树清单")


def configure_fixture(
    executable: str,
    repository: Path,
    linked: Path,
    environment: dict[str, str],
) -> None:
    execute(
        [executable, "init", "--quiet", "--initial-branch=main", repository],
        environment=environment,
    )
    for key, value in (
        ("user.name", FIXTURE_AUTHOR),
        ("user.email", FIXTURE_EMAIL),
        ("core.hooksPath", os.devnull),
        ("core.fsmonitor", "false"),
        ("core.untrackedCache", "false"),
        ("diff.autoRefreshIndex", "true"),
    ):
        execute(
            [executable, "-C", repository, "config", key, value],
            environment=environment,
        )

    for name in ("clean.txt", "staged.txt", "unstaged.txt"):
        (repository / name).write_text(f"baseline {name}\n", encoding="utf-8")
    execute(
        [executable, "-C", repository, "add", "--", "clean.txt", "staged.txt", "unstaged.txt"],
        environment=environment,
    )
    execute(
        [executable, "-C", repository, "commit", "--quiet", "-m", "建立隔离冒烟测试基础提交"],
        environment=environment,
    )
    execute(
        [executable, "-C", repository, "worktree", "add", "--quiet", "-b", "feature/smoke", linked],
        environment=environment,
    )

    (linked / "staged.txt").write_text("staged change\n", encoding="utf-8")
    git(executable, linked, "add", "--", "staged.txt", environment=environment)
    (linked / "unstaged.txt").write_text("unstaged change\n", encoding="utf-8")
    (linked / "untracked.txt").write_text("untracked change\n", encoding="utf-8")

    for worktree in (repository, linked):
        os.utime(worktree / "clean.txt", ns=(STALE_TIME_NS, STALE_TIME_NS))
        git_directory = Path(
            git_text(
                executable,
                worktree,
                "rev-parse",
                "--absolute-git-dir",
                environment=environment,
            )
        )
        os.utime(git_directory / "index", ns=(STALE_TIME_NS, STALE_TIME_NS))


def assert_cli_output(output: str, repository: Path, linked: Path) -> None:
    for expected in ("标记", "分支", "未提交", "路径"):
        if expected not in output:
            raise AssertionError(f"CLI 输出缺少表格字段 {expected!r}：\n{output}")
    expected_rows = (
        (repository, ("主工作区", "main", "无")),
        (linked, ("当前工作区", "feature/smoke", "有")),
    )
    for path, expected in expected_rows:
        rows = [line for line in output.splitlines() if str(path) in line]
        if not rows:
            raise AssertionError(f"CLI 输出缺少工作区路径 {path}：\n{output}")
        for value in expected:
            if value not in rows[0]:
                raise AssertionError(
                    f"CLI 中 {path} 对应行缺少 {value!r}：\n{rows[0]}"
                )


def main() -> int:
    git_executable = shutil.which("git")
    go_executable = shutil.which("go")
    if not git_executable or not go_executable:
        missing = "Git" if not git_executable else "Go"
        report(f"功能 CI 恢复冒烟检查需要 {missing}。")
        return 2

    repository_root = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory(prefix="branchdock-functional-ci-recovery-") as temporary_name:
        temporary = Path(temporary_name)
        home = temporary / "home"
        home.mkdir()
        repository = temporary / "fixture repo"
        linked = temporary / "linked worktree"
        binary = temporary / "branchdock"
        environment = command_environment(home)
        worktrees = [repository, linked]

        execute(
            [go_executable, "build", "-o", binary, "./cmd/branchdock"],
            cwd=repository_root,
            environment=environment,
        )
        configure_fixture(git_executable, repository, linked, environment)

        before = repository_state(git_executable, repository, worktrees, environment)
        command = [binary, "worktree", "list", "--root", linked]
        result = execute(command, environment=environment, check=False)
        if result.returncode:
            raise RuntimeError(
                f"CLI 退出码为 {result.returncode}，命令：{shlex.join(map(str, command))}"
            )
        if result.stderr:
            raise AssertionError(
                "CLI 输出了非预期 stderr：" + display_bytes(result.stderr)
            )
        output = result.stdout.decode("utf-8", errors="replace")
        assert_cli_output(output, repository, linked)

        after = repository_state(git_executable, repository, worktrees, environment)
        assert_unchanged(before, after, worktrees)
        report("最终 Git 状态断言：通过（HEAD、引用、索引字节/mtime、差异、工作树文件和工作区清单均未变化）。")
        report("通过：真实 worktree list 保留了两个工作树的索引字节、mtime 和 Git 状态。")
        report("冒烟脚本最终退出码：0")
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except Exception as error:
        report(f"功能 CI 恢复冒烟检查失败：{error}")
        raise SystemExit(1) from error
