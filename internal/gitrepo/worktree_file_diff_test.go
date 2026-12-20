package gitrepo

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeFileDiffReportsEachChangeAreaWithoutMutatingWorktree(test *testing.T) {
	test.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	test.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	repoPath, err := os.MkdirTemp(".", "worktree-file-diff-test-")
	if err != nil {
		test.Fatalf("create worktree file diff fixture: %v", err)
	}
	test.Cleanup(func() {
		if err := os.RemoveAll(repoPath); err != nil {
			test.Errorf("remove worktree file diff fixture: %v", err)
		}
	})
	repoPath, err = filepath.Abs(repoPath)
	if err != nil {
		test.Fatalf("resolve worktree file diff fixture: %v", err)
	}
	worktreeDiffGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	worktreeDiffGit(test, repoPath, "config", "user.name", "Worktree file diff test")
	worktreeDiffGit(test, repoPath, "config", "user.email", "worktree-file-diff@example.invalid")
	worktreeDiffGit(test, repoPath, "config", "core.fsmonitor", "false")
	worktreeDiffGit(test, repoPath, "config", "core.untrackedCache", "false")

	initialFiles := map[string][]byte{
		"dual.txt":             []byte("base line\n"),
		"deleted.txt":          []byte("to be deleted\n"),
		"unstaged-deleted.txt": []byte("to be deleted without staging\n"),
		"rename-old.txt":       []byte("first line\nsecond line\nthird line\n"),
		"tracked.bin":          []byte{0, 'b', 'a', 's', 'e'},
	}
	for name, contents := range initialFiles {
		if err := os.WriteFile(filepath.Join(repoPath, name), contents, 0o644); err != nil {
			test.Fatalf("write initial file %q: %v", name, err)
		}
	}
	worktreeDiffGit(test, repoPath, "add", ".")
	worktreeDiffGit(test, repoPath, "commit", "--quiet", "-m", "create worktree file diff fixture")

	writeWorktreeDiffFile(test, repoPath, "dual.txt", "staged line\n")
	worktreeDiffGit(test, repoPath, "add", "dual.txt")
	writeWorktreeDiffFile(test, repoPath, "dual.txt", "staged line\nunstaged line\n")
	if err := os.WriteFile(filepath.Join(repoPath, "tracked.bin"), []byte{0, 0x11, 0x22}, 0o644); err != nil {
		test.Fatalf("write staged binary change: %v", err)
	}
	worktreeDiffGit(test, repoPath, "add", "tracked.bin")
	binaryContents := []byte{0, 0xff, 0x80, 'b', 'i', 'n', 'a', 'r', 'y'}
	if err := os.WriteFile(filepath.Join(repoPath, "tracked.bin"), binaryContents, 0o644); err != nil {
		test.Fatalf("write unstaged binary change: %v", err)
	}
	worktreeDiffGit(test, repoPath, "rm", "--quiet", "deleted.txt")
	if err := os.Remove(filepath.Join(repoPath, "unstaged-deleted.txt")); err != nil {
		test.Fatalf("remove unstaged-deleted.txt: %v", err)
	}
	worktreeDiffGit(test, repoPath, "mv", "rename-old.txt", "rename-new.txt")
	writeWorktreeDiffFile(test, repoPath, "rename-new.txt", "first line\nsecond line\nthird line\nunstaged rename line\n")
	writeWorktreeDiffFile(test, repoPath, "untracked dir/untracked text.txt", "untracked text\n")
	writeWorktreeDiffFile(test, repoPath, "untracked marker.txt", "GIT binary patch\nBinary files are ordinary text here\n")
	if err := os.WriteFile(filepath.Join(repoPath, "untracked.bin"), binaryContents, 0o644); err != nil {
		test.Fatalf("write untracked binary file: %v", err)
	}

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	indexPath := filepath.Join(repoPath, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		test.Fatalf("read index before file diffs: %v", err)
	}
	indexInfoBefore, err := os.Stat(indexPath)
	if err != nil {
		test.Fatalf("stat index before file diffs: %v", err)
	}
	headBefore := strings.TrimSpace(worktreeDiffGit(test, repoPath, "rev-parse", "HEAD"))

	checks := []struct {
		name       string
		path       string
		area       string
		wantStatus string
		check      func(*testing.T, WorktreeFileDiff)
	}{
		{
			name: "staged side of a file changed in both areas", path: "dual.txt", area: "staged", wantStatus: "M",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if !strings.Contains(diff.Diff, "+staged line") || strings.Contains(diff.Diff, "+unstaged line") {
					test.Errorf("staged diff = %q, want only the staged content", diff.Diff)
				}
			},
		},
		{
			name: "unstaged side of a file changed in both areas", path: "dual.txt", area: "unstaged", wantStatus: "M",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if !strings.Contains(diff.Diff, "+unstaged line") || strings.Contains(diff.Diff, "+staged line") {
					test.Errorf("unstaged diff = %q, want only the unstaged content", diff.Diff)
				}
			},
		},
		{
			name: "staged binary change", path: "tracked.bin", area: "staged", wantStatus: "M",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if !diff.Binary || diff.Diff != "" {
					test.Errorf("staged binary diff = {binary:%t diff:%q}, want binary marker and no text", diff.Binary, diff.Diff)
				}
			},
		},
		{
			name: "unstaged binary change", path: "tracked.bin", area: "unstaged", wantStatus: "M",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if !diff.Binary || diff.Diff != "" {
					test.Errorf("unstaged binary diff = {binary:%t diff:%q}, want binary marker and no text", diff.Binary, diff.Diff)
				}
			},
		},
		{
			name: "untracked text", path: "untracked dir/untracked text.txt", area: "untracked", wantStatus: "A",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if !strings.Contains(diff.Diff, "+untracked text") {
					test.Errorf("untracked diff = %q, want file content", diff.Diff)
				}
			},
		},
		{
			name: "untracked text containing binary marker phrases", path: "untracked marker.txt", area: "untracked", wantStatus: "A",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if diff.Binary || !strings.Contains(diff.Diff, "+GIT binary patch") || !strings.Contains(diff.Diff, "+Binary files are ordinary text here") {
					test.Errorf("untracked text with binary marker phrases = {binary:%t diff:%q}, want a text diff", diff.Binary, diff.Diff)
				}
			},
		},
		{
			name: "untracked binary", path: "untracked.bin", area: "untracked", wantStatus: "A",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if !diff.Binary || diff.Diff != "" {
					test.Errorf("untracked binary diff = {binary:%t diff:%q}, want binary marker and no text", diff.Binary, diff.Diff)
				}
			},
		},
		{
			name: "staged deletion", path: "deleted.txt", area: "staged", wantStatus: "D",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if !diff.Deleted || !strings.Contains(diff.Diff, "-to be deleted") {
					test.Errorf("staged deletion = {deleted:%t diff:%q}", diff.Deleted, diff.Diff)
				}
			},
		},
		{
			name: "unstaged deletion", path: "unstaged-deleted.txt", area: "unstaged", wantStatus: "D",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if !diff.Deleted || !strings.Contains(diff.Diff, "-to be deleted without staging") {
					test.Errorf("unstaged deletion = {deleted:%t diff:%q}", diff.Deleted, diff.Diff)
				}
			},
		},
		{
			name: "staged rename with a later unstaged edit", path: "rename-new.txt", area: "staged", wantStatus: "R100",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if !diff.Renamed || diff.OldPath != "rename-old.txt" || !strings.Contains(diff.Diff, "rename from rename-old.txt") || !strings.Contains(diff.Diff, "rename to rename-new.txt") || strings.Contains(diff.Diff, "+unstaged rename line") {
					test.Errorf("staged rename = {renamed:%t old_path:%q diff:%q}", diff.Renamed, diff.OldPath, diff.Diff)
				}
			},
		},
		{
			name: "unstaged edit after staged rename", path: "rename-new.txt", area: "unstaged", wantStatus: "M",
			check: func(test *testing.T, diff WorktreeFileDiff) {
				if diff.Renamed || !strings.Contains(diff.Diff, "+unstaged rename line") {
					test.Errorf("unstaged edit after rename = {renamed:%t diff:%q}", diff.Renamed, diff.Diff)
				}
			},
		},
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		test.Fatalf("get current directory: %v", err)
	}

	for _, check := range checks {
		test.Run(check.name, func(test *testing.T) {
			worktreePath := repoPath
			if check.area == "untracked" && check.path == "untracked dir/untracked text.txt" {
				worktreePath, err = filepath.Rel(workingDirectory, repoPath)
				if err != nil {
					test.Fatalf("make worktree path relative: %v", err)
				}
			}
			diff, err := repo.WorktreeFileDiff(worktreePath, check.path, check.area)
			if err != nil {
				test.Fatalf("WorktreeFileDiff(%q, %q): %v", check.path, check.area, err)
			}
			if diff.Path != check.path || diff.Area != check.area || diff.Status != check.wantStatus {
				test.Errorf("WorktreeFileDiff() metadata = {path:%q area:%q status:%q}, want {path:%q area:%q status:%q}", diff.Path, diff.Area, diff.Status, check.path, check.area, check.wantStatus)
			}
			check.check(test, diff)
		})
	}

	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		test.Fatalf("read index after file diffs: %v", err)
	}
	if !bytes.Equal(indexAfter, indexBefore) {
		test.Error("WorktreeFileDiff changed the Git index bytes")
	}
	indexInfoAfter, err := os.Stat(indexPath)
	if err != nil {
		test.Fatalf("stat index after file diffs: %v", err)
	}
	if !indexInfoAfter.ModTime().Equal(indexInfoBefore.ModTime()) {
		test.Errorf("WorktreeFileDiff changed the index mtime: %v -> %v", indexInfoBefore.ModTime(), indexInfoAfter.ModTime())
	}
	if headAfter := strings.TrimSpace(worktreeDiffGit(test, repoPath, "rev-parse", "HEAD")); headAfter != headBefore {
		test.Errorf("WorktreeFileDiff changed HEAD from %s to %s", headBefore, headAfter)
	}
	unchangedFiles := map[string][]byte{
		"dual.txt":                         []byte("staged line\nunstaged line\n"),
		"rename-new.txt":                   []byte("first line\nsecond line\nthird line\nunstaged rename line\n"),
		"untracked dir/untracked text.txt": []byte("untracked text\n"),
		"untracked marker.txt":             []byte("GIT binary patch\nBinary files are ordinary text here\n"),
		"tracked.bin":                      binaryContents,
		"untracked.bin":                    binaryContents,
	}
	for name, expected := range unchangedFiles {
		actual, err := os.ReadFile(filepath.Join(repoPath, name))
		if err != nil {
			test.Fatalf("read file %q after file diffs: %v", name, err)
		}
		if !bytes.Equal(actual, expected) {
			test.Errorf("WorktreeFileDiff changed %q: got %q, want %q", name, actual, expected)
		}
	}
	for _, name := range []string{"deleted.txt", "unstaged-deleted.txt", "rename-old.txt"} {
		if _, err := os.Lstat(filepath.Join(repoPath, name)); !os.IsNotExist(err) {
			test.Errorf("WorktreeFileDiff unexpectedly restored %q: err = %v", name, err)
		}
	}
}

func TestWorktreeFileDiffUsesRequestedLinkedWorktree(test *testing.T) {
	test.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	test.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	repo, worktrees := newReadOnlyStatusRepo(test)
	if len(worktrees) != 2 {
		test.Fatalf("newReadOnlyStatusRepo() returned %d worktrees, want 2", len(worktrees))
	}

	changes := []struct {
		area string
		path string
		main string
		link string
	}{
		{area: "staged", path: "staged.txt", main: "main staged change", link: "linked staged change"},
		{area: "unstaged", path: "unstaged.txt", main: "main unstaged change", link: "linked unstaged change"},
		{area: "untracked", path: "untracked.txt", main: "main untracked change", link: "linked untracked change"},
	}
	for _, change := range changes {
		writeReadOnlyStatusFile(test, filepath.Join(worktrees[0].path, change.path), change.main+"\n")
		writeReadOnlyStatusFile(test, filepath.Join(worktrees[1].path, change.path), change.link+"\n")
		if change.area == "staged" {
			readOnlyStatusGit(test, worktrees[0].path, "add", change.path)
			readOnlyStatusGit(test, worktrees[1].path, "add", change.path)
		}
	}

	for _, target := range []struct {
		name string
		path string
		want string
	}{
		{name: "main worktree", path: worktrees[0].path, want: "main"},
		{name: "linked worktree", path: worktrees[1].path, want: "linked"},
	} {
		test.Run(target.name, func(test *testing.T) {
			for _, change := range changes {
				diff, err := repo.WorktreeFileDiff(target.path, change.path, change.area)
				if err != nil {
					test.Fatalf("WorktreeFileDiff(%q, %q, %q): %v", target.path, change.path, change.area, err)
				}
				expected := target.want + " " + change.area + " change"
				if !strings.Contains(diff.Diff, "+"+expected) {
					test.Errorf("%s diff for %s = %q, want %q", target.name, change.area, diff.Diff, expected)
				}
			}
		})
	}
}

func writeWorktreeDiffFile(test *testing.T, root, name, contents string) {
	test.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		test.Fatalf("create directory for %q: %v", name, err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		test.Fatalf("write %q: %v", name, err)
	}
}

func worktreeDiffGit(test *testing.T, directory string, args ...string) string {
	test.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		test.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}
