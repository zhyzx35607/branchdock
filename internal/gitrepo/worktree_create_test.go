package gitrepo

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateBranchConflictsPreserveRepository(test *testing.T) {
	test.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	test.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	cases := []struct {
		name             string
		branch           string
		newBranch        bool
		occupiedWorktree int
	}{
		{name: "new branch already exists", branch: "existing/topic", newBranch: true, occupiedWorktree: -1},
		{name: "new branch exists in main worktree", branch: "main", newBranch: true, occupiedWorktree: -1},
		{name: "new branch exists in linked worktree", branch: "linked", newBranch: true, occupiedWorktree: -1},
		{name: "existing branch in main worktree", branch: "main", occupiedWorktree: 0},
		{name: "existing branch in linked worktree", branch: "linked", occupiedWorktree: 1},
	}
	for _, scenario := range cases {
		test.Run(scenario.name, func(test *testing.T) {
			repo, worktrees := newReadOnlyStatusRepo(test)
			tree := strings.TrimSpace(readOnlyStatusGit(test, repo.Root(), "rev-parse", "HEAD^{tree}"))
			commit := strings.TrimSpace(readOnlyStatusGit(test, repo.Root(), "commit-tree", tree, "-p", "HEAD", "-m", "创建未检出的已有分支提交"))
			readOnlyStatusGit(test, repo.Root(), "branch", "existing/topic", commit)
			originalRefs := readOnlyStatusGit(test, repo.Root(), "show-ref")
			originalWorktrees := readOnlyStatusGit(test, repo.Root(), "worktree", "list", "--porcelain", "-z")
			parentPath := filepath.Join(test.TempDir(), "new parent")
			worktreePath := filepath.Join(parentPath, "feature workspace")

			createdPath, err := repo.Create(scenario.branch, "main", worktreePath, scenario.newBranch)
			if err == nil {
				test.Fatal("Create() unexpectedly succeeded with a conflicting branch")
			}
			if createdPath != "" {
				test.Errorf("Create() returned path %q after failure", createdPath)
			}
			expectedFragments := []string{scenario.branch, "未创建工作区"}
			if scenario.newBranch {
				expectedFragments = append(expectedFragments, "已存在", "更换分支名称", "使用已有分支")
			} else {
				expectedFragments = append(expectedFragments, "已在工作区", "检出", worktrees[scenario.occupiedWorktree].path)
			}
			for _, fragment := range expectedFragments {
				if !strings.Contains(err.Error(), fragment) {
					test.Errorf("Create() error = %q, want %q", err, fragment)
				}
			}
			for _, path := range []string{parentPath, worktreePath} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					test.Errorf("Create() left a directory at %q: %v", path, err)
				}
			}
			if actual := readOnlyStatusGit(test, repo.Root(), "show-ref"); actual != originalRefs {
				test.Errorf("Create() changed repository refs:\nbefore:\n%safter:\n%s", originalRefs, actual)
			}
			if actual := readOnlyStatusGit(test, repo.Root(), "worktree", "list", "--porcelain", "-z"); actual != originalWorktrees {
				test.Errorf("Create() changed registered worktrees:\nbefore: %q\nafter: %q", originalWorktrees, actual)
			}
			for _, worktree := range worktrees {
				index, err := os.ReadFile(worktree.indexPath)
				if err != nil {
					test.Fatalf("read index: %v", err)
				}
				if !bytes.Equal(index, worktree.index) {
					test.Errorf("Create() changed raw index bytes for %q", worktree.path)
				}
				info, err := os.Stat(worktree.indexPath)
				if err != nil {
					test.Fatalf("stat index: %v", err)
				}
				if !info.ModTime().Equal(worktree.indexModTime) {
					test.Errorf("Create() changed index mtime for %q", worktree.path)
				}
				for name, expected := range worktree.files {
					actual, err := os.ReadFile(filepath.Join(worktree.path, name))
					if err != nil {
						test.Fatalf("read %s: %v", name, err)
					}
					if string(actual) != expected {
						test.Errorf("Create() changed %q in %q: %q, want %q", name, worktree.path, actual, expected)
					}
				}
			}
		})
	}
}

func TestCreateExistingBranchNotCheckedOut(test *testing.T) {
	repo, worktrees := newReadOnlyStatusRepo(test)
	readOnlyStatusGit(test, repo.Root(), "branch", "existing/topic", "main")
	originalRefs := readOnlyStatusGit(test, repo.Root(), "show-ref")
	worktreePath := filepath.Join(test.TempDir(), "new parent", "existing workspace")

	createdPath, err := repo.Create("existing/topic", "", worktreePath, false)
	if err != nil {
		test.Fatalf("Create(): %v", err)
	}
	if createdPath != worktreePath {
		test.Errorf("Create() path = %q, want %q", createdPath, worktreePath)
	}
	if actual := strings.TrimSpace(readOnlyStatusGit(test, createdPath, "symbolic-ref", "--short", "HEAD")); actual != "existing/topic" {
		test.Errorf("created branch = %q, want existing/topic", actual)
	}
	if actual := readOnlyStatusGit(test, repo.Root(), "show-ref"); actual != originalRefs {
		test.Errorf("Create() changed existing branch refs:\nbefore:\n%safter:\n%s", originalRefs, actual)
	}
	if actual, err := os.ReadFile(filepath.Join(createdPath, "staged.txt")); err != nil || string(actual) != "已提交内容\n" {
		test.Errorf("created worktree file = %q, err = %v", actual, err)
	}
	if actual, err := os.ReadFile(filepath.Join(worktrees[0].path, "staged.txt")); err != nil || string(actual) != worktrees[0].files["staged.txt"] {
		test.Errorf("original worktree file = %q, err = %v", actual, err)
	}
}
