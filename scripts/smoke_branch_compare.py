#!/usr/bin/env python3
"""Run a compact end-to-end smoke test for ``branch-diff``."""

from __future__ import annotations

import os
import shutil
import subprocess
import sys
import tempfile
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
            "GIT_TERMINAL_PROMPT": "0",
            "GIT_OPTIONAL_LOCKS": "0",
            "LC_ALL": "C.UTF-8",
        }
    )
    return environment


def run(
    arguments: list[str | Path],
    *,
    cwd: Path | None = None,
    environment: dict[str, str] | None = None,
    check: bool = True,
) -> subprocess.CompletedProcess[str]:
    command = [str(argument) for argument in arguments]
    result = subprocess.run(
        command,
        cwd=cwd,
        env=environment or command_env(),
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


def git(repository: Path, *arguments: str, check: bool = True) -> str:
    return run(
        ["git", "-C", repository, *arguments],
        check=check,
    ).stdout.strip()


def commit(repository: Path, message: str) -> str:
    git(repository, "add", "--all")
    git(repository, "commit", "--quiet", "-m", message)
    return git(repository, "rev-parse", "HEAD")


def create_fixture(repository: Path) -> tuple[str, str, str]:
    repository.mkdir()
    initialized = run(
        ["git", "-C", repository, "init", "--quiet", "--initial-branch=main"],
        check=False,
    )
    if initialized.returncode != 0:
        run(["git", "-C", repository, "init", "--quiet"])
        git(repository, "branch", "-M", "main")
    git(repository, "config", "user.name", "Branchdock Smoke Test")
    git(repository, "config", "user.email", "branchdock-smoke@example.invalid")
    git(repository, "config", "core.hooksPath", os.devnull)

    (repository / "shared.txt").write_text("base shared line\n", encoding="utf-8")
    (repository / "obsolete.txt").write_text("remove this file\n", encoding="utf-8")
    merge_base = commit(repository, "base: common ancestor")

    git(repository, "switch", "--quiet", "--create", "feature")
    (repository / "shared.txt").write_text("feature shared line\n", encoding="utf-8")
    feature_update = commit(repository, "feature: update shared file")
    (repository / "added.txt").write_text(
        "feature line one\nfeature line two\n", encoding="utf-8"
    )
    feature_add = commit(repository, "feature: add file")
    git(repository, "rm", "--quiet", "obsolete.txt")
    feature_delete = commit(repository, "feature: delete obsolete file")

    git(repository, "switch", "--quiet", "main")
    (repository / "base-only.txt").write_text("main-only base update\n", encoding="utf-8")
    main_update = commit(repository, "main: independent update")
    return merge_base, main_update, " ".join((feature_update, feature_add, feature_delete))


def assert_contains(output: str, expected: str) -> None:
    if expected not in output:
        raise AssertionError(f"输出缺少 {expected!r}：\n{output}")


def main() -> int:
    missing = [name for name in ("git", "go") if shutil.which(name) is None]
    if missing:
        print(f"Missing required executable(s): {', '.join(missing)}", file=sys.stderr)
        return 2

    repository_root = Path(__file__).resolve().parents[1]
    try:
        with tempfile.TemporaryDirectory(prefix="branchdock-branch-compare-") as temporary:
            temporary_root = Path(temporary)
            fixture = temporary_root / "fixture repository"
            binary = temporary_root / "branchdock"
            merge_base, main_update, feature_commits = create_fixture(fixture)

            run(
                ["go", "build", "-o", binary, "./cmd/branchdock"],
                cwd=repository_root,
            )

            expected_feature_commits = feature_commits.split()
            if git(fixture, "merge-base", "main", "feature") != merge_base:
                raise AssertionError("main 和 feature 的共同祖先不是预期的基线提交")
            if git(fixture, "rev-list", "--count", "main..feature") != "3":
                raise AssertionError("feature 应该恰好包含 3 个相对于 main 的独有提交")
            if git(fixture, "rev-list", "--count", "feature..main") != "1":
                raise AssertionError("main 应该恰好包含 1 个相对于 feature 的独有提交")
            if git(fixture, "rev-parse", "main") != main_update:
                raise AssertionError("main 未指向预期的独立提交")
            for commit_hash in expected_feature_commits:
                ancestor_check = run(
                    ["git", "-C", fixture, "merge-base", "--is-ancestor", commit_hash, "feature"],
                    check=False,
                )
                if ancestor_check.returncode != 0:
                    raise AssertionError(f"feature 提交关系校验失败：{commit_hash}")

            result = run(
                [
                    binary,
                    "branch-diff",
                    "--repo",
                    fixture,
                    "--base",
                    "main",
                    "--compare",
                    "feature",
                ]
            )
            output = result.stdout + result.stderr
            for expected in (
                "比较范围：main...feature",
                f"合并基点：{merge_base}",
                "提交数：3",
                "feature: update shared file",
                "feature: add file",
                "feature: delete obsolete file",
                "main: independent update",
                "文件变化：3 个，+3 / -2",
                "[修改] shared.txt（+1 / -1）",
                "[新增] added.txt（+2 / -0）",
                "[删除] obsolete.txt（+0 / -1）",
                "冲突状态：无冲突",
            ):
                assert_contains(output, expected)

            missing_branch = run(
                [
                    binary,
                    "branch-diff",
                    "--repo",
                    fixture,
                    "--base",
                    "main",
                    "--compare",
                    "missing",
                ],
                check=False,
            )
            if missing_branch.returncode == 0:
                raise AssertionError("不存在的比较分支应使 branch-diff 失败")
            missing_output = missing_branch.stdout + missing_branch.stderr
            assert_contains(missing_output, "错误：")
            assert_contains(missing_output, "比较分支差异失败")

        print("Branch compare smoke test passed: commit relationships, changed files, and summary verified.")
        return 0
    except Exception as error:
        print(f"Branch compare smoke test failed: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
