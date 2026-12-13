package branch_rename_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_rename"
)

func TestRenameCurrentBranchInSelectedLinkedWorktree(t *testing.T) {
	repo := newRepository(t)
	worktree := filepath.Join(t.TempDir(), "selected")
	git(t, repo, "worktree", "add", "-q", "-b", "feature/old", worktree, "main")

	result, err := branch_rename.Rename(worktree, "feature/new")
	if err != nil {
		t.Fatal(err)
	}
	if result.OldBranch != "feature/old" || result.NewBranch != "feature/new" {
		t.Fatalf("rename result = %+v", result)
	}
	if got := strings.TrimSpace(git(t, worktree, "branch", "--show-current")); got != "feature/new" {
		t.Fatalf("selected worktree current branch = %q", got)
	}
	if got := strings.TrimSpace(git(t, repo, "branch", "--show-current")); got != "main" {
		t.Fatalf("other worktree current branch changed to %q", got)
	}
	if branchExists(t, repo, "feature/old") || !branchExists(t, repo, "feature/new") {
		t.Fatal("branch refs do not match rename result")
	}
}

func TestRenameRequiresExactWorktreeRoot(t *testing.T) {
	repo := newRepository(t)
	nested := filepath.Join(repo, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := branch_rename.Rename(nested, "renamed"); err == nil {
		t.Fatal("rename accepted a directory inside the worktree")
	}
	if got := strings.TrimSpace(git(t, repo, "branch", "--show-current")); got != "main" {
		t.Fatalf("current branch changed after rejecting nested path: %q", got)
	}
}

func TestRenameRejectsUnregisteredLinkedWorktreePath(t *testing.T) {
	repo := newRepository(t)
	worktree := filepath.Join(t.TempDir(), "selected")
	git(t, repo, "worktree", "add", "-q", "-b", "feature/old", worktree, "main")
	moved := filepath.Join(filepath.Dir(worktree), "moved")
	if err := os.Rename(worktree, moved); err != nil {
		t.Fatal(err)
	}

	if _, err := branch_rename.Rename(moved, "feature/new"); err == nil {
		t.Fatal("rename accepted a linked worktree path not registered with Git")
	}
	if !branchExists(t, repo, "feature/old") || branchExists(t, repo, "feature/new") {
		t.Fatal("branch refs changed after rejecting an unregistered worktree path")
	}
}

func TestRenameRejectsDetachedHead(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "checkout", "--detach", "-q")
	if _, err := branch_rename.Rename(repo, "renamed"); err == nil {
		t.Fatal("rename accepted a detached HEAD")
	}
	if got := strings.TrimSpace(git(t, repo, "branch", "--show-current")); got != "" {
		t.Fatalf("HEAD is no longer detached: %q", got)
	}
}

func TestRenameRejectsInvalidExistingAndSameTarget(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "branch", "already-there")

	for _, target := range []string{"", "feature//bad", "bad..name", " leading", "trailing "} {
		t.Run("invalid/"+target, func(t *testing.T) {
			if _, err := branch_rename.Rename(repo, target); err == nil {
				t.Fatalf("rename accepted invalid target %q", target)
			}
		})
	}
	for _, target := range []string{"already-there", "main"} {
		t.Run("unavailable/"+target, func(t *testing.T) {
			if _, err := branch_rename.Rename(repo, target); err == nil {
				t.Fatalf("rename accepted unavailable target %q", target)
			}
		})
	}
	if got := strings.TrimSpace(git(t, repo, "branch", "--show-current")); got != "main" {
		t.Fatalf("current branch changed after rejected rename: %q", got)
	}
}

func TestRenameAllowsGitToRejectTargetCheckedOutElsewhere(t *testing.T) {
	repo := newRepository(t)
	other := filepath.Join(t.TempDir(), "other")
	git(t, repo, "worktree", "add", "-q", "-b", "other", other, "main")

	if _, err := branch_rename.Rename(repo, "other"); err == nil {
		t.Fatal("rename accepted a target branch checked out in another worktree")
	}
	if got := strings.TrimSpace(git(t, repo, "branch", "--show-current")); got != "main" {
		t.Fatalf("current branch changed after rejected rename: %q", got)
	}
}

func newRepository(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "config", "user.name", "Test User")
	git(t, repo, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "base.txt")
	git(t, repo, "commit", "-q", "-m", "initial")
	return repo
}

func branchExists(t *testing.T, repo, branch string) bool {
	t.Helper()
	command := exec.Command("git", "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	command.Dir = repo
	return command.Run() == nil
}

func git(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
