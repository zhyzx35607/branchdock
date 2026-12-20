package gitrepo

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOverlappingWorktreeChangesAggregatesSharedPathsReadOnly(test *testing.T) {
	test.Setenv("GIT_OPTIONAL_LOCKS", "1")
	test.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	test.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	repo, worktrees := newReadOnlyStatusRepo(test)
	mainPath := worktrees[0].path
	linkedPath := worktrees[1].path

	writeReadOnlyStatusFile(test, filepath.Join(mainPath, "shared-mixed.txt"), "staged in main\n")
	readOnlyStatusGit(test, mainPath, "add", "shared-mixed.txt")
	writeReadOnlyStatusFile(test, filepath.Join(linkedPath, "shared-mixed.txt"), "untracked in linked\n")
	writeReadOnlyStatusFile(test, filepath.Join(mainPath, "only-main.txt"), "not shared\n")

	indexSnapshots := make(map[string]struct {
		data    []byte
		modTime int64
	}, len(worktrees))
	for _, worktree := range worktrees {
		data, err := os.ReadFile(worktree.indexPath)
		if err != nil {
			test.Fatalf("read index %q before query: %v", worktree.indexPath, err)
		}
		info, err := os.Stat(worktree.indexPath)
		if err != nil {
			test.Fatalf("stat index %q before query: %v", worktree.indexPath, err)
		}
		indexSnapshots[worktree.indexPath] = struct {
			data    []byte
			modTime int64
		}{data: data, modTime: info.ModTime().UnixNano()}
	}

	want := []OverlappingWorktreeFile{
		{
			Path: "shared-mixed.txt",
			Worktrees: []WorktreeFileChange{
				{WorktreePath: linkedPath, Branch: "linked", Status: "??", Unstaged: true, Untracked: true},
				{WorktreePath: mainPath, Branch: "main", Status: "A ", Staged: true},
			},
		},
		{
			Path: "staged.txt",
			Worktrees: []WorktreeFileChange{
				{WorktreePath: linkedPath, Branch: "linked", Status: "M ", Staged: true},
				{WorktreePath: mainPath, Branch: "main", Status: "M ", Staged: true},
			},
		},
		{
			Path: "unstaged.txt",
			Worktrees: []WorktreeFileChange{
				{WorktreePath: linkedPath, Branch: "linked", Status: " M", Unstaged: true},
				{WorktreePath: mainPath, Branch: "main", Status: " M", Unstaged: true},
			},
		},
		{
			Path: "untracked.txt",
			Worktrees: []WorktreeFileChange{
				{WorktreePath: linkedPath, Branch: "linked", Status: "??", Unstaged: true, Untracked: true},
				{WorktreePath: mainPath, Branch: "main", Status: "??", Unstaged: true, Untracked: true},
			},
		},
	}

	got, err := repo.OverlappingWorktreeChanges()
	if err != nil {
		test.Fatalf("OverlappingWorktreeChanges(): %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		test.Errorf("OverlappingWorktreeChanges() = %#v, want %#v", got, want)
	}
	gotAgain, err := repo.OverlappingWorktreeChanges()
	if err != nil {
		test.Fatalf("second OverlappingWorktreeChanges(): %v", err)
	}
	if !reflect.DeepEqual(gotAgain, want) {
		test.Errorf("second OverlappingWorktreeChanges() = %#v, want stable result %#v", gotAgain, want)
	}

	for indexPath, snapshot := range indexSnapshots {
		data, err := os.ReadFile(indexPath)
		if err != nil {
			test.Fatalf("read index %q after query: %v", indexPath, err)
		}
		if !bytes.Equal(data, snapshot.data) {
			test.Errorf("OverlappingWorktreeChanges() changed index bytes for %q", indexPath)
		}
		info, err := os.Stat(indexPath)
		if err != nil {
			test.Fatalf("stat index %q after query: %v", indexPath, err)
		}
		if got := info.ModTime().UnixNano(); got != snapshot.modTime {
			test.Errorf("OverlappingWorktreeChanges() changed index mtime for %q: got %d, want %d", indexPath, got, snapshot.modTime)
		}
	}
}
