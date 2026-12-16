package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitRangePatchCLIExportsApplicablePatchWithoutMutatingRepository(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	base := strings.TrimSpace(branchCleanupCLIGit(t, repo, "rev-parse", "HEAD"))
	branchCleanupCLIGit(t, repo, "switch", "-c", "target")
	if err := os.WriteFile(filepath.Join(repo, "target.txt"), []byte("target content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchCleanupCLIGit(t, repo, "add", "target.txt")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "目标更改")
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("leave me alone\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotBranchCommitRangeCLIRepo(t, repo)
	outputPath := filepath.Join(t.TempDir(), "nested", "range.patch")

	status, stdout, stderr := runBranchCleanupCLIForTest(t,
		"commit-range-patch", "--repo", repo, "--range", "main..target", "--output", outputPath,
	)
	if status != 0 {
		t.Fatalf("commit-range-patch failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	patch, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read exported patch: %v", err)
	}
	if !strings.Contains(string(patch), "target.txt") || !strings.Contains(string(patch), "+target content") {
		t.Errorf("exported patch omitted target change: %s", patch)
	}
	if !strings.Contains(stdout, "提交范围补丁已导出："+outputPath) {
		t.Errorf("success output omitted output path: %s", stdout)
	}
	if stderr != "" {
		t.Errorf("successful command wrote to stderr: %s", stderr)
	}

	applyRepo := filepath.Join(t.TempDir(), "apply repository")
	clone := exec.Command("git", "clone", "--quiet", repo, applyRepo)
	if output, err := clone.CombinedOutput(); err != nil {
		t.Fatalf("clone repository for patch check: %v\n%s", err, output)
	}
	branchCleanupCLIGit(t, applyRepo, "reset", "--hard", base)
	branchCleanupCLIGit(t, applyRepo, "apply", "--check", outputPath)
	if after := snapshotBranchCommitRangeCLIRepo(t, repo); after != before {
		t.Errorf("export changed source repository state: before %+v, after %+v", before, after)
	}
}

func TestCommitRangePatchCLIHelpAndArgumentValidation(t *testing.T) {
	status, stdout, stderr := runBranchCleanupCLIForTest(t, "--help")
	if status != 0 || !strings.Contains(stdout, "commit-range-patch --repo DIR --range BASE..TARGET --output FILE") {
		t.Fatalf("top-level help omits commit-range-patch: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	status, stdout, stderr = runBranchCleanupCLIForTest(t, "commit-range-patch", "--help")
	if status != 0 || !strings.Contains(stdout+stderr, "BASE..TARGET") || !strings.Contains(stdout+stderr, "仓库之外") {
		t.Errorf("command help omits range or output safety: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--range", "base..target", "--output", "patch"}, expected: "请通过 --repo"},
		{args: []string{"--repo", ".", "--output", "patch"}, expected: "请通过 --range"},
		{args: []string{"--repo", ".", "--range", "base..target"}, expected: "请通过 --output"},
		{args: []string{"--repo", ".", "--range", "base...target", "--output", "patch"}, expected: "--range 格式无效"},
		{args: []string{"--repo", ".", "--range", "..target", "--output", "patch"}, expected: "--range 格式无效"},
		{args: []string{"--repo", ".", "--range", "base..", "--output", "patch"}, expected: "--range 格式无效"},
		{args: []string{"--repo", ".", "--range", "base..target", "--output", "patch", "extra"}, expected: "不接受位置参数"},
		{args: []string{"--repo", ".", "--range", "base..target", "--output", "patch", "--unknown"}, expected: "解析 commit-range-patch 选项失败"},
	} {
		args := append([]string{"commit-range-patch"}, testCase.args...)
		status, _, stderr := runBranchCleanupCLIForTest(t, args...)
		if status != 1 || !strings.Contains(stderr, testCase.expected) {
			t.Errorf("arguments %v result = status %d, stderr %s; want error containing %q", testCase.args, status, stderr, testCase.expected)
		}
	}
}

func TestCommitRangePatchCLIRejectsEmptyAndInvalidRanges(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	outputPath := filepath.Join(t.TempDir(), "range.patch")
	status, _, stderr := runBranchCleanupCLIForTest(t,
		"commit-range-patch", "--repo", repo, "--range", "main..main", "--output", outputPath,
	)
	if status != 1 || !strings.Contains(stderr, "no changes") {
		t.Errorf("empty range result = status %d, stderr %s; want no-change error", status, stderr)
	}
	if _, err := os.Lstat(outputPath); !os.IsNotExist(err) {
		t.Errorf("empty range created output file: stat error = %v", err)
	}

	status, _, stderr = runBranchCleanupCLIForTest(t,
		"commit-range-patch", "--repo", repo, "--range", "main..missing", "--output", outputPath,
	)
	if status != 1 || !strings.Contains(stderr, "invalid target revision") {
		t.Errorf("invalid revision result = status %d, stderr %s; want invalid-target error", status, stderr)
	}
	if _, err := os.Lstat(outputPath); !os.IsNotExist(err) {
		t.Errorf("invalid range created output file: stat error = %v", err)
	}
}

func TestCommitRangePatchCLIRejectsUnsafeAndExistingOutputs(t *testing.T) {
	repo := newBranchCleanupCLIPatchRepo(t)

	t.Run("inside repository with missing tail", func(t *testing.T) {
		outputPath := filepath.Join(repo, "new", "nested", "range.patch")
		status, _, stderr := runBranchCleanupCLIForTest(t,
			"commit-range-patch", "--repo", repo, "--range", "main..target", "--output", outputPath,
		)
		if status != 1 || !strings.Contains(stderr, "源 Git 工作区之外") {
			t.Fatalf("in-worktree output result = status %d, stderr %s; want rejection", status, stderr)
		}
		if _, err := os.Lstat(filepath.Dir(outputPath)); !os.IsNotExist(err) {
			t.Errorf("rejected in-worktree output created directories: stat error = %v", err)
		}
	})

	t.Run("symlink into repository with missing tail", func(t *testing.T) {
		linkPath := filepath.Join(t.TempDir(), "repository-link")
		if err := os.Symlink(repo, linkPath); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		outputPath := filepath.Join(linkPath, "nested", "range.patch")
		status, _, stderr := runBranchCleanupCLIForTest(t,
			"commit-range-patch", "--repo", repo, "--range", "main..target", "--output", outputPath,
		)
		if status != 1 || !strings.Contains(stderr, "源 Git 工作区之外") {
			t.Fatalf("symlinked in-worktree output result = status %d, stderr %s; want rejection", status, stderr)
		}
		if _, err := os.Lstat(filepath.Join(repo, "nested")); !os.IsNotExist(err) {
			t.Errorf("rejected symlinked output created directories: stat error = %v", err)
		}
	})

	t.Run("existing file", func(t *testing.T) {
		outputPath := filepath.Join(t.TempDir(), "range.patch")
		original := []byte("keep existing contents\n")
		if err := os.WriteFile(outputPath, original, 0o644); err != nil {
			t.Fatal(err)
		}
		status, _, stderr := runBranchCleanupCLIForTest(t,
			"commit-range-patch", "--repo", repo, "--range", "main..target", "--output", outputPath,
		)
		if status != 1 || !strings.Contains(stderr, "已存在") {
			t.Fatalf("existing output result = status %d, stderr %s; want rejection", status, stderr)
		}
		contents, err := os.ReadFile(outputPath)
		if err != nil {
			t.Fatalf("read existing output: %v", err)
		}
		if string(contents) != string(original) {
			t.Errorf("existing output was changed: got %q, want %q", contents, original)
		}
	})
}

func newBranchCleanupCLIPatchRepo(t *testing.T) string {
	t.Helper()
	repo := newBranchCleanupCLIRepo(t)
	branchCleanupCLIGit(t, repo, "switch", "-c", "target")
	if err := os.WriteFile(filepath.Join(repo, "target.txt"), []byte("target\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchCleanupCLIGit(t, repo, "add", "target.txt")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "目标更改")
	branchCleanupCLIGit(t, repo, "switch", "main")
	return repo
}
