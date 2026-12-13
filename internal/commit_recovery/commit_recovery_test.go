package commit_recovery_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhyzx35607/branchdock/internal/commit_recovery"
)

func TestListOrdersUnreferencedCommitsFirstAndDeduplicatesReflogs(t *testing.T) {
	repo := newRecoveryRepository(t)
	lostHash := commitWithFile(t, repo, "lost.txt", "lost contents\n", "待找回的提交")
	git(t, repo, "reset", "--hard", "HEAD^")

	candidates, err := commit_recovery.List(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) == 0 {
		t.Fatal("List returned no reflog candidates")
	}
	seen := make(map[string]struct{})
	lostIndex := -1
	for index, candidate := range candidates {
		if _, exists := seen[candidate.Hash]; exists {
			t.Fatalf("candidate %s appeared more than once", candidate.Hash)
		}
		seen[candidate.Hash] = struct{}{}
		if _, err := time.Parse(time.RFC3339, candidate.Time); err != nil {
			t.Fatalf("candidate time %q is not RFC3339: %v", candidate.Time, err)
		}
		if candidate.Hash == lostHash {
			lostIndex = index
			if !candidate.Unreferenced {
				t.Fatal("reset commit was reported as referenced")
			}
			if candidate.Subject != "待找回的提交" {
				t.Fatalf("lost commit subject = %q", candidate.Subject)
			}
			if candidate.Source == "" {
				t.Fatal("lost commit has no reflog source")
			}
		}
	}
	if lostIndex < 0 {
		t.Fatalf("lost commit %s not found in candidates", lostHash)
	}
	if !candidates[0].Unreferenced {
		t.Fatalf("first candidate is reachable: %+v", candidates[0])
	}
}

func TestPreviewReturnsTextDiffsAndMarksBinaryFiles(t *testing.T) {
	repo := newRecoveryRepository(t)
	textPath := "notes with spaces.txt"
	if err := os.WriteFile(filepath.Join(repo, textPath), []byte("recovered text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "payload.bin"), []byte{0, 1, 2, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "--", textPath, "payload.bin")
	git(t, repo, "commit", "-q", "-m", "差异预览目标提交")
	hash := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))

	preview, err := commit_recovery.Preview(repo, hash)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Hash != hash || preview.Subject != "差异预览目标提交" {
		t.Fatalf("preview metadata = %+v", preview)
	}
	if len(preview.Files) != 2 {
		t.Fatalf("preview has %d files, want 2: %+v", len(preview.Files), preview.Files)
	}
	for _, file := range preview.Files {
		switch file.Path {
		case textPath:
			if file.Binary || !strings.Contains(file.Diff, "+recovered text") {
				t.Fatalf("text file preview = %+v", file)
			}
		case "payload.bin":
			if !file.Binary || file.Diff != "" {
				t.Fatalf("binary file preview = %+v", file)
			}
		default:
			t.Fatalf("unexpected preview file %q", file.Path)
		}
	}
}

func TestRecoverCreatesBranchWithoutSwitchingOrOverwriting(t *testing.T) {
	repo := newRecoveryRepository(t)
	initialHash := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	lostHash := commitWithFile(t, repo, "lost.txt", "lost contents\n", "待找回的提交")
	git(t, repo, "reset", "--hard", "HEAD^")
	git(t, repo, "branch", "keep", initialHash)
	currentBranch := strings.TrimSpace(git(t, repo, "branch", "--show-current"))
	currentHead := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))

	result, err := commit_recovery.Recover(repo, lostHash, "recovered/lost")
	if err != nil {
		t.Fatal(err)
	}
	if result.Branch != "recovered/lost" || result.Hash != lostHash {
		t.Fatalf("recover result = %+v", result)
	}
	if got := strings.TrimSpace(git(t, repo, "rev-parse", "refs/heads/recovered/lost")); got != lostHash {
		t.Fatalf("recovery branch points to %s, want %s", got, lostHash)
	}
	if got := strings.TrimSpace(git(t, repo, "branch", "--show-current")); got != currentBranch {
		t.Fatalf("current branch changed from %q to %q", currentBranch, got)
	}
	if got := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD")); got != currentHead {
		t.Fatalf("HEAD changed from %s to %s", currentHead, got)
	}

	if _, err := commit_recovery.Recover(repo, lostHash, "keep"); err == nil {
		t.Fatal("Recover overwrote an existing branch")
	}
	if got := strings.TrimSpace(git(t, repo, "rev-parse", "refs/heads/keep")); got != initialHash {
		t.Fatalf("existing branch moved from %s to %s", initialHash, got)
	}
	for _, branch := range []string{"", "invalid//branch", " leading", "trailing "} {
		if _, err := commit_recovery.Recover(repo, lostHash, branch); err == nil {
			t.Errorf("Recover accepted invalid branch name %q", branch)
		}
	}
}

func TestRecoverCommitFromDeletedBranchReflog(t *testing.T) {
	repo := newRecoveryRepository(t)
	git(t, repo, "switch", "-q", "-c", "feature")
	lostHash := commitWithFile(t, repo, "feature-only.txt", "feature contents\n", "提交后删除分支")
	git(t, repo, "switch", "-q", "main")
	git(t, repo, "branch", "-D", "feature")

	selectors := make(map[string]struct{})
	for _, record := range strings.Split(git(t, repo, "reflog", "show", "--all", "--date=unix", "--format=%H%x00%gD%x1e"), "\x1e") {
		fields := strings.Split(strings.Trim(record, "\r\n\x00"), "\x00")
		if len(fields) != 2 || !strings.EqualFold(fields[0], lostHash) {
			continue
		}
		marker := strings.LastIndex(fields[1], "@{")
		if marker > 0 {
			selectors[fields[1][:marker]] = struct{}{}
		}
	}
	if len(selectors) == 0 {
		t.Fatalf("deleted-branch commit %s has no surviving reflog selector", lostHash)
	}

	candidates, err := commit_recovery.List(repo)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, candidate := range candidates {
		if candidate.Hash != lostHash {
			continue
		}
		found = true
		if !candidate.Unreferenced {
			t.Fatal("deleted-branch commit was reported as referenced")
		}
		if _, exists := selectors[candidate.Source]; !exists {
			t.Fatalf("candidate source %q is not a surviving reflog selector: %v", candidate.Source, selectors)
		}
	}
	if !found {
		t.Fatalf("deleted-branch commit %s not found in candidates", lostHash)
	}

	if err := os.WriteFile(filepath.Join(repo, "staged.txt"), []byte("staged contents\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "--", "staged.txt")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("unstaged change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	untrackedPath := filepath.Join(repo, "untracked.txt")
	untrackedContents := []byte("untracked contents\n")
	if err := os.WriteFile(untrackedPath, untrackedContents, 0o644); err != nil {
		t.Fatal(err)
	}

	beforeHead := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	beforeBranch := strings.TrimSpace(git(t, repo, "branch", "--show-current"))
	beforeRefs := strings.Fields(git(t, repo, "show-ref"))
	beforeStatus := git(t, repo, "status", "--porcelain=v1", "--untracked-files=all")
	if !strings.Contains(beforeStatus, "A  staged.txt") || !strings.Contains(beforeStatus, " M base.txt") || !strings.Contains(beforeStatus, "?? untracked.txt") {
		t.Fatalf("test setup did not create staged, unstaged, and untracked changes: %q", beforeStatus)
	}
	beforeStagedDiff := git(t, repo, "diff", "--cached", "--binary")
	beforeUnstagedDiff := git(t, repo, "diff", "--binary")

	result, err := commit_recovery.Recover(repo, lostHash, "recovered/deleted-feature")
	if err != nil {
		t.Fatal(err)
	}
	if result.Branch != "recovered/deleted-feature" || result.Hash != lostHash {
		t.Fatalf("recover result = %+v", result)
	}
	if got := strings.TrimSpace(git(t, repo, "rev-parse", "refs/heads/recovered/deleted-feature")); got != lostHash {
		t.Fatalf("recovery branch points to %s, want %s", got, lostHash)
	}
	if got := strings.TrimSpace(git(t, repo, "branch", "--show-current")); got != beforeBranch {
		t.Fatalf("current branch changed from %q to %q", beforeBranch, got)
	}
	if got := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD")); got != beforeHead {
		t.Fatalf("HEAD changed from %s to %s", beforeHead, got)
	}

	afterRefs := strings.Fields(git(t, repo, "show-ref"))
	if len(afterRefs) != len(beforeRefs)+2 {
		t.Fatalf("ref count changed unexpectedly: before %v, after %v", beforeRefs, afterRefs)
	}
	for index := 0; index < len(beforeRefs); index += 2 {
		ref := beforeRefs[index+1]
		if got := strings.TrimSpace(git(t, repo, "rev-parse", "--verify", ref)); got != beforeRefs[index] {
			t.Errorf("existing ref %s moved from %s to %s", ref, beforeRefs[index], got)
		}
	}
	if got := strings.TrimSpace(git(t, repo, "show-ref", "--hash", "refs/heads/recovered/deleted-feature")); got != lostHash {
		t.Errorf("new recovery ref points to %s, want %s", got, lostHash)
	}

	if got := git(t, repo, "status", "--porcelain=v1", "--untracked-files=all"); got != beforeStatus {
		t.Errorf("worktree status changed from %q to %q", beforeStatus, got)
	}
	if got := git(t, repo, "diff", "--cached", "--binary"); got != beforeStagedDiff {
		t.Error("staged changes changed during recovery")
	}
	if got := git(t, repo, "diff", "--binary"); got != beforeUnstagedDiff {
		t.Error("unstaged changes changed during recovery")
	}
	if got, err := os.ReadFile(untrackedPath); err != nil {
		t.Errorf("read untracked file after recovery: %v", err)
	} else if string(got) != string(untrackedContents) {
		t.Errorf("untracked file contents changed from %q to %q", untrackedContents, got)
	}
}

func TestPreviewAndRecoverRejectInvalidCommitsAndNestedPaths(t *testing.T) {
	repo := newRecoveryRepository(t)
	nested := filepath.Join(repo, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := commit_recovery.Preview(repo, "not-a-hash"); err == nil {
		t.Fatal("Preview accepted an invalid commit id")
	}
	if _, err := commit_recovery.Recover(repo, "not-a-hash", "recovered"); err == nil {
		t.Fatal("Recover accepted an invalid commit id")
	}
	if _, err := commit_recovery.List(nested); err == nil {
		t.Fatal("List accepted a nested worktree path")
	}
}

func newRecoveryRepository(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "config", "user.name", "Recovery Test")
	git(t, repo, "config", "user.email", "recovery@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "base.txt")
	git(t, repo, "commit", "-q", "-m", "初始提交")
	return repo
}

func commitWithFile(t *testing.T, repo, name, contents, subject string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "--", name)
	git(t, repo, "commit", "-q", "-m", subject)
	return strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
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
