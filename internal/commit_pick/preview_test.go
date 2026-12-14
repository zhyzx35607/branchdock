package commit_pick

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewReturnsCommitDiffWithoutChangingWorktree(t *testing.T) {
	repo, target := newPickRepo(t, false)
	commits, err := ListCommits(target, "source")
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 {
		t.Fatalf("source commits = %d, want 1", len(commits))
	}
	wantCommit := commits[0]
	if wantCommit.Diff == "" || wantCommit.Patch != wantCommit.Diff {
		t.Fatalf("listed commit diff fields are empty or inconsistent: diff=%q patch=%q", wantCommit.Diff, wantCommit.Patch)
	}
	if !strings.Contains(wantCommit.Diff, "+已挑选") {
		t.Fatalf("listed commit diff does not contain the picked content: %q", wantCommit.Diff)
	}

	// Keep existing staged, unstaged, and untracked edits in the target while
	// ensuring the preview leaves both the worktree and index untouched.
	if err := os.WriteFile(filepath.Join(target, "staged.txt"), []byte("staged edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, target, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(target, "base.txt"), []byte("unstaged edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "untracked.txt"), []byte("untracked edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_OPTIONAL_LOCKS", "0")

	headBefore := strings.TrimSpace(gitTest(t, target, "rev-parse", "HEAD"))
	branchBefore := strings.TrimSpace(gitTest(t, target, "symbolic-ref", "HEAD"))
	statusBefore := gitTest(t, target, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	indexPath := strings.TrimSpace(gitTest(t, target, "rev-parse", "--git-path", "index"))
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(target, indexPath)
	}
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	baseBefore, err := os.ReadFile(filepath.Join(target, "base.txt"))
	if err != nil {
		t.Fatal(err)
	}

	preview, err := Preview(target, "source", wantCommit.Hash)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Hash != wantCommit.Hash || preview.Subject != wantCommit.Subject || preview.Author != wantCommit.Author || preview.Date != wantCommit.Date {
		t.Fatalf("preview metadata = %+v, want metadata from listed commit %+v", preview, wantCommit)
	}
	if len(preview.Files) != 1 || preview.Files[0].Path != "source.txt" || preview.Files[0].Status != "A" {
		t.Fatalf("preview files = %+v, want source.txt added", preview.Files)
	}
	if preview.Diff == "" || preview.Patch != preview.Diff || !strings.Contains(preview.Diff, "+已挑选") {
		t.Fatalf("preview diff fields are empty, inconsistent, or missing content: diff=%q patch=%q", preview.Diff, preview.Patch)
	}
	if preview.Diff != wantCommit.Diff {
		t.Fatalf("preview diff differs from listed commit diff\npreview: %q\nlisted: %q", preview.Diff, wantCommit.Diff)
	}

	if got := strings.TrimSpace(gitTest(t, target, "rev-parse", "HEAD")); got != headBefore {
		t.Fatalf("preview changed HEAD: before %q, after %q", headBefore, got)
	}
	if got := strings.TrimSpace(gitTest(t, target, "symbolic-ref", "HEAD")); got != branchBefore {
		t.Fatalf("preview changed current branch: before %q, after %q", branchBefore, got)
	}
	if got := gitTest(t, target, "status", "--porcelain=v1", "-z", "--untracked-files=all"); got != statusBefore {
		t.Fatalf("preview changed worktree status: before %q, after %q", statusBefore, got)
	}
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexAfter, indexBefore) {
		t.Fatal("preview changed the Git index")
	}
	baseAfter, err := os.ReadFile(filepath.Join(target, "base.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(baseAfter, baseBefore) {
		t.Fatalf("preview changed a worktree file: before %q, after %q", baseBefore, baseAfter)
	}
	if repo == target {
		t.Fatal("test requires source and target to be separate worktrees")
	}
}

func TestPreviewRejectsCommitOutsideSourceBranch(t *testing.T) {
	repo, target := newPickRepo(t, false)
	gitTest(t, repo, "switch", "-c", "unrelated", "main")
	if err := os.WriteFile(filepath.Join(repo, "unrelated.txt"), []byte("unrelated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "add", "unrelated.txt")
	gitTest(t, repo, "commit", "-m", "无关提交")
	unrelatedHash := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))

	if _, err := Preview(target, "source", unrelatedHash); err == nil {
		t.Fatal("Preview accepted a commit outside the selected source branch")
	}
}
