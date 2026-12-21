package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
)

func TestWorktreeCommitCompareCLITextJSONAndValidation(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	firstPath := filepath.Join(t.TempDir(), "first worktree")
	secondPath := filepath.Join(t.TempDir(), "second worktree")
	branchCleanupCLIGit(t, repo, "switch", "-c", "feature/first")
	writeWorktreeCommitCompareFile(t, repo, "first-only.txt", "first\n")
	branchCleanupCLIGit(t, repo, "add", "first-only.txt")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "first unique commit")
	branchCleanupCLIGit(t, repo, "switch", "main")
	branchCleanupCLIGit(t, repo, "switch", "-c", "feature/second")
	writeWorktreeCommitCompareFile(t, repo, "second-only.txt", "second\n")
	branchCleanupCLIGit(t, repo, "add", "second-only.txt")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "second unique commit")
	branchCleanupCLIGit(t, repo, "switch", "main")
	branchCleanupCLIGit(t, repo, "worktree", "add", "--quiet", firstPath, "feature/first")
	branchCleanupCLIGit(t, repo, "worktree", "add", "--detach", "--quiet", secondPath, "feature/second")
	writeWorktreeCommitCompareFile(t, firstPath, "first-staged.txt", "staged\n")
	branchCleanupCLIGit(t, firstPath, "add", "first-staged.txt")
	writeWorktreeCommitCompareFile(t, firstPath, "first-untracked.txt", "untracked\n")
	writeWorktreeCommitCompareFile(t, secondPath, "base.txt", "base changed\n")

	for _, cli := range buildWorktreeCommitCompareCLIs(t) {
		t.Run(cli.name, func(t *testing.T) {
			status, stdout, stderr := runWorktreeCommitCompareCLI(t, cli.binary,
				"worktree", "compare", "--root", repo, "--first", firstPath, "--second", secondPath,
			)
			if status != 0 {
				t.Fatalf("worktree compare text failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
			}
			for _, expected := range []string{
				"工作区提交比较（只读；不会切换分支、合并、重置或修改工作区）",
				"共同提交基准：",
				"第一工作区独有提交：",
				"first unique commit",
				"first-only.txt",
				"第二工作区独有提交：",
				"second unique commit",
				"second-only.txt",
				"（分离 HEAD）",
				"第一工作区未提交状态：有变更",
				"first-staged.txt",
				"first-untracked.txt",
				"第二工作区未提交状态：有变更",
				"base.txt",
			} {
				if !strings.Contains(stdout, expected) {
					t.Errorf("worktree compare text omits %q: %s", expected, stdout)
				}
			}
			if stderr != "" {
				t.Errorf("worktree compare text unexpectedly wrote to stderr: %s", stderr)
			}

			status, stdout, stderr = runWorktreeCommitCompareCLI(t, cli.binary,
				"worktree", "compare", "--root", repo, "--first", firstPath, "--second", secondPath, "--json",
			)
			if status != 0 {
				t.Fatalf("worktree compare JSON failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
			}
			var comparison gitrepo.WorktreeCommitComparison
			if err := json.Unmarshal([]byte(stdout), &comparison); err != nil {
				t.Fatalf("decode worktree compare JSON: %v; output=%s", err, stdout)
			}
			if comparison.First.Path != firstPath || comparison.Second.Path != secondPath || comparison.SameHead || !comparison.HasCommonBase {
				t.Errorf("comparison sides/base = %+v, want requested worktrees with a shared base and different HEADs", comparison)
			}
			if comparison.Second.Branch != "" || !comparison.Second.Detached {
				t.Errorf("second worktree = %+v, want detached HEAD", comparison.Second)
			}
			if len(comparison.FirstOnly) != 1 || comparison.FirstOnly[0].Subject != "first unique commit" || len(comparison.FirstOnly[0].Files) != 1 || comparison.FirstOnly[0].Files[0].Path != "first-only.txt" {
				t.Errorf("first unique commits = %+v, want commit and per-commit file", comparison.FirstOnly)
			}
			if len(comparison.SecondOnly) != 1 || comparison.SecondOnly[0].Subject != "second unique commit" || len(comparison.SecondOnly[0].Files) != 1 || comparison.SecondOnly[0].Files[0].Path != "second-only.txt" {
				t.Errorf("second unique commits = %+v, want commit and per-commit file", comparison.SecondOnly)
			}
			if !comparison.First.Dirty || len(comparison.First.DirtyFiles) != 2 || !comparison.Second.Dirty || len(comparison.Second.DirtyFiles) != 1 {
				t.Errorf("dirty states = first %+v, second %+v; want first staged+untracked and second unstaged", comparison.First, comparison.Second)
			}
			if stderr != "" {
				t.Errorf("worktree compare JSON unexpectedly wrote to stderr: %s", stderr)
			}

			status, stdout, stderr = runWorktreeCommitCompareCLI(t, cli.binary, "worktree", "compare", "--help")
			if status != 0 || !strings.Contains(stdout+stderr, "只读比较两个已登记工作区") {
				t.Errorf("worktree compare help lacks read-only explanation: status=%d stdout=%s stderr=%s", status, stdout, stderr)
			}
			status, _, stderr = runWorktreeCommitCompareCLI(t, cli.binary, "worktree", "compare", "--root", repo, "--first", firstPath)
			if status != 1 || !strings.Contains(stderr, "请通过 --second 指定") {
				t.Errorf("worktree compare missing --second result = status %d, stderr %s", status, stderr)
			}
			status, _, stderr = runWorktreeCommitCompareCLI(t, cli.binary, "worktree", "compare", "--root", repo, "--first", firstPath, "--second", secondPath, "unexpected")
			if status != 1 || !strings.Contains(stderr, "不接受位置参数") {
				t.Errorf("worktree compare positional argument result = status %d, stderr %s", status, stderr)
			}
		})
	}
}

func TestWorktreeCommitCompareCLINoCommonBase(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	firstPath := filepath.Join(t.TempDir(), "first worktree")
	secondPath := filepath.Join(t.TempDir(), "unrelated worktree")
	branchCleanupCLIGit(t, repo, "switch", "-c", "feature/first")
	writeWorktreeCommitCompareFile(t, repo, "first-only.txt", "first\n")
	branchCleanupCLIGit(t, repo, "add", "first-only.txt")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "first unique commit")
	branchCleanupCLIGit(t, repo, "switch", "main")
	branchCleanupCLIGit(t, repo, "checkout", "--orphan", "feature/unrelated")
	if err := os.Remove(filepath.Join(repo, "base.txt")); err != nil {
		t.Fatal(err)
	}
	writeWorktreeCommitCompareFile(t, repo, "unrelated.txt", "unrelated\n")
	branchCleanupCLIGit(t, repo, "add", "-A")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "unrelated root commit")
	branchCleanupCLIGit(t, repo, "checkout", "main")
	branchCleanupCLIGit(t, repo, "worktree", "add", "--quiet", firstPath, "feature/first")
	branchCleanupCLIGit(t, repo, "worktree", "add", "--detach", "--quiet", secondPath, "feature/unrelated")

	for _, cli := range buildWorktreeCommitCompareCLIs(t) {
		t.Run(cli.name, func(t *testing.T) {
			status, stdout, stderr := runWorktreeCommitCompareCLI(t, cli.binary,
				"worktree", "compare", "--root", repo, "--first", firstPath, "--second", secondPath,
			)
			if status != 0 {
				t.Fatalf("worktree compare with unrelated histories failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
			}
			for _, expected := range []string{
				"共同提交基准：无",
				"没有共同基准；以下列出双方分别可达、但另一方不可达的全部提交。",
				"first unique commit",
				"unrelated root commit",
			} {
				if !strings.Contains(stdout, expected) {
					t.Errorf("no-common-base output omits %q: %s", expected, stdout)
				}
			}
		})
	}
}

type worktreeCommitCompareCLI struct {
	name   string
	binary string
}

func buildWorktreeCommitCompareCLIs(t *testing.T) []worktreeCommitCompareCLI {
	t.Helper()
	var clis []worktreeCommitCompareCLI
	for _, target := range []struct {
		name       string
		packageDir string
	}{
		{name: "root", packageDir: "."},
		{name: "nested", packageDir: "./cmd/branchdock"},
	} {
		binary := filepath.Join(t.TempDir(), "branchdock")
		command := exec.Command("go", "build", "-o", binary, target.packageDir)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("build %s CLI failed: %v\n%s", target.name, err, output)
		}
		clis = append(clis, worktreeCommitCompareCLI{name: target.name, binary: binary})
	}
	return clis
}

func runWorktreeCommitCompareCLI(t *testing.T, binary string, args ...string) (int, string, string) {
	t.Helper()
	command := exec.Command(binary, args...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	if err == nil {
		return 0, stdout.String(), stderr.String()
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		return exitError.ExitCode(), stdout.String(), stderr.String()
	}
	t.Fatalf("run branchdock %v failed: %v", args, err)
	return 1, stdout.String(), stderr.String()
}

func writeWorktreeCommitCompareFile(t *testing.T, directory, filename, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, filename), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
