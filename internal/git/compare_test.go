package git

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCompareBranchesPreviewsMergeBaseChangesWithoutMutatingWorktree(t *testing.T) {
	repoPath := setupStatusRepository(t)
	mergeBase := string(gitOutput(t, repoPath, "rev-parse", "HEAD"))
	gitStatus(t, repoPath, "branch", "feature")
	gitStatus(t, repoPath, "switch", "feature")
	writeStatusFile(t, repoPath, "tracked.txt", "feature change\n")
	if err := os.Remove(filepath.Join(repoPath, "target.txt")); err != nil {
		t.Fatal(err)
	}
	gitStatus(t, repoPath, "mv", "move.txt", "renamed.txt")
	writeStatusFile(t, repoPath, "added.txt", "new text file\n")
	if err := os.WriteFile(filepath.Join(repoPath, "binary.dat"), []byte{0, 1, 2, 255}, 0o644); err != nil {
		t.Fatal(err)
	}
	gitStatus(t, repoPath, "add", "-A")
	commitStatus(t, repoPath, "feature changes")

	gitStatus(t, repoPath, "switch", "main")
	writeStatusFile(t, repoPath, "base-only.txt", "base branch change\n")
	gitStatus(t, repoPath, "add", "base-only.txt")
	commitStatus(t, repoPath, "base change")
	writeStatusFile(t, repoPath, "tracked.txt", "local worktree change\n")
	writeStatusFile(t, repoPath, "untracked.txt", "untracked local file\n")

	beforeBranch := string(gitOutput(t, repoPath, "branch", "--show-current"))
	beforeHead := string(gitOutput(t, repoPath, "rev-parse", "HEAD"))
	beforeStatus := gitOutput(t, repoPath, "status", "--porcelain=v1", "-z", "--untracked-files=all")

	comparison, err := CompareBranches(repoPath, "main", "feature")
	if err != nil {
		t.Fatalf("CompareBranches() error = %v", err)
	}
	if comparison.MergeBase != mergeBase {
		t.Errorf("merge base = %q, want %q", comparison.MergeBase, mergeBase)
	}
	if comparison.Ahead != 1 || comparison.Behind != 1 {
		t.Errorf("ahead/behind = %d/%d, want 1/1", comparison.Ahead, comparison.Behind)
	}
	if comparison.FilesChanged != 5 || comparison.DiffSummary.FilesChanged != 5 {
		t.Errorf("changed file count = %d/%d, want 5/5", comparison.FilesChanged, comparison.DiffSummary.FilesChanged)
	}

	gotFiles := make(map[string]FileChange, len(comparison.Files))
	for _, file := range comparison.Files {
		gotFiles[file.Path] = file
	}
	wantFiles := []string{"added.txt", "binary.dat", "renamed.txt", "target.txt", "tracked.txt"}
	if len(comparison.ChangedFiles) != len(wantFiles) {
		t.Fatalf("changed files = %v, want %v", comparison.ChangedFiles, wantFiles)
	}
	for index, path := range wantFiles {
		if comparison.ChangedFiles[index] != path {
			t.Errorf("changed files = %v, want %v", comparison.ChangedFiles, wantFiles)
			break
		}
	}
	for path, want := range map[string]FileChange{
		"added.txt":  {Path: "added.txt", Status: StatusAdded, Additions: 1},
		"binary.dat": {Path: "binary.dat", Status: StatusAdded, Binary: true},
		"renamed.txt": {
			Path:    "renamed.txt",
			OldPath: "move.txt",
			Status:  StatusRenamed + "100",
		},
		"target.txt":  {Path: "target.txt", Status: StatusDeleted, Deletions: 1},
		"tracked.txt": {Path: "tracked.txt", Status: StatusModified, Additions: 1, Deletions: 1},
	} {
		got, ok := gotFiles[path]
		if !ok {
			t.Errorf("missing changed file %q", path)
			continue
		}
		if got.Path != want.Path || got.OldPath != want.OldPath || got.Status != want.Status ||
			got.Additions != want.Additions || got.Deletions != want.Deletions || got.Binary != want.Binary {
			t.Errorf("file %q = %+v, want %+v", path, got, want)
		}
	}
	if comparison.Insertions != 2 || comparison.Deletions != 2 ||
		comparison.DiffSummary.Insertions != 2 || comparison.DiffSummary.Deletions != 2 {
		t.Errorf("summary insertions/deletions = %d/%d (%d/%d), want 2/2", comparison.Insertions,
			comparison.Deletions, comparison.DiffSummary.Insertions, comparison.DiffSummary.Deletions)
	}

	if got := string(gitOutput(t, repoPath, "branch", "--show-current")); got != beforeBranch {
		t.Errorf("current branch changed from %q to %q", beforeBranch, got)
	}
	if got := string(gitOutput(t, repoPath, "rev-parse", "HEAD")); got != beforeHead {
		t.Errorf("HEAD changed from %q to %q", beforeHead, got)
	}
	if got := gitOutput(t, repoPath, "status", "--porcelain=v1", "-z", "--untracked-files=all"); !bytes.Equal(got, beforeStatus) {
		t.Errorf("worktree status changed during comparison: before %q, after %q", beforeStatus, got)
	}
}
