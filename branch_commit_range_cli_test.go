package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gitstatus "github.com/zhyzx35607/branchdock/internal/git"
)

func TestBranchCommitRangeCLITextAndJSON(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	branchCleanupCLIGit(t, repo, "switch", "-c", "base")
	if err := os.WriteFile(filepath.Join(repo, "base-only.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchCleanupCLIGit(t, repo, "add", "base-only.txt")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "基准分支提交")
	branchCleanupCLIGit(t, repo, "switch", "main")
	branchCleanupCLIGit(t, repo, "switch", "-c", "target")
	for _, commit := range []struct {
		file    string
		message string
	}{
		{file: "target-one.txt", message: "目标分支提交一"},
		{file: "target-two.txt", message: "目标分支提交二"},
	} {
		if err := os.WriteFile(filepath.Join(repo, commit.file), []byte(commit.message+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		branchCleanupCLIGit(t, repo, "add", commit.file)
		branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", commit.message)
	}
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotBranchCommitRangeCLIRepo(t, repo)

	status, stdout, stderr := runBranchCleanupCLIForTest(t, "branch-commit-range", "--repo", repo, "--base", "base", "--target", "target")
	if status != 0 {
		t.Fatalf("branch-commit-range text output failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{
		"比较分支：base...target",
		"目标分支领先基准分支：2 个提交",
		"目标分支落后基准分支：1 个提交",
		"领先提交清单（目标分支独有）：",
		"目标分支提交一",
		"目标分支提交二",
		"落后提交清单（基准分支独有）：",
		"基准分支提交",
		"文件变化：2 个，+2 / -0",
		"target-one.txt",
		"target-two.txt",
		"不执行合并、切换分支或改写提交",
	} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("branch-commit-range output omits %q: %s", expected, stdout)
		}
	}
	if stderr != "" {
		t.Errorf("branch-commit-range text output unexpectedly wrote to stderr: %s", stderr)
	}
	if after := snapshotBranchCommitRangeCLIRepo(t, repo); after != before {
		t.Errorf("text output mutated repository state: before %+v, after %+v", before, after)
	}

	status, stdout, stderr = runBranchCleanupCLIForTest(t, "branch-commit-range", "--repo", repo, "--base", "base", "--target", "target", "--json")
	if status != 0 {
		t.Fatalf("branch-commit-range JSON output failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	var comparison gitstatus.Comparison
	if err := json.Unmarshal([]byte(stdout), &comparison); err != nil {
		t.Fatalf("decode branch-commit-range JSON: %v; output=%s", err, stdout)
	}
	if comparison.Base != "base" || comparison.Target != "target" || comparison.Ahead != 2 || comparison.Behind != 1 {
		t.Errorf("branch-commit-range comparison = %+v, want base/target with 2 ahead and 1 behind", comparison)
	}
	if len(comparison.AheadCommits) != 2 || len(comparison.BehindCommits) != 1 {
		t.Errorf("branch-commit-range commit lists = ahead %+v, behind %+v; want 2 ahead and 1 behind", comparison.AheadCommits, comparison.BehindCommits)
	}
	if stderr != "" {
		t.Errorf("branch-commit-range JSON output unexpectedly wrote to stderr: %s", stderr)
	}
	if after := snapshotBranchCommitRangeCLIRepo(t, repo); after != before {
		t.Errorf("JSON output mutated repository state: before %+v, after %+v", before, after)
	}
}

func TestBranchCommitRangeCLIHelpAndRequiredArguments(t *testing.T) {
	status, stdout, stderr := runBranchCleanupCLIForTest(t, "--help")
	if status != 0 || !strings.Contains(stdout, "branch-commit-range --repo DIR --base BRANCH --target BRANCH [--json]") {
		t.Fatalf("top-level help omits branch-commit-range: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}

	status, stdout, stderr = runBranchCleanupCLIForTest(t, "branch-commit-range", "--help")
	if status != 0 || !strings.Contains(stdout+stderr, "不执行合并、切换分支或改写提交") {
		t.Errorf("branch-commit-range help omits read-only behavior: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--base", "base", "--target", "target"}, expected: "请通过 --repo"},
		{args: []string{"--repo", ".", "--target", "target"}, expected: "请通过 --base"},
		{args: []string{"--repo", ".", "--base", "base"}, expected: "请通过 --target"},
		{args: []string{"--repo", ".", "--base", "base", "--target", "target", "extra"}, expected: "不接受位置参数"},
	} {
		status, _, stderr := runBranchCleanupCLIForTest(t, append([]string{"branch-commit-range"}, testCase.args...)...)
		if status == 0 || !strings.Contains(stderr, testCase.expected) {
			t.Errorf("arguments %v result = status %d, stderr %s; want error containing %q", testCase.args, status, stderr, testCase.expected)
		}
	}
}

type branchCommitRangeCLIRepoSnapshot struct {
	Branch string
	HEAD   string
	Refs   string
	Status string
}

func snapshotBranchCommitRangeCLIRepo(t *testing.T, repo string) branchCommitRangeCLIRepoSnapshot {
	t.Helper()
	return branchCommitRangeCLIRepoSnapshot{
		Branch: strings.TrimSpace(branchCleanupCLIGit(t, repo, "branch", "--show-current")),
		HEAD:   strings.TrimSpace(branchCleanupCLIGit(t, repo, "rev-parse", "HEAD")),
		Refs:   branchCleanupCLIGit(t, repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/"),
		Status: branchCleanupCLIGit(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all"),
	}
}
