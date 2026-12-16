package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gitstatus "github.com/zhyzx35607/branchdock/internal/git"
)

func TestBranchStatusCommandUsesSharedStatusAPIAndRemainsReadOnly(t *testing.T) {
	repo := newStandaloneBranchCleanupRepo(t)
	standaloneBranchCleanupGit(t, repo, "switch", "-c", "feature/status")
	if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	standaloneBranchCleanupGit(t, repo, "add", "feature.txt")
	standaloneBranchCleanupGit(t, repo, "commit", "--quiet", "-m", "feature status commit")
	standaloneBranchCleanupGit(t, repo, "switch", "main")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("modified\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	branchBefore := strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "branch", "--show-current"))
	headBefore := strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "rev-parse", "HEAD"))
	worktreeBefore := standaloneBranchCleanupGit(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	var stdout, stderr bytes.Buffer
	err := run([]string{"branch-status", "--repo", repo, "--target", "main", "--json"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("branch-status JSON failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	var statuses []gitstatus.BranchStatus
	if err := json.Unmarshal(stdout.Bytes(), &statuses); err != nil {
		t.Fatalf("decode branch-status JSON: %v; output=%s", err, stdout.String())
	}
	if len(statuses) != 2 {
		t.Fatalf("branch-status JSON has %d entries, want 2: %+v", len(statuses), statuses)
	}
	byBranch := map[string]gitstatus.BranchStatus{}
	for _, status := range statuses {
		byBranch[status.Branch] = status
	}
	if mainStatus := byBranch["main"]; mainStatus.Target != "main" || mainStatus.Changes != 2 || !mainStatus.Dirty {
		t.Errorf("main branch status = %+v, want target main and 2 dirty worktree changes", mainStatus)
	}
	if featureStatus := byBranch["feature/status"]; featureStatus.Ahead != 1 || featureStatus.Behind != 0 || featureStatus.Changes != 0 || featureStatus.Dirty {
		t.Errorf("unchecked-out feature status = %+v, want 1 ahead, 0 behind and 0 worktree changes", featureStatus)
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"branch-status", "--repo", repo, "--target", "main"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("branch-status text output failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	normalizedOutput := strings.Join(strings.Fields(stdout.String()), " ")
	for _, expected := range []string{"未检出到工作区的分支改动数显示为 0；这不代表工作区干净。", "main main 0 0 2", "feature/status main 1 0 0"} {
		if !strings.Contains(normalizedOutput, expected) {
			t.Errorf("branch-status text output omits %q: %s", expected, stdout.String())
		}
	}
	if got := strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "branch", "--show-current")); got != branchBefore {
		t.Errorf("current branch changed from %q to %q", branchBefore, got)
	}
	if got := strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "rev-parse", "HEAD")); got != headBefore {
		t.Errorf("HEAD changed from %q to %q", headBefore, got)
	}
	if got := standaloneBranchCleanupGit(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all"); got != worktreeBefore {
		t.Errorf("worktree status changed during branch-status: before %q, after %q", worktreeBefore, got)
	}
}

func TestBranchStatusCommandHelpAndRequiresTarget(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run([]string{"--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "branch-status --repo DIR --target BRANCH") {
		t.Fatalf("top-level help omits branch-status: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	err = run([]string{"branch-status", "--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String()+stderr.String(), "不代表工作区干净") {
		t.Errorf("branch-status help omits worktree caveat: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	err = run([]string{"branch-status", "--repo", "."}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "请通过 --target") {
		t.Errorf("missing target error = %v, want a localized --target error", err)
	}
}
