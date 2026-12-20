package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
)

func TestUnmergedWorktreeCommitsCLITextAndJSON(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	linked := filepath.Join(t.TempDir(), "linked worktree")
	branchCleanupCLIGit(t, repo, "switch", "-c", "feature/worktree")
	if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchCleanupCLIGit(t, repo, "add", "feature.txt")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "feature worktree commit")
	branchCleanupCLIGit(t, repo, "switch", "main")
	branchCleanupCLIGit(t, repo, "worktree", "add", "--quiet", linked, "feature/worktree")
	if err := os.WriteFile(filepath.Join(linked, "staged.txt"), []byte("staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchCleanupCLIGit(t, linked, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(linked, "untracked.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	status, stdout, stderr := runBranchCleanupCLIForTest(t,
		"unmerged-worktree-commits", "--repo", repo, "--base", "main",
	)
	if status != 0 {
		t.Fatalf("unmerged-worktree-commits text failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{
		"基准分支：main",
		linked,
		"feature/worktree",
		"领先/落后：1/0 个提交",
		"feature worktree commit",
		"staged.txt",
		"untracked.txt",
		"不会 fetch、切换分支或修改仓库",
	} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("text output omits %q: %s", expected, stdout)
		}
	}
	if stderr != "" {
		t.Errorf("text output unexpectedly wrote to stderr: %s", stderr)
	}

	status, stdout, stderr = runBranchCleanupCLIForTest(t,
		"unmerged-worktree-commits", "--repo", repo, "--base", "main", "--json",
	)
	if status != 0 {
		t.Fatalf("unmerged-worktree-commits JSON failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	var worktrees []gitrepo.Worktree
	if err := json.Unmarshal([]byte(stdout), &worktrees); err != nil {
		t.Fatalf("decode unmerged worktree JSON: %v; output=%s", err, stdout)
	}
	if len(worktrees) != 2 {
		t.Fatalf("JSON contains %d worktrees, want 2: %+v", len(worktrees), worktrees)
	}
	var feature *gitrepo.Worktree
	for index := range worktrees {
		if worktrees[index].Path == linked {
			feature = &worktrees[index]
			break
		}
	}
	if feature == nil {
		t.Fatalf("JSON omits linked worktree %q: %+v", linked, worktrees)
	}
	if feature.BaseRef != "main" || feature.Ahead != 1 || feature.Behind != 0 {
		t.Errorf("linked worktree comparison = %+v, want base main with 1 ahead and 0 behind", *feature)
	}
	if len(feature.AheadCommits) != 1 || feature.AheadCommits[0].Subject != "feature worktree commit" {
		t.Errorf("linked worktree ahead commits = %+v, want feature worktree commit", feature.AheadCommits)
	}
	if len(feature.UncommittedFiles) != 2 {
		t.Errorf("linked worktree uncommitted files = %+v, want staged and untracked files", feature.UncommittedFiles)
	}
	if stderr != "" {
		t.Errorf("JSON output unexpectedly wrote to stderr: %s", stderr)
	}
}

func TestUnmergedWorktreeCommitsCLIHelpAndRequiredArguments(t *testing.T) {
	status, stdout, stderr := runBranchCleanupCLIForTest(t, "--help")
	if status != 0 || !strings.Contains(stdout, "unmerged-worktree-commits --repo DIR --base BRANCH [--json]") {
		t.Fatalf("top-level help omits unmerged-worktree-commits: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}

	status, stdout, stderr = runBranchCleanupCLIForTest(t, "unmerged-worktree-commits", "--help")
	if status != 0 || !strings.Contains(stdout+stderr, "不会 fetch、切换分支或修改仓库") {
		t.Errorf("command help omits read-only behavior: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--base", "main"}, expected: "请通过 --repo"},
		{args: []string{"--repo", "."}, expected: "请通过 --base"},
		{args: []string{"--repo", ".", "--base", "main", "unexpected"}, expected: "不接受位置参数"},
	} {
		args := append([]string{"unmerged-worktree-commits"}, testCase.args...)
		status, _, stderr := runBranchCleanupCLIForTest(t, args...)
		if status != 1 || !strings.Contains(stderr, testCase.expected) {
			t.Errorf("arguments %v result = status %d, stderr %s; want error containing %q", testCase.args, status, stderr, testCase.expected)
		}
	}
}
