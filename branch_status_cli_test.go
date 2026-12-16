package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gitstatus "github.com/zhyzx35607/branchdock/internal/git"
)

func TestBranchStatusCLIShowsBranchComparisonAndWorktreeCaveat(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	branchCleanupCLIGit(t, repo, "switch", "-c", "feature/status")
	if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchCleanupCLIGit(t, repo, "add", "feature.txt")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "feature status commit")
	branchCleanupCLIGit(t, repo, "switch", "main")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("modified\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	branchBefore := strings.TrimSpace(branchCleanupCLIGit(t, repo, "branch", "--show-current"))
	headBefore := strings.TrimSpace(branchCleanupCLIGit(t, repo, "rev-parse", "HEAD"))
	worktreeBefore := branchCleanupCLIGit(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	status, stdout, stderr := runBranchCleanupCLIForTest(t, "branch-status", "--repo", repo, "--target", "main")
	if status != 0 {
		t.Fatalf("branch-status failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"目标分支：main", "未检出到工作区的分支改动数显示为 0；这不代表工作区干净。", "分支", "领先", "落后", "工作区改动数", "feature/status", "feature status commit", "提交时间"} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("branch-status output omits %q: %s", expected, stdout)
		}
	}
	normalizedOutput := strings.Join(strings.Fields(stdout), " ")
	if !strings.Contains(normalizedOutput, "main main 0 0 2") {
		t.Errorf("main worktree changes were not reported: %s", stdout)
	}
	if !strings.Contains(normalizedOutput, "feature/status main 1 0 0") {
		t.Errorf("unchecked-out feature branch comparison was not reported: %s", stdout)
	}
	if got := strings.TrimSpace(branchCleanupCLIGit(t, repo, "branch", "--show-current")); got != branchBefore {
		t.Errorf("current branch changed from %q to %q", branchBefore, got)
	}
	if got := strings.TrimSpace(branchCleanupCLIGit(t, repo, "rev-parse", "HEAD")); got != headBefore {
		t.Errorf("HEAD changed from %q to %q", headBefore, got)
	}
	if got := branchCleanupCLIGit(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all"); got != worktreeBefore {
		t.Errorf("worktree status changed during branch-status: before %q, after %q", worktreeBefore, got)
	}
}

func TestBranchStatusCLIJSONAndArgumentValidation(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	status, stdout, stderr := runBranchCleanupCLIForTest(t, "branch-status", "--repo", repo, "--target", "main", "--json")
	if status != 0 {
		t.Fatalf("branch-status JSON failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	var statuses []gitstatus.BranchStatus
	if err := json.Unmarshal([]byte(stdout), &statuses); err != nil {
		t.Fatalf("decode branch-status JSON: %v; output=%s", err, stdout)
	}
	if len(statuses) != 1 || statuses[0].Branch != "main" || statuses[0].Target != "main" || statuses[0].LastCommitMessage != "initial" {
		t.Fatalf("branch-status JSON = %+v, want API-compatible main branch status", statuses)
	}

	status, stdout, stderr = runBranchCleanupCLIForTest(t, "--help")
	if status != 0 || !strings.Contains(stdout, "branch-status --repo DIR --target BRANCH") {
		t.Errorf("top-level help omits branch-status: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	status, stdout, stderr = runBranchCleanupCLIForTest(t, "branch-status", "--help")
	if status != 0 || !strings.Contains(stdout+stderr, "不代表工作区干净") {
		t.Errorf("branch-status help omits worktree caveat: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	status, _, stderr = runBranchCleanupCLIForTest(t, "branch-status", "--repo", repo)
	if status == 0 || !strings.Contains(stderr, "请通过 --target") {
		t.Errorf("missing target error = status %d stderr=%s", status, stderr)
	}
	status, _, stderr = runBranchCleanupCLIForTest(t, "branch-status", "--repo", repo, "--target", "main", "unexpected")
	if status == 0 || !strings.Contains(stderr, "不接受位置参数") {
		t.Errorf("positional argument error = status %d stderr=%s", status, stderr)
	}
}
