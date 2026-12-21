package merge_preview

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewNoMergeWhenSourceIsAlreadyInTarget(t *testing.T) {
	repo := newPreviewRepo(t)
	gitPreviewTest(t, repo, "switch", "-c", "source")
	writePreviewFile(t, repo, "source.txt", "source\n")
	gitPreviewTest(t, repo, "add", "source.txt")
	gitPreviewTest(t, repo, "commit", "-m", "source commit")
	gitPreviewTest(t, repo, "branch", "target")

	result, err := Preview(repo, "refs/heads/source", "target")
	if err != nil {
		t.Fatal(err)
	}
	if result.SourceBranch != "source" || result.TargetBranch != "target" || result.Status != StatusNoMerge {
		t.Fatalf("unexpected result: %+v", result)
	}
	sourceOID := strings.TrimSpace(string(gitPreviewTest(t, repo, "rev-parse", "refs/heads/source")))
	targetOID := strings.TrimSpace(string(gitPreviewTest(t, repo, "rev-parse", "refs/heads/target")))
	if result.SourceOID != sourceOID || result.TargetOID != targetOID {
		t.Fatalf("unexpected endpoint OIDs: got source %q and target %q, want source %q and target %q", result.SourceOID, result.TargetOID, sourceOID, targetOID)
	}
	if len(result.Files) != 0 || len(result.Conflicts) != 0 {
		t.Fatalf("already-merged branches should have no changes: %+v", result)
	}
}

func TestPreviewFastForward(t *testing.T) {
	repo := newPreviewRepo(t)
	gitPreviewTest(t, repo, "switch", "-c", "source")
	writePreviewFile(t, repo, "added.txt", "new content\n")
	gitPreviewTest(t, repo, "add", "added.txt")
	gitPreviewTest(t, repo, "commit", "-m", "source commit")

	result, err := Preview(repo, "source", "main")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != StatusFastForward {
		t.Fatalf("expected fast-forward, got %+v", result)
	}
	if len(result.Files) != 1 || result.Files[0] != (File{Path: "added.txt", Status: FileStatusAdded}) {
		t.Fatalf("unexpected changed files: %+v", result.Files)
	}
}

func TestPreviewAutomaticMerge(t *testing.T) {
	repo := newPreviewRepo(t)
	gitPreviewTest(t, repo, "switch", "-c", "source")
	writePreviewFile(t, repo, "source.txt", "source\n")
	gitPreviewTest(t, repo, "add", "source.txt")
	gitPreviewTest(t, repo, "commit", "-m", "source commit")
	gitPreviewTest(t, repo, "switch", "main")
	gitPreviewTest(t, repo, "switch", "-c", "target")
	writePreviewFile(t, repo, "target.txt", "target\n")
	gitPreviewTest(t, repo, "add", "target.txt")
	gitPreviewTest(t, repo, "commit", "-m", "target commit")

	result, err := Preview(repo, "source", "target")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != StatusAutoMerge || len(result.Conflicts) != 0 {
		t.Fatalf("expected an automatic merge, got %+v", result)
	}
	if len(result.Files) != 1 || result.Files[0].Path != "source.txt" || result.Files[0].Status != FileStatusAdded {
		t.Fatalf("unexpected changed files: %+v", result.Files)
	}
}

func TestPreviewConflictIncludesBothSidesAndBase(t *testing.T) {
	repo := newPreviewRepo(t)
	gitPreviewTest(t, repo, "switch", "-c", "source")
	writePreviewFile(t, repo, "shared.txt", "source content\n")
	gitPreviewTest(t, repo, "commit", "-am", "source edit")
	gitPreviewTest(t, repo, "switch", "main")
	gitPreviewTest(t, repo, "switch", "-c", "target")
	writePreviewFile(t, repo, "shared.txt", "target content\n")
	gitPreviewTest(t, repo, "commit", "-am", "target edit")

	result, err := Preview(repo, "source", "target")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != StatusConflict || len(result.Conflicts) != 1 {
		t.Fatalf("expected one conflict, got %+v", result)
	}
	want := Conflict{
		Path:   "shared.txt",
		Base:   "base content\n",
		Target: "target content\n",
		Source: "source content\n",
	}
	if result.Conflicts[0] != want {
		t.Fatalf("unexpected conflict contents: got %+v, want %+v", result.Conflicts[0], want)
	}
	if len(result.Files) != 1 || result.Files[0] != (File{Path: "shared.txt", Status: FileStatusConflict}) {
		t.Fatalf("unexpected conflict file summary: %+v", result.Files)
	}
}

func TestPreviewAddAddConflictHasNoBaseStage(t *testing.T) {
	repo := newPreviewRepo(t)
	gitPreviewTest(t, repo, "switch", "-c", "source")
	writePreviewFile(t, repo, "added.txt", "source content\n")
	gitPreviewTest(t, repo, "add", "added.txt")
	gitPreviewTest(t, repo, "commit", "-m", "source add")
	gitPreviewTest(t, repo, "switch", "main")
	gitPreviewTest(t, repo, "switch", "-c", "target")
	writePreviewFile(t, repo, "added.txt", "target content\n")
	gitPreviewTest(t, repo, "add", "added.txt")
	gitPreviewTest(t, repo, "commit", "-m", "target add")

	result, err := Preview(repo, "source", "target")
	if err != nil {
		t.Fatal(err)
	}
	want := Conflict{Path: "added.txt", Target: "target content\n", Source: "source content\n"}
	if result.Status != StatusConflict || len(result.Conflicts) != 1 || result.Conflicts[0] != want {
		t.Fatalf("unexpected add/add conflict preview: %+v", result)
	}
	if len(result.Files) != 1 || result.Files[0] != (File{Path: "added.txt", Status: FileStatusConflict}) {
		t.Fatalf("unexpected conflict file summary: %+v", result.Files)
	}
}

func TestPreviewModifyDeleteConflictHasMissingTargetStage(t *testing.T) {
	repo := newPreviewRepo(t)
	gitPreviewTest(t, repo, "switch", "-c", "source")
	writePreviewFile(t, repo, "shared.txt", "source content\n")
	gitPreviewTest(t, repo, "commit", "-am", "source edit")
	gitPreviewTest(t, repo, "switch", "main")
	gitPreviewTest(t, repo, "switch", "-c", "target")
	gitPreviewTest(t, repo, "rm", "shared.txt")
	gitPreviewTest(t, repo, "commit", "-m", "target delete")

	result, err := Preview(repo, "source", "target")
	if err != nil {
		t.Fatal(err)
	}
	want := Conflict{Path: "shared.txt", Base: "base content\n", Source: "source content\n"}
	if result.Status != StatusConflict || len(result.Conflicts) != 1 || result.Conflicts[0] != want {
		t.Fatalf("unexpected modify/delete conflict preview: %+v", result)
	}
	if len(result.Files) != 1 || result.Files[0] != (File{Path: "shared.txt", Status: FileStatusConflict}) {
		t.Fatalf("unexpected conflict file summary: %+v", result.Files)
	}
}

func TestPreviewWithoutCommonAncestorExplainsCannotPredict(t *testing.T) {
	repo := newPreviewRepo(t)
	gitPreviewTest(t, repo, "switch", "--orphan", "unrelated")
	writePreviewFile(t, repo, "unrelated.txt", "unrelated root\n")
	gitPreviewTest(t, repo, "add", "unrelated.txt")
	gitPreviewTest(t, repo, "commit", "-m", "unrelated root")

	_, err := Preview(repo, "main", "unrelated")
	if err == nil {
		t.Fatal("Preview unexpectedly predicted a merge without a common ancestor")
	}
	if !strings.Contains(err.Error(), "无法预测合并结果") || !strings.Contains(err.Error(), "没有共同祖先") {
		t.Fatalf("unexpected no-common-ancestor error: %v", err)
	}
}

func TestPreviewDoesNotChangeHeadIndexOrWorktree(t *testing.T) {
	repo := newPreviewRepo(t)
	gitPreviewTest(t, repo, "switch", "-c", "source")
	writePreviewFile(t, repo, "shared.txt", "source content\n")
	gitPreviewTest(t, repo, "commit", "-am", "source edit")
	gitPreviewTest(t, repo, "switch", "main")
	gitPreviewTest(t, repo, "switch", "-c", "target")
	writePreviewFile(t, repo, "shared.txt", "target content\n")
	gitPreviewTest(t, repo, "commit", "-am", "target edit")
	writePreviewFile(t, repo, "staged.txt", "staged\n")
	gitPreviewTest(t, repo, "add", "staged.txt")
	writePreviewFile(t, repo, "shared.txt", "unstaged worktree edit\n")
	writePreviewFile(t, repo, "untracked.txt", "untracked\n")

	headBefore := gitPreviewTest(t, repo, "rev-parse", "HEAD")
	branchBefore := gitPreviewTest(t, repo, "symbolic-ref", "HEAD")
	indexBefore, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	statusBefore := gitPreviewTest(t, repo, "status", "--porcelain", "-z")
	sharedBefore, err := os.ReadFile(filepath.Join(repo, "shared.txt"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := Preview(repo, "source", "target"); err != nil {
		t.Fatal(err)
	}

	if got := gitPreviewTest(t, repo, "rev-parse", "HEAD"); !bytes.Equal(got, headBefore) {
		t.Fatalf("HEAD changed: before %q, after %q", headBefore, got)
	}
	if got := gitPreviewTest(t, repo, "symbolic-ref", "HEAD"); !bytes.Equal(got, branchBefore) {
		t.Fatalf("current branch changed: before %q, after %q", branchBefore, got)
	}
	indexAfter, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexAfter, indexBefore) {
		t.Fatal("index changed during merge preview")
	}
	if got := gitPreviewTest(t, repo, "status", "--porcelain", "-z"); !bytes.Equal(got, statusBefore) {
		t.Fatalf("worktree status changed: before %q, after %q", statusBefore, got)
	}
	sharedAfter, err := os.ReadFile(filepath.Join(repo, "shared.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sharedAfter, sharedBefore) {
		t.Fatalf("worktree file changed: before %q, after %q", sharedBefore, sharedAfter)
	}
}

func TestPreviewRejectsInvalidBranchesAndRepositoryPaths(t *testing.T) {
	repo := newPreviewRepo(t)
	for _, branch := range []string{"", "HEAD", "missing", "bad..name", "refs/remotes/origin/main"} {
		if _, err := Preview(repo, branch, "main"); err == nil {
			t.Errorf("Preview accepted invalid source branch %q", branch)
		}
	}
	if _, err := Preview(repo, "main", "bad..name"); err == nil {
		t.Fatal("Preview accepted invalid target branch")
	}
	if _, err := Preview(filepath.Join(repo, "missing"), "main", "main"); err == nil {
		t.Fatal("Preview accepted a path outside a repository")
	}
}

func newPreviewRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	gitPreviewTest(t, repo, "init", "-q")
	gitPreviewTest(t, repo, "config", "user.name", "Preview Test")
	gitPreviewTest(t, repo, "config", "user.email", "preview@example.test")
	writePreviewFile(t, repo, "shared.txt", "base content\n")
	gitPreviewTest(t, repo, "add", "shared.txt")
	gitPreviewTest(t, repo, "commit", "-m", "base")
	gitPreviewTest(t, repo, "branch", "-M", "main")
	return repo
}

func writePreviewFile(t *testing.T, repo, path, contents string) {
	t.Helper()
	fullPath := filepath.Join(repo, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitPreviewTest(t *testing.T, repo string, args ...string) []byte {
	t.Helper()
	commandArgs := append([]string{"-C", repo}, args...)
	command := exec.Command("git", commandArgs...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, output)
	}
	return output
}
