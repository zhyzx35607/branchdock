package git

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestListBranchStatuses(t *testing.T) {
	repoPath := setupStatusRepository(t)
	gitStatus(t, repoPath, "branch", "behind")
	gitStatus(t, repoPath, "branch", "target")
	gitStatus(t, repoPath, "switch", "target")
	writeStatusFile(t, repoPath, "target.txt", "target change\n")
	gitStatus(t, repoPath, "add", "target.txt")
	commitStatus(t, repoPath, "target commit")
	gitStatus(t, repoPath, "switch", "-c", "feature")
	writeStatusFile(t, repoPath, "feature.txt", "feature commit\n")
	gitStatus(t, repoPath, "add", "feature.txt")
	commitStatus(t, repoPath, "feature commit")
	gitStatus(t, repoPath, "branch", "equal", "target")
	gitStatus(t, repoPath, "mv", "move.txt", "renamed.txt")
	writeStatusFile(t, repoPath, "tracked.txt", "unstaged change\n")
	writeStatusFile(t, repoPath, "target.txt", "staged change\n")
	gitStatus(t, repoPath, "add", "target.txt")
	writeStatusFile(t, repoPath, "untracked.txt", "untracked change\n")

	beforeBranch := string(gitOutput(t, repoPath, "branch", "--show-current"))
	beforeHead := string(gitOutput(t, repoPath, "rev-parse", "HEAD"))
	beforeStatus := gitOutput(t, repoPath, "status", "--porcelain=v1", "-z", "--untracked-files=all")

	statuses, err := ListBranchStatuses(repoPath, "refs/heads/target")
	if err != nil {
		t.Fatalf("ListBranchStatuses() error = %v", err)
	}

	gotBranches := make([]string, len(statuses))
	byBranch := make(map[string]BranchStatus, len(statuses))
	for index, status := range statuses {
		gotBranches[index] = status.Branch
		byBranch[status.Branch] = status
	}
	wantBranches := []string{"behind", "equal", "feature", "main", "target"}
	if !reflect.DeepEqual(gotBranches, wantBranches) {
		t.Fatalf("branches = %v, want %v", gotBranches, wantBranches)
	}

	for branch, want := range map[string]struct {
		ahead  int
		behind int
	}{
		"behind":  {ahead: 0, behind: 1},
		"equal":   {ahead: 0, behind: 0},
		"feature": {ahead: 1, behind: 0},
		"main":    {ahead: 0, behind: 1},
		"target":  {ahead: 0, behind: 0},
	} {
		status := byBranch[branch]
		if status.Ahead != want.ahead || status.Behind != want.behind {
			t.Errorf("%s ahead/behind = %d/%d, want %d/%d", branch, status.Ahead, status.Behind, want.ahead, want.behind)
		}
		if status.Target != "target" {
			t.Errorf("%s target = %q, want %q", branch, status.Target, "target")
		}
	}

	feature := byBranch["feature"]
	if feature.Changes != 4 || !feature.Dirty {
		t.Errorf("feature changes/dirty = %d/%t, want 4/true", feature.Changes, feature.Dirty)
	}
	if feature.LastCommit != string(gitOutput(t, repoPath, "rev-parse", "refs/heads/feature")) {
		t.Errorf("feature last commit = %q, want current feature commit", feature.LastCommit)
	}
	if feature.LastCommitMessage != "feature commit" {
		t.Errorf("feature last commit message = %q, want %q", feature.LastCommitMessage, "feature commit")
	}
	wantCommitTime := string(gitOutput(t, repoPath, "show", "-s", "--format=%cI", "refs/heads/feature"))
	if feature.LastCommitTime != wantCommitTime {
		t.Errorf("feature last commit time = %q, want %q", feature.LastCommitTime, wantCommitTime)
	}
	for _, branch := range []string{"behind", "equal", "main", "target"} {
		status := byBranch[branch]
		if status.Changes != 0 || status.Dirty {
			t.Errorf("%s changes/dirty = %d/%t, want 0/false", branch, status.Changes, status.Dirty)
		}
	}

	if got := string(gitOutput(t, repoPath, "branch", "--show-current")); got != beforeBranch {
		t.Errorf("current branch changed from %q to %q", beforeBranch, got)
	}
	if got := string(gitOutput(t, repoPath, "rev-parse", "HEAD")); got != beforeHead {
		t.Errorf("HEAD changed from %q to %q", beforeHead, got)
	}
	if got := gitOutput(t, repoPath, "status", "--porcelain=v1", "-z", "--untracked-files=all"); !bytes.Equal(got, beforeStatus) {
		t.Errorf("worktree status changed during listing: before %q, after %q", beforeStatus, got)
	}
}

func TestListBranchStatusesRejectsInvalidTarget(t *testing.T) {
	repoPath := setupStatusRepository(t)
	beforeHead := string(gitOutput(t, repoPath, "rev-parse", "HEAD"))
	if _, err := ListBranchStatuses(repoPath, "missing"); err == nil {
		t.Fatal("ListBranchStatuses() error = nil, want invalid target error")
	}
	if got := string(gitOutput(t, repoPath, "rev-parse", "HEAD")); got != beforeHead {
		t.Errorf("HEAD changed from %q to %q", beforeHead, got)
	}
}

func setupStatusRepository(t *testing.T) string {
	t.Helper()
	repoPath := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitStatus(t, repoPath, "init", "-q", "-b", "main")
	gitStatus(t, repoPath, "config", "user.name", "Status Test")
	gitStatus(t, repoPath, "config", "user.email", "status-test@example.com")
	writeStatusFile(t, repoPath, "tracked.txt", "initial\n")
	writeStatusFile(t, repoPath, "target.txt", "initial target\n")
	writeStatusFile(t, repoPath, "move.txt", "move me\n")
	gitStatus(t, repoPath, "add", "tracked.txt", "target.txt", "move.txt")
	commitStatus(t, repoPath, "initial commit")
	return repoPath
}

func writeStatusFile(t *testing.T, repoPath, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repoPath, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitStatus(t *testing.T, repoPath, message string) {
	t.Helper()
	gitStatus(t, repoPath, "-c", "user.name=Status Test", "-c", "user.email=status-test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", message, "--date=2020-01-02T03:04:05+00:00")
}

func gitStatus(t *testing.T, repoPath string, args ...string) {
	t.Helper()
	gitOutput(t, repoPath, args...)
}

func gitOutput(t *testing.T, repoPath string, args ...string) []byte {
	t.Helper()
	commandArgs := append([]string{"-C", repoPath}, args...)
	command := exec.Command("git", commandArgs...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return bytes.TrimRight(output, "\n")
}
