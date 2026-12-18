#!/usr/bin/env python3
"""Exercise merge-preview against an isolated Git repository."""

from __future__ import annotations

import hashlib
import os
import shutil
import stat
import subprocess
import sys
import tempfile
from dataclasses import dataclass
from pathlib import Path


def command_env() -> dict[str, str]:
    environment = os.environ.copy()
    environment.update(
        {
            "GIT_AUTHOR_NAME": "Branchdock Smoke Test",
            "GIT_AUTHOR_EMAIL": "branchdock-smoke@example.invalid",
            "GIT_COMMITTER_NAME": "Branchdock Smoke Test",
            "GIT_COMMITTER_EMAIL": "branchdock-smoke@example.invalid",
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_OPTIONAL_LOCKS": "0",
            "GIT_TERMINAL_PROMPT": "0",
        }
    )
    return environment


def run(
    arguments: list[str | Path],
    *,
    cwd: Path | None = None,
    check: bool = True,
) -> subprocess.CompletedProcess[str]:
    command = [str(argument) for argument in arguments]
    result = subprocess.run(
        command,
        cwd=cwd,
        env=command_env(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        encoding="utf-8",
        errors="replace",
        check=False,
    )
    if check and result.returncode != 0:
        raise RuntimeError(
            f"命令失败（退出码 {result.returncode}）：{' '.join(command)}\n"
            f"stdout:\n{result.stdout}\nstderr:\n{result.stderr}"
        )
    return result


def run_bytes(arguments: list[str | Path]) -> bytes:
    command = [str(argument) for argument in arguments]
    result = subprocess.run(
        command,
        env=command_env(),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=False,
    )
    if result.returncode != 0:
        raise RuntimeError(
            f"命令失败（退出码 {result.returncode}）：{' '.join(command)}\n"
            f"{result.stderr.decode(errors='replace')}"
        )
    return result.stdout


def git(repository: Path, *arguments: str) -> str:
    return run(["git", "-C", repository, *arguments]).stdout.strip()


def git_bytes(repository: Path, *arguments: str) -> bytes:
    return run_bytes(["git", "-C", repository, *arguments])


def commit(repository: Path, message: str) -> str:
    git(repository, "add", "--all")
    git(repository, "commit", "--quiet", "-m", message)
    return git(repository, "rev-parse", "HEAD")


def create_fixture(repository: Path) -> None:
    repository.mkdir()
    run(["git", "init", "--quiet", "--initial-branch=main", repository])
    git(repository, "config", "user.name", "Branchdock Smoke Test")
    git(repository, "config", "user.email", "branchdock-smoke@example.invalid")
    git(repository, "config", "core.hooksPath", os.devnull)

    (repository / "conflict.txt").write_text("基线版本\n", encoding="utf-8")
    (repository / "staged.txt").write_text("已提交版本\n", encoding="utf-8")
    (repository / "unstaged.txt").write_text("已提交版本\n", encoding="utf-8")
    base = commit(repository, "smoke: base commit")

    git(repository, "switch", "--quiet", "--create", "auto-source", base)
    (repository / "auto-source-only.txt").write_text("来源分支新增\n", encoding="utf-8")
    commit(repository, "smoke: source-only change")

    git(repository, "switch", "--quiet", "--create", "auto-target", base)
    (repository / "auto-target-only.txt").write_text("目标分支新增\n", encoding="utf-8")
    commit(repository, "smoke: target-only change")

    git(repository, "switch", "--quiet", "--create", "conflict-source", base)
    (repository / "conflict.txt").write_text("来源分支版本\n", encoding="utf-8")
    commit(repository, "smoke: source conflict change")

    git(repository, "switch", "--quiet", "--create", "conflict-target", base)
    (repository / "conflict.txt").write_text("目标分支版本\n", encoding="utf-8")
    commit(repository, "smoke: target conflict change")

    git(repository, "switch", "--quiet", "main")
    (repository / "staged.txt").write_text("暂存的本地版本\n", encoding="utf-8")
    git(repository, "add", "staged.txt")
    (repository / "unstaged.txt").write_text("未暂存的本地版本\n", encoding="utf-8")
    (repository / "untracked.txt").write_text("未跟踪的本地文件\n", encoding="utf-8")


def path_states(repository: Path, encoded_paths: bytes) -> tuple[tuple[str, tuple[str, int, str]], ...]:
    entries = []
    for encoded_path in encoded_paths.split(b"\0"):
        if not encoded_path:
            continue
        relative_path = os.fsdecode(encoded_path)
        path = repository / relative_path
        try:
            metadata = path.lstat()
        except FileNotFoundError:
            state = ("missing", 0, "")
        else:
            mode = stat.S_IMODE(metadata.st_mode)
            if stat.S_ISLNK(metadata.st_mode):
                state = ("symlink", mode, os.readlink(path))
            elif stat.S_ISREG(metadata.st_mode):
                digest = hashlib.sha256(path.read_bytes()).hexdigest()
                state = ("file", mode, digest)
            elif stat.S_ISDIR(metadata.st_mode):
                state = ("directory", mode, "")
            else:
                state = ("other", mode, "")
        entries.append((relative_path, state))
    return tuple(sorted(entries))


@dataclass(frozen=True)
class RepositorySnapshot:
    branch: str
    head: str
    refs: bytes
    index_sha256: str
    status: bytes
    staged_diff: bytes
    unstaged_diff: bytes
    tracked_files: tuple[tuple[str, tuple[str, int, str]], ...]
    untracked_files: tuple[tuple[str, tuple[str, int, str]], ...]


def snapshot(repository: Path) -> RepositorySnapshot:
    index_path = Path(git(repository, "rev-parse", "--git-path", "index"))
    if not index_path.is_absolute():
        index_path = repository / index_path
    index_digest = hashlib.sha256(index_path.read_bytes()).hexdigest()
    return RepositorySnapshot(
        branch=git(repository, "symbolic-ref", "--quiet", "--short", "HEAD"),
        head=git(repository, "rev-parse", "HEAD"),
        refs=git_bytes(repository, "for-each-ref", "--sort=refname", "--format=%(refname) %(objectname)", "refs"),
        index_sha256=index_digest,
        status=git_bytes(repository, "status", "--porcelain=v2", "--untracked-files=all"),
        staged_diff=git_bytes(repository, "diff", "--cached", "--binary", "--no-ext-diff", "--"),
        unstaged_diff=git_bytes(repository, "diff", "--binary", "--no-ext-diff", "--"),
        tracked_files=path_states(repository, git_bytes(repository, "ls-files", "-z")),
        untracked_files=path_states(
            repository,
            git_bytes(repository, "ls-files", "--others", "--exclude-standard", "-z"),
        ),
    )


def assert_initial_local_changes(state: RepositorySnapshot) -> None:
    records = state.status.splitlines()
    expectations = (
        (b"1 M.", b"staged.txt", "暂存修改"),
        (b"1 .M", b"unstaged.txt", "未暂存修改"),
        (b"? ", b"untracked.txt", "未跟踪文件"),
    )
    for record_type, path, description in expectations:
        if not any(record.startswith(record_type) and path in record for record in records):
            raise AssertionError(f"临时仓库缺少预期的{description}：{state.status!r}")


def assert_unchanged(
    before: RepositorySnapshot, after: RepositorySnapshot, scenario: str
) -> None:
    if before == after:
        return
    changed = [
        name
        for name in RepositorySnapshot.__dataclass_fields__
        if getattr(before, name) != getattr(after, name)
    ]
    raise AssertionError(
        f"{scenario} 改变了仓库状态：{', '.join(changed)}"
    )


def run_preview(
    binary: Path,
    repository: Path,
    artifacts: Path,
    *,
    scenario: str,
    source: str,
    target: str,
    expected_status: str,
    expected_path: str,
) -> None:
    before = snapshot(repository)
    command = [
        binary,
        "merge-preview",
        "--repo",
        repository,
        "--source",
        source,
        "--target",
        target,
    ]
    result = run(command, check=False)
    output = result.stdout + result.stderr
    artifact = artifacts / f"merge-preview-python-{scenario}.txt"
    artifact.write_text(output, encoding="utf-8")
    if result.returncode != 0:
        raise AssertionError(
            f"CLI 预览失败（{source} → {target}，退出码 {result.returncode}）：\n{output}"
        )
    if str(repository) in output:
        raise AssertionError(f"CLI 输出泄露临时仓库路径（{scenario}）")
    for expected in (
        f"预览方向：来源分支 {source} → 目标分支 {target}",
        f"预览状态：{expected_status}",
        expected_path,
    ):
        if expected not in output:
            raise AssertionError(f"{scenario} CLI 输出缺少 {expected!r}：\n{output}")
    after = snapshot(repository)
    assert_unchanged(before, after, scenario)
    print(f"\n实际 CLI 输出（artifacts/{artifact.name}）：")
    print(output.rstrip())
    print(
        f"✓ {scenario}：{expected_status}；HEAD、引用、索引、已跟踪文件、"
        "暂存/未暂存差异与未跟踪文件均未变化。"
    )


def main() -> int:
    missing = [name for name in ("git", "go") if shutil.which(name) is None]
    if missing:
        print(f"缺少必要命令：{', '.join(missing)}", file=sys.stderr)
        return 2

    repository_root = Path(__file__).resolve().parents[1]
    artifacts = repository_root / "artifacts"
    artifacts.mkdir(exist_ok=True)
    try:
        with tempfile.TemporaryDirectory(prefix="branchdock-merge-preview-") as temporary:
            temporary_root = Path(temporary)
            fixture = temporary_root / "fixture repo"
            binary = temporary_root / "branchdock"

            print("构建 Branchdock 根 CLI……")
            run(["go", "build", "-o", binary, "."], cwd=repository_root)
            create_fixture(fixture)
            initial_state = snapshot(fixture)
            assert_initial_local_changes(initial_state)
            print("临时仓库已包含 staged、unstaged 和 untracked 改动。")

            run_preview(
                binary,
                fixture,
                artifacts,
                scenario="auto-merge",
                source="auto-source",
                target="auto-target",
                expected_status="可自动合并",
                expected_path="auto-source-only.txt",
            )
            run_preview(
                binary,
                fixture,
                artifacts,
                scenario="conflict",
                source="conflict-source",
                target="conflict-target",
                expected_status="存在冲突",
                expected_path="conflict.txt",
            )

        print("merge-preview Python 标准库冒烟测试通过。")
        return 0
    except Exception as error:
        print(f"merge-preview Python 冒烟测试失败：{error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
