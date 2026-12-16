package git

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportCommitRangePatchProducesApplicableBinaryPatch(t *testing.T) {
	repoPath := setupStatusRepository(t)
	writeStatusFile(t, repoPath, "tracked.txt", "before\ncontext\nafter\n")
	gitStatus(t, repoPath, "add", "tracked.txt")
	commitStatus(t, repoPath, "更新基准上下文")
	gitStatus(t, repoPath, "switch", "-c", "feature")
	writeStatusFile(t, repoPath, "tracked.txt", "before\ntarget text\nafter\n")
	binaryContents := []byte{0, 1, 2, 127, 128, 255}
	if err := os.WriteFile(filepath.Join(repoPath, "binary.dat"), binaryContents, 0o644); err != nil {
		t.Fatal(err)
	}
	gitStatus(t, repoPath, "mv", "move.txt", "renamed.txt")
	gitStatus(t, repoPath, "add", "tracked.txt", "binary.dat")
	commitStatus(t, repoPath, "目标分支更改")
	gitStatus(t, repoPath, "switch", "main")
	writeStatusFile(t, repoPath, "main-only.txt", "仅主线存在\n")
	gitStatus(t, repoPath, "add", "main-only.txt")
	commitStatus(t, repoPath, "主线分支更改")
	gitStatus(t, repoPath, "config", "diff.context", "0")
	gitStatus(t, repoPath, "config", "diff.noprefix", "true")
	gitStatus(t, repoPath, "config", "diff.mnemonicPrefix", "true")
	gitStatus(t, repoPath, "config", "diff.relative", "true")
	gitStatus(t, repoPath, "config", "diff.renames", "true")

	patch, err := ExportCommitRangePatch(repoPath, "main..feature")
	if err != nil {
		t.Fatalf("ExportCommitRangePatch() error = %v", err)
	}
	if !bytes.Contains(patch, []byte("+target text")) {
		t.Errorf("patch %q does not contain expected text change", patch)
	}
	if !bytes.Contains(patch, []byte("GIT binary patch")) {
		t.Errorf("patch %q does not contain a binary patch", patch)
	}
	if !bytes.Contains(patch, []byte("diff --git a/tracked.txt b/tracked.txt")) {
		t.Errorf("patch %q does not use standard Git path prefixes", patch)
	}
	if bytes.Contains(patch, []byte("rename from ")) || !bytes.Contains(patch, []byte("deleted file mode ")) || !bytes.Contains(patch, []byte("new file mode ")) {
		t.Errorf("patch %q does not express renames as applicable add/delete changes", patch)
	}
	if !bytes.Contains(patch, []byte(" before\n-context\n+target text\n after\n")) {
		t.Errorf("patch %q does not use standard three-line context", patch)
	}

	patchPath := filepath.Join(t.TempDir(), "range.patch")
	if err := os.WriteFile(patchPath, patch, 0o600); err != nil {
		t.Fatal(err)
	}
	gitStatus(t, repoPath, "apply", "--check", patchPath)
	gitStatus(t, repoPath, "apply", patchPath)
	if got, err := os.ReadFile(filepath.Join(repoPath, "tracked.txt")); err != nil {
		t.Fatal(err)
	} else if string(got) != "before\ntarget text\nafter\n" {
		t.Errorf("tracked.txt after applying patch = %q, want %q", got, "before\ntarget text\nafter\n")
	}
	if got, err := os.ReadFile(filepath.Join(repoPath, "binary.dat")); err != nil {
		t.Fatal(err)
	} else if !bytes.Equal(got, binaryContents) {
		t.Errorf("binary.dat after applying patch = %v, want %v", got, binaryContents)
	}
	if _, err := os.Stat(filepath.Join(repoPath, "main-only.txt")); !os.IsNotExist(err) {
		t.Errorf("main-only.txt after applying patch exists or cannot be checked: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoPath, "move.txt")); !os.IsNotExist(err) {
		t.Errorf("move.txt after applying patch exists or cannot be checked: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(repoPath, "renamed.txt")); err != nil {
		t.Fatal(err)
	} else if string(got) != "move me\n" {
		t.Errorf("renamed.txt after applying patch = %q, want %q", got, "move me\n")
	}
}

func TestExportCommitRangePatchRejectsInvalidAndEmptyRanges(t *testing.T) {
	repoPath := setupStatusRepository(t)
	for _, test := range []struct {
		rangeValue string
		wantError  string
	}{
		{rangeValue: "", wantError: "non-empty two-dot range"},
		{rangeValue: "main", wantError: "two-dot operator"},
		{rangeValue: "main...main", wantError: "two-dot operator"},
		{rangeValue: "main..", wantError: "both base and target"},
		{rangeValue: "..main", wantError: "both base and target"},
		{rangeValue: "main..missing", wantError: "invalid target revision"},
	} {
		t.Run(test.rangeValue, func(t *testing.T) {
			_, err := ExportCommitRangePatch(repoPath, test.rangeValue)
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("ExportCommitRangePatch(%q) error = %v, want an error containing %q", test.rangeValue, err, test.wantError)
			}
		})
	}

	_, err := ExportCommitRangePatch(repoPath, "main..main")
	if err == nil || !strings.Contains(err.Error(), "has no changes") {
		t.Fatalf("ExportCommitRangePatch(main..main) error = %v, want no-changes error", err)
	}
}

func TestExportCommitRangePatchDoesNotMutateRepository(t *testing.T) {
	repoPath := setupStatusRepository(t)
	gitStatus(t, repoPath, "switch", "-c", "feature")
	writeStatusFile(t, repoPath, "tracked.txt", "committed target\n")
	gitStatus(t, repoPath, "add", "tracked.txt")
	commitStatus(t, repoPath, "目标更改")
	gitStatus(t, repoPath, "switch", "main")
	writeStatusFile(t, repoPath, "tracked.txt", "staged content\n")
	writeStatusFile(t, repoPath, "staged.txt", "staged addition\n")
	gitStatus(t, repoPath, "add", "tracked.txt", "staged.txt")
	writeStatusFile(t, repoPath, "tracked.txt", "unstaged content\n")
	writeStatusFile(t, repoPath, "untracked.txt", "untracked content\n")

	beforeBranch := gitOutput(t, repoPath, "branch", "--show-current")
	beforeHead := gitOutput(t, repoPath, "rev-parse", "HEAD")
	beforeRefs := gitOutput(t, repoPath, "for-each-ref", "--format=%(refname) %(objectname)")
	beforeStatus := gitOutput(t, repoPath, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	beforeIndex, err := os.ReadFile(filepath.Join(repoPath, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	beforeFiles := make(map[string][]byte)
	for _, name := range []string{"tracked.txt", "staged.txt", "untracked.txt"} {
		contents, err := os.ReadFile(filepath.Join(repoPath, name))
		if err != nil {
			t.Fatal(err)
		}
		beforeFiles[name] = contents
	}

	if _, err := ExportCommitRangePatch(repoPath, "main..feature"); err != nil {
		t.Fatalf("ExportCommitRangePatch() error = %v", err)
	}

	if got := gitOutput(t, repoPath, "branch", "--show-current"); !bytes.Equal(got, beforeBranch) {
		t.Errorf("current branch changed from %q to %q", beforeBranch, got)
	}
	if got := gitOutput(t, repoPath, "rev-parse", "HEAD"); !bytes.Equal(got, beforeHead) {
		t.Errorf("HEAD changed from %q to %q", beforeHead, got)
	}
	if got := gitOutput(t, repoPath, "for-each-ref", "--format=%(refname) %(objectname)"); !bytes.Equal(got, beforeRefs) {
		t.Errorf("refs changed from %q to %q", beforeRefs, got)
	}
	if got := gitOutput(t, repoPath, "status", "--porcelain=v1", "-z", "--untracked-files=all"); !bytes.Equal(got, beforeStatus) {
		t.Errorf("worktree status changed from %q to %q", beforeStatus, got)
	}
	if got, err := os.ReadFile(filepath.Join(repoPath, ".git", "index")); err != nil {
		t.Fatal(err)
	} else if !bytes.Equal(got, beforeIndex) {
		t.Error("index changed during patch export")
	}
	for name, want := range beforeFiles {
		got, err := os.ReadFile(filepath.Join(repoPath, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s changed from %q to %q", name, want, got)
		}
	}
}
