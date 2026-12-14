package gitrepo

import (
	"bytes"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type readOnlyStatusWorktree struct {
	path         string
	indexPath    string
	index        []byte
	indexModTime time.Time
	files        map[string]string
}

func TestReadOnlyStatusQueriesPreserveIndexes(test *testing.T) {
	test.Setenv("GIT_OPTIONAL_LOCKS", "1")
	test.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	test.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	queries := []struct {
		name string
		run  func(*testing.T, *Repo, []readOnlyStatusWorktree)
	}{
		{
			name: "Status",
			run: func(test *testing.T, repo *Repo, worktrees []readOnlyStatusWorktree) {
				for _, worktree := range worktrees {
					status, err := repo.Status(worktree.path)
					if err != nil {
						test.Fatalf("Status(%q): %v", worktree.path, err)
					}
					actual := make(map[string]FileChange, len(status.Files))
					for _, file := range status.Files {
						actual[file.Path] = file
					}
					expected := map[string]FileChange{
						"staged.txt":    {Path: "staged.txt", Status: "M ", Staged: true},
						"unstaged.txt":  {Path: "unstaged.txt", Status: " M", Unstaged: true},
						"untracked.txt": {Path: "untracked.txt", Status: "??", Unstaged: true, Untracked: true},
					}
					if !reflect.DeepEqual(actual, expected) {
						test.Errorf("Status(%q) = %#v, want %#v", worktree.path, actual, expected)
					}
				}
			},
		},
		{
			name: "List",
			run: func(test *testing.T, repo *Repo, snapshots []readOnlyStatusWorktree) {
				worktrees, err := repo.List()
				if err != nil {
					test.Fatalf("List(): %v", err)
				}
				actual := make(map[string]int, len(worktrees))
				for _, worktree := range worktrees {
					actual[worktree.Path] = worktree.Changes
				}
				expected := make(map[string]int, len(snapshots))
				for _, snapshot := range snapshots {
					expected[snapshot.path] = 3
				}
				if !reflect.DeepEqual(actual, expected) {
					test.Errorf("List() changes = %#v, want %#v", actual, expected)
				}
			},
		},
	}

	for _, query := range queries {
		test.Run(query.name, func(test *testing.T) {
			repo, worktrees := newReadOnlyStatusRepo(test)
			query.run(test, repo, worktrees)
			for _, worktree := range worktrees {
				index, err := os.ReadFile(worktree.indexPath)
				if err != nil {
					test.Fatalf("read index: %v", err)
				}
				if !bytes.Equal(index, worktree.index) {
					test.Errorf("%s changed raw index bytes for %q: SHA-256 %x -> %x", query.name, worktree.path, sha256.Sum256(worktree.index), sha256.Sum256(index))
				}
				info, err := os.Stat(worktree.indexPath)
				if err != nil {
					test.Fatalf("stat index: %v", err)
				}
				if !info.ModTime().Equal(worktree.indexModTime) {
					test.Errorf("%s changed index mtime for %q: %v -> %v", query.name, worktree.path, worktree.indexModTime, info.ModTime())
				}
				for name, expected := range worktree.files {
					actual, err := os.ReadFile(filepath.Join(worktree.path, name))
					if err != nil {
						test.Fatalf("read %s: %v", name, err)
					}
					if string(actual) != expected {
						test.Errorf("%s changed %q in %q: %q, want %q", query.name, name, worktree.path, actual, expected)
					}
				}
			}
		})
	}
}

func newReadOnlyStatusRepo(test *testing.T) (*Repo, []readOnlyStatusWorktree) {
	test.Helper()
	root := test.TempDir()
	mainPath := filepath.Join(root, "main worktree")
	linkedPath := filepath.Join(root, "linked worktree")
	readOnlyStatusGit(test, root, "init", "--quiet", "--initial-branch=main", mainPath)
	readOnlyStatusGit(test, mainPath, "config", "user.name", "只读状态测试")
	readOnlyStatusGit(test, mainPath, "config", "user.email", "branchdock-test@example.invalid")
	readOnlyStatusGit(test, mainPath, "config", "commit.gpgsign", "false")
	readOnlyStatusGit(test, mainPath, "config", "core.fsmonitor", "false")
	readOnlyStatusGit(test, mainPath, "config", "core.untrackedCache", "false")
	for _, name := range []string{"clean.txt", "staged.txt", "unstaged.txt"} {
		writeReadOnlyStatusFile(test, filepath.Join(mainPath, name), "已提交内容\n")
	}
	readOnlyStatusGit(test, mainPath, "add", ".")
	readOnlyStatusGit(test, mainPath, "commit", "--quiet", "-m", "创建只读状态测试基础提交")
	readOnlyStatusGit(test, mainPath, "worktree", "add", "--quiet", "-b", "linked", linkedPath)
	repo, err := Open(mainPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}

	worktrees := make([]readOnlyStatusWorktree, 0, 2)
	for _, path := range []string{mainPath, linkedPath} {
		files := map[string]string{
			"clean.txt":     "已提交内容\n",
			"staged.txt":    "已暂存内容\n",
			"unstaged.txt":  "未暂存内容\n",
			"untracked.txt": "未跟踪内容\n",
		}
		writeReadOnlyStatusFile(test, filepath.Join(path, "staged.txt"), files["staged.txt"])
		readOnlyStatusGit(test, path, "add", "staged.txt")
		writeReadOnlyStatusFile(test, filepath.Join(path, "unstaged.txt"), files["unstaged.txt"])
		writeReadOnlyStatusFile(test, filepath.Join(path, "untracked.txt"), files["untracked.txt"])
		cleanPath := filepath.Join(path, "clean.txt")
		cleanInfo, err := os.Stat(cleanPath)
		if err != nil {
			test.Fatalf("stat clean file: %v", err)
		}
		changedTime := cleanInfo.ModTime().Add(-time.Hour)
		if err := os.Chtimes(cleanPath, changedTime, changedTime); err != nil {
			test.Fatalf("touch clean file: %v", err)
		}

		indexPath := strings.TrimSpace(readOnlyStatusGit(test, path, "rev-parse", "--git-path", "index"))
		if !filepath.IsAbs(indexPath) {
			indexPath = filepath.Join(path, indexPath)
		}
		indexTime := time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(indexPath, indexTime, indexTime); err != nil {
			test.Fatalf("set index mtime: %v", err)
		}
		index, err := os.ReadFile(indexPath)
		if err != nil {
			test.Fatalf("read index: %v", err)
		}
		info, err := os.Stat(indexPath)
		if err != nil {
			test.Fatalf("stat index: %v", err)
		}
		worktrees = append(worktrees, readOnlyStatusWorktree{
			path:         path,
			indexPath:    indexPath,
			index:        index,
			indexModTime: info.ModTime(),
			files:        files,
		})
	}
	return repo, worktrees
}

func writeReadOnlyStatusFile(test *testing.T, path, contents string) {
	test.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		test.Fatalf("write %s: %v", path, err)
	}
}

func readOnlyStatusGit(test *testing.T, path string, args ...string) string {
	test.Helper()
	command := exec.Command("git", args...)
	command.Dir = path
	output, err := command.CombinedOutput()
	if err != nil {
		test.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}
