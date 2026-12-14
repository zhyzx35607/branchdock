package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBranchCleanupCLIListShowsTargetAndEligibility(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	branchCleanupCLIAddMergedBranch(t, repo, "feature/merged")
	branchCleanupCLIAddUnmergedBranch(t, repo, "feature/open")
	branchCleanupCLIGit(t, repo, "branch", "feature/protected", "main")
	branchCleanupCLIAddMergedBranch(t, repo, "feature/current")
	branchCleanupCLIGit(t, repo, "switch", "feature/current")

	status, stdout, stderr := runBranchCleanupCLIForTest(t, "--help")
	if status != 0 {
		t.Fatalf("top-level help failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	if !strings.Contains(stdout, "branch-cleanup <list|delete>") {
		t.Fatalf("top-level help omits branch-cleanup: %s", stdout)
	}

	status, stdout, stderr = runBranchCleanupCLIForTest(t, "branch-cleanup", "list", "--repo", repo, "--target", "main", "--protect", "feature/protected")
	if status != 0 {
		t.Fatalf("branch-cleanup list failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{
		"目标分支：main",
		"feature/merged",
		"可删除",
		"feature/open",
		"分支有未合并到目标分支的提交",
		"且未配置上游分支",
		"feature/protected",
		"受保护分支已设置为跳过",
		"feature/current",
		"当前分支已设置为跳过",
	} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("branch-cleanup list output omits %q: %s", expected, stdout)
		}
	}
}

func TestBranchCleanupCLIDeleteSelectedBranchesAndReportsSkips(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	branchCleanupCLIAddMergedBranch(t, repo, "feature/merged")
	branchCleanupCLIAddUnmergedBranch(t, repo, "feature/open")

	status, stdout, stderr := runBranchCleanupCLIForTest(t,
		"branch-cleanup", "delete", "--repo", repo, "--target", "main",
		"--branch", "feature/merged", "--branch", "feature/open", "--branch", "missing/branch", "--yes",
	)
	if status != 0 {
		t.Fatalf("branch-cleanup delete failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{
		"目标分支：main",
		"准备检查以下分支：",
		"feature/merged",
		"feature/open",
		"missing/branch",
		"不存在（将跳过）",
		"已删除：feature/merged",
		"跳过：feature/open（分支有未合并到目标分支的提交，且未配置上游分支）",
		"跳过：missing/branch（分支不存在）",
	} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("branch-cleanup delete output omits %q: %s", expected, stdout)
		}
	}
	if got := strings.TrimSpace(branchCleanupCLIGit(t, repo, "branch", "--list", "feature/merged")); got != "" {
		t.Errorf("selected merged branch still exists: %q", got)
	}
	if got := strings.TrimSpace(branchCleanupCLIGit(t, repo, "branch", "--list", "feature/open")); got != "feature/open" {
		t.Errorf("unmerged branch was changed: %q", got)
	}
}

func TestBranchCleanupCLIDeleteAllUsesSafetyEligibility(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	branchCleanupCLIAddMergedBranch(t, repo, "feature/merged")
	branchCleanupCLIGit(t, repo, "branch", "feature/protected", "main")

	status, stdout, stderr := runBranchCleanupCLIForTest(t,
		"branch-cleanup", "delete", "--repo", repo, "--target", "main", "--all", "--protect", "feature/protected", "--yes",
	)
	if status != 0 {
		t.Fatalf("branch-cleanup delete --all failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	if !strings.Contains(stdout, "已删除：feature/merged") {
		t.Errorf("--all did not delete the merged candidate: %s", stdout)
	}
	if !strings.Contains(stdout, "跳过：feature/protected（受保护分支已设置为跳过）") {
		t.Errorf("--all did not report the protected branch: %s", stdout)
	}
	if got := strings.TrimSpace(branchCleanupCLIGit(t, repo, "branch", "--list", "feature/merged")); got != "" {
		t.Errorf("eligible branch still exists after --all: %q", got)
	}
	if got := strings.TrimSpace(branchCleanupCLIGit(t, repo, "branch", "--list", "feature/protected")); got != "feature/protected" {
		t.Errorf("protected branch was changed: %q", got)
	}
}

func newBranchCleanupCLIRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	branchCleanupCLIGit(t, repo, "init", "--quiet", "--initial-branch=main")
	branchCleanupCLIGit(t, repo, "config", "user.name", "Branchdock Test")
	branchCleanupCLIGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchCleanupCLIGit(t, repo, "add", "base.txt")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "initial")
	return repo
}

func branchCleanupCLIAddMergedBranch(t *testing.T, repo, name string) {
	t.Helper()
	branchCleanupCLIGit(t, repo, "switch", "-c", name)
	filename := strings.ReplaceAll(name, "/", "-") + ".txt"
	if err := os.WriteFile(filepath.Join(repo, filename), []byte("merged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchCleanupCLIGit(t, repo, "add", filename)
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "merged change")
	branchCleanupCLIGit(t, repo, "switch", "main")
	branchCleanupCLIGit(t, repo, "merge", "--quiet", "--ff-only", name)
}

func branchCleanupCLIAddUnmergedBranch(t *testing.T, repo, name string) {
	t.Helper()
	branchCleanupCLIGit(t, repo, "switch", "-c", name)
	filename := strings.ReplaceAll(name, "/", "-") + ".txt"
	if err := os.WriteFile(filepath.Join(repo, filename), []byte("unmerged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchCleanupCLIGit(t, repo, "add", filename)
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "unmerged change")
	branchCleanupCLIGit(t, repo, "switch", "main")
}

func branchCleanupCLIGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	commandArgs := append([]string{"-C", repo}, args...)
	command := exec.Command("git", commandArgs...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

func runBranchCleanupCLIForTest(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	originalStdin, originalStdout, originalStderr := os.Stdin, os.Stdout, os.Stderr
	stdoutFile, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	stderrFile, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	stdin, stdinWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := stdinWriter.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stdin, os.Stdout, os.Stderr = stdin, stdoutFile, stderrFile
	defer func() {
		os.Stdin, os.Stdout, os.Stderr = originalStdin, originalStdout, originalStderr
		stdin.Close()
	}()

	status := run(args)
	os.Stdin, os.Stdout, os.Stderr = originalStdin, originalStdout, originalStderr
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	stdout, err := readBranchCleanupCLIOutput(stdoutFile)
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := readBranchCleanupCLIOutput(stderrFile)
	if err != nil {
		t.Fatal(err)
	}
	return status, stdout, stderr
}

func readBranchCleanupCLIOutput(file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return string(content), nil
}
