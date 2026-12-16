package working_tree_patch_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/working_tree_patch"
)

func TestExportSeparatesStagedAndUnstagedPatches(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "both.txt", "base\n")
	write(t, repo, "unstaged.txt", "base\n")
	write(t, repo, "deleted.txt", "delete me\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "base")

	write(t, repo, "both.txt", "staged version\n")
	write(t, repo, "staged-add.txt", "new staged file\n")
	git(t, repo, "add", "both.txt", "staged-add.txt")
	write(t, repo, "both.txt", "unstaged version\n")
	write(t, repo, "unstaged.txt", "unstaged change\n")
	if err := os.Remove(filepath.Join(repo, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "deleted.txt")
	write(t, repo, "local-untracked.txt", "not part of either diff source\n")

	before := snapshot(t, repo)
	staged, err := working_tree_patch.Export(repo, working_tree_patch.SourceStaged, []string{"both.txt", "staged-add.txt", "deleted.txt", "local-untracked.txt"})
	if err != nil {
		t.Fatal(err)
	}
	unstaged, err := working_tree_patch.Export(repo, working_tree_patch.SourceUnstaged, []string{"both.txt", "unstaged.txt", "local-untracked.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if staged.Empty || !strings.Contains(staged.Patch, "+staged version") || strings.Contains(staged.Patch, "+unstaged version") {
		t.Fatalf("staged patch did not reflect only the index snapshot: %q", staged.Patch)
	}
	if unstaged.Empty || !strings.Contains(unstaged.Patch, "+unstaged version") || strings.Contains(unstaged.Patch, "+staged version") {
		t.Fatalf("unstaged patch did not reflect only the worktree delta: %q", unstaged.Patch)
	}
	if !strings.Contains(staged.Patch, "staged-add.txt") || !strings.Contains(staged.Patch, "deleted.txt") {
		t.Fatalf("staged patch omitted staged add/delete: %q", staged.Patch)
	}
	if !strings.Contains(unstaged.Patch, "unstaged.txt") || strings.Contains(unstaged.Patch, "local-untracked.txt") {
		t.Fatalf("unstaged patch has incorrect file coverage: %q", unstaged.Patch)
	}
	if len(staged.UntrackedFiles) != 1 || staged.UntrackedFiles[0] != "local-untracked.txt" {
		t.Fatalf("untracked warning = %v, want local-untracked.txt", staged.UntrackedFiles)
	}
	assertUnchanged(t, repo, before)
}

func TestExportSelectedPathsTreatsGitPathspecCharactersLiterally(t *testing.T) {
	repo := initRepo(t)
	paths := []string{"space name.txt", "wild*.txt", ":(exclude)secret.txt", "-leading-dash.txt", "ordinary.txt"}
	for _, path := range paths {
		write(t, repo, path, "before\n")
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "base")
	for _, path := range paths {
		write(t, repo, path, "after\n")
	}
	selected := []string{paths[0], paths[1], paths[2], paths[3]}
	result, err := working_tree_patch.Export(repo, working_tree_patch.SourceUnstaged, selected)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != len(selected) {
		t.Fatalf("selected file list = %+v, want %d files", result.Files, len(selected))
	}
	for _, path := range selected {
		if !strings.Contains(result.Patch, "b/"+path) {
			t.Errorf("patch omitted selected literal path %q: %q", path, result.Patch)
		}
	}
	if strings.Contains(result.Patch, "ordinary.txt") {
		t.Fatalf("patch included unselected ordinary.txt: %q", result.Patch)
	}
}

func TestListIdentifiesStagedUnstagedRenameAndUntrackedFiles(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "rename old.txt", "renamed data\n")
	write(t, repo, "both.txt", "base\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "base")
	git(t, repo, "mv", "rename old.txt", "rename new.txt")
	write(t, repo, "both.txt", "staged\n")
	git(t, repo, "add", "both.txt")
	write(t, repo, "both.txt", "worktree\n")
	write(t, repo, "untracked.txt", "untracked\n")

	status, err := working_tree_patch.List(repo)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]working_tree_patch.StatusFile, len(status.Files))
	for _, file := range status.Files {
		files[file.Path] = file
	}
	if both := files["both.txt"]; !both.Staged || !both.Unstaged {
		t.Fatalf("both.txt status = %+v, want staged and unstaged", both)
	}
	if rename := files["rename new.txt"]; rename.OldPath != "rename old.txt" || !rename.Staged {
		t.Fatalf("rename status = %+v, want source path and staged flag", rename)
	}
	if untracked := files["untracked.txt"]; !untracked.Untracked {
		t.Fatalf("untracked status = %+v, want untracked", untracked)
	}
}

func TestExportPreservesBinaryPatchAndSelectedUntrackedWarning(t *testing.T) {
	repo := initRepo(t)
	binary := []byte{0x00, 0x01, 0x10, 0x80, 0xff}
	writeBytes(t, repo, "binary.dat", binary)
	git(t, repo, "add", "binary.dat")
	git(t, repo, "commit", "-q", "-m", "binary baseline")
	writeBytes(t, repo, "binary.dat", []byte{0x00, 0x01, 0x11, 0x80, 0xff})
	write(t, repo, "new untracked.txt", "new local file\n")

	result, err := working_tree_patch.Export(repo, working_tree_patch.SourceUnstaged, []string{"binary.dat", "new untracked.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != "binary.dat" || !result.Files[0].Binary {
		t.Fatalf("binary file metadata = %+v, want binary.dat marked binary", result.Files)
	}
	if !strings.Contains(result.Patch, "GIT binary patch") || !strings.Contains(result.Patch, "index ") {
		t.Fatalf("binary patch lacks full binary payload or full object ids: %q", result.Patch)
	}
	if len(result.UntrackedFiles) != 1 || result.UntrackedFiles[0] != "new untracked.txt" {
		t.Fatalf("untracked warning = %v, want new untracked.txt", result.UntrackedFiles)
	}
	if strings.Contains(result.Patch, "new untracked.txt") {
		t.Fatalf("untracked file was silently included in patch: %q", result.Patch)
	}
}

func TestExportEmptyAndRejectsInvalidSourceOrPath(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "base.txt", "base\n")
	git(t, repo, "add", "base.txt")
	git(t, repo, "commit", "-q", "-m", "base")

	result, err := working_tree_patch.Export(repo, working_tree_patch.SourceStaged, []string{"base.txt"})
	if err != nil || !result.Empty || result.Patch != "" || result.Files == nil {
		t.Fatalf("empty result = %+v, error = %v", result, err)
	}
	if _, err := working_tree_patch.Export(repo, working_tree_patch.SourceStaged, nil); err == nil {
		t.Fatal("nil selected paths were accepted")
	}
	if _, err := working_tree_patch.Export(repo, working_tree_patch.SourceStaged, []string{}); err == nil {
		t.Fatal("empty selected paths were accepted")
	}
	if _, err := working_tree_patch.Export(repo, "invalid", nil); err == nil {
		t.Fatal("invalid source was accepted")
	}
	if _, err := working_tree_patch.Export(repo, working_tree_patch.SourceStaged, []string{""}); err == nil {
		t.Fatal("empty selected path was accepted")
	}
}

func TestExportSelectingOnlyUntrackedFileReturnsEmptyPatchAndWarning(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "tracked.txt", "base\n")
	git(t, repo, "add", "tracked.txt")
	git(t, repo, "commit", "-q", "-m", "base")
	write(t, repo, "tracked.txt", "unselected tracked change\n")
	write(t, repo, "local-untracked.txt", "not included in a patch\n")

	before := snapshot(t, repo)
	result, err := working_tree_patch.Export(repo, working_tree_patch.SourceUnstaged, []string{"local-untracked.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Empty || result.Patch != "" || len(result.Files) != 0 {
		t.Fatalf("untracked-only export = %+v, want an empty patch and no changed files", result)
	}
	if len(result.UntrackedFiles) != 1 || result.UntrackedFiles[0] != "local-untracked.txt" {
		t.Fatalf("untracked warning = %v, want local-untracked.txt", result.UntrackedFiles)
	}
	assertUnchanged(t, repo, before)
}

type repositorySnapshot struct {
	status     []byte
	stagedDiff []byte
	workDiff   []byte
	head       string
	index      []byte
}

func snapshot(t *testing.T, repo string) repositorySnapshot {
	t.Helper()
	index, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	return repositorySnapshot{
		status:     []byte(git(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")),
		stagedDiff: []byte(git(t, repo, "diff", "--cached", "--binary")),
		workDiff:   []byte(git(t, repo, "diff", "--binary")),
		head:       strings.TrimSpace(git(t, repo, "rev-parse", "HEAD")),
		index:      index,
	}
}

func assertUnchanged(t *testing.T, repo string, before repositorySnapshot) {
	t.Helper()
	after := snapshot(t, repo)
	if !bytes.Equal(after.status, before.status) || !bytes.Equal(after.stagedDiff, before.stagedDiff) || !bytes.Equal(after.workDiff, before.workDiff) || after.head != before.head || !bytes.Equal(after.index, before.index) {
		t.Fatal("export changed repository status, index, diff, or HEAD")
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git(t, repo, "init", "-q", "--initial-branch=main")
	git(t, repo, "config", "user.name", "Working Tree Patch Test")
	git(t, repo, "config", "user.email", "working-tree-patch@example.invalid")
	return repo
}

func git(t *testing.T, repo string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", repo}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

func write(t *testing.T, root, name, content string) {
	t.Helper()
	writeBytes(t, root, name, []byte(content))
}

func writeBytes(t *testing.T, root, name string, content []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), content, 0o644); err != nil {
		t.Fatal(err)
	}
}
