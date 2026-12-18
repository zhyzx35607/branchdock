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

func TestCommitFileDiffPreservesRenamePatch(test *testing.T) {
	repoPath := test.TempDir()
	readOnlyStatusGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	readOnlyStatusGit(test, repoPath, "config", "user.name", "文件历史测试")
	readOnlyStatusGit(test, repoPath, "config", "user.email", "file-history-test@example.invalid")

	writeReadOnlyStatusFile(test, filepath.Join(repoPath, "old.txt"), "unchanged line\nold line\n")
	readOnlyStatusGit(test, repoPath, "add", "old.txt")
	readOnlyStatusGit(test, repoPath, "commit", "--quiet", "-m", "创建旧路径文件")

	readOnlyStatusGit(test, repoPath, "mv", "old.txt", "new.txt")
	writeReadOnlyStatusFile(test, filepath.Join(repoPath, "new.txt"), "unchanged line\nnew line\n")
	readOnlyStatusGit(test, repoPath, "add", "new.txt")
	readOnlyStatusGit(test, repoPath, "commit", "--quiet", "-m", "重命名并修改文件")
	commit := strings.TrimSpace(readOnlyStatusGit(test, repoPath, "rev-parse", "HEAD"))

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	diff, err := repo.CommitFileDiff(repoPath, commit, "new.txt")
	if err != nil {
		test.Fatalf("CommitFileDiff(): %v", err)
	}
	for _, expected := range []string{
		"diff --git a/old.txt b/new.txt",
		"rename from old.txt",
		"rename to new.txt",
		"-old line",
		"+new line",
	} {
		if !strings.Contains(diff.Text, expected) {
			test.Errorf("CommitFileDiff() omitted %q: %s", expected, diff.Text)
		}
	}
	if diff.Path != "new.txt" {
		test.Errorf("CommitFileDiff() path = %q, want new.txt", diff.Path)
	}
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

func TestListWorktreesReportsOverviewMarkersAndDirtyState(test *testing.T) {
	repoPath := test.TempDir()
	mainPath := filepath.Join(repoPath, "main")
	linkedPath := filepath.Join(repoPath, "linked")
	detachedPath := filepath.Join(repoPath, "detached")
	readOnlyStatusGit(test, repoPath, "init", "--quiet", "--initial-branch=main", mainPath)
	readOnlyStatusGit(test, mainPath, "config", "user.name", "工作区概览测试")
	readOnlyStatusGit(test, mainPath, "config", "user.email", "worktree-overview@example.invalid")
	writeReadOnlyStatusFile(test, filepath.Join(mainPath, "tracked.txt"), "已提交内容\n")
	readOnlyStatusGit(test, mainPath, "add", "tracked.txt")
	readOnlyStatusGit(test, mainPath, "commit", "--quiet", "-m", "创建工作区概览基础提交")
	readOnlyStatusGit(test, mainPath, "worktree", "add", "--quiet", "-b", "linked", linkedPath)
	readOnlyStatusGit(test, mainPath, "worktree", "add", "--quiet", "--detach", detachedPath, "HEAD")

	writeReadOnlyStatusFile(test, filepath.Join(mainPath, "tracked.txt"), "主工作区改动\n")
	writeReadOnlyStatusFile(test, filepath.Join(linkedPath, "untracked.txt"), "关联工作区未跟踪文件\n")

	repo, err := Open(mainPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	worktrees, err := repo.ListWorktrees()
	if err != nil {
		test.Fatalf("ListWorktrees(): %v", err)
	}
	if len(worktrees) != 3 {
		test.Fatalf("ListWorktrees() returned %d worktrees, want 3", len(worktrees))
	}
	actual := make(map[string]Worktree, len(worktrees))
	for _, worktree := range worktrees {
		actual[worktree.Path] = worktree
	}
	expectations := []struct {
		path     string
		branch   string
		dirty    bool
		main     bool
		current  bool
		detached bool
	}{
		{path: mainPath, branch: "main", dirty: true, main: true, current: true},
		{path: linkedPath, branch: "linked", dirty: true},
		{path: detachedPath, dirty: false, detached: true},
	}
	for _, expected := range expectations {
		worktree, ok := actual[expected.path]
		if !ok {
			test.Errorf("ListWorktrees() omitted path %q", expected.path)
			continue
		}
		if worktree.Branch != expected.branch || worktree.Dirty != expected.dirty || worktree.Main != expected.main || worktree.Current != expected.current || worktree.Detached != expected.detached {
			test.Errorf("ListWorktrees() entry for %q = {branch:%q dirty:%t main:%t current:%t detached:%t}, want {branch:%q dirty:%t main:%t current:%t detached:%t}",
				expected.path, worktree.Branch, worktree.Dirty, worktree.Main, worktree.Current, worktree.Detached,
				expected.branch, expected.dirty, expected.main, expected.current, expected.detached)
		}
	}

	linkedRepo, err := Open(linkedPath)
	if err != nil {
		test.Fatalf("Open(linked): %v", err)
	}
	linkedWorktrees, err := linkedRepo.ListWorktrees()
	if err != nil {
		test.Fatalf("ListWorktrees() from linked worktree: %v", err)
	}
	for _, worktree := range linkedWorktrees {
		if worktree.Current != (worktree.Path == linkedPath) {
			test.Errorf("current marker for %q = %t, want %t when Repo.Root() is %q", worktree.Path, worktree.Current, worktree.Path == linkedPath, linkedPath)
		}
	}
}

func TestListReportsWorktreeChangeSummary(test *testing.T) {
	repoPath := test.TempDir()
	mainPath := filepath.Join(repoPath, "main")
	featurePath := filepath.Join(repoPath, "feature")
	readOnlyStatusGit(test, repoPath, "init", "--quiet", "--initial-branch=main", mainPath)
	readOnlyStatusGit(test, mainPath, "config", "user.name", "工作区摘要测试")
	readOnlyStatusGit(test, mainPath, "config", "user.email", "worktree-summary@example.invalid")
	writeReadOnlyStatusFile(test, filepath.Join(mainPath, "staged.txt"), "原始内容\n")
	writeReadOnlyStatusFile(test, filepath.Join(mainPath, "unstaged.txt"), "旧内容\n")
	readOnlyStatusGit(test, mainPath, "add", "staged.txt", "unstaged.txt")
	readOnlyStatusGit(test, mainPath, "commit", "--quiet", "-m", "创建摘要基础提交")
	readOnlyStatusGit(test, mainPath, "worktree", "add", "--quiet", "-b", "feature", featurePath)

	writeReadOnlyStatusFile(test, filepath.Join(featurePath, "ahead.txt"), "领先提交内容\n")
	readOnlyStatusGit(test, featurePath, "add", "ahead.txt")
	readOnlyStatusGit(test, featurePath, "commit", "--quiet", "-m", "创建领先提交")
	writeReadOnlyStatusFile(test, filepath.Join(featurePath, "staged.txt"), "原始内容\n暂存新增内容\n")
	readOnlyStatusGit(test, featurePath, "add", "staged.txt")
	writeReadOnlyStatusFile(test, filepath.Join(featurePath, "unstaged.txt"), "新内容\n")
	writeReadOnlyStatusFile(test, filepath.Join(featurePath, "untracked.txt"), "未跟踪新增内容\n")

	repo, err := Open(mainPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	worktrees, err := repo.List()
	if err != nil {
		test.Fatalf("List(): %v", err)
	}
	byPath := make(map[string]Worktree, len(worktrees))
	for _, worktree := range worktrees {
		byPath[worktree.Path] = worktree
	}

	main := byPath[mainPath]
	if main.SummaryStatus != worktreeSummaryClean || main.SummaryMessage == "" || main.ChangedFiles != 0 || main.Insertions != 0 || main.Deletions != 0 {
		test.Errorf("main summary = %+v, want clean with no file changes", main)
	}
	feature := byPath[featurePath]
	if feature.SummaryStatus != worktreeSummaryReady || feature.SummaryMessage == "" {
		test.Errorf("feature summary status/message = %q/%q, want ready with a message", feature.SummaryStatus, feature.SummaryMessage)
	}
	if feature.Ahead != 1 || feature.Behind != 0 {
		test.Errorf("feature ahead/behind = %d/%d, want 1/0", feature.Ahead, feature.Behind)
	}
	if feature.Changes != 3 || feature.ChangedFiles != 4 || feature.Insertions != 4 || feature.Deletions != 1 {
		test.Errorf("feature changes/files/insertions/deletions = %d/%d/%d/%d, want 3/4/4/1", feature.Changes, feature.ChangedFiles, feature.Insertions, feature.Deletions)
	}
}

func TestListDoesNotReportCleanWhenTargetIsUnavailable(test *testing.T) {
	repoPath := test.TempDir()
	readOnlyStatusGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	worktrees, err := repo.List()
	if err != nil {
		test.Fatalf("List(): %v", err)
	}
	if len(worktrees) != 1 {
		test.Fatalf("List() returned %d worktrees, want 1", len(worktrees))
	}
	worktree := worktrees[0]
	if worktree.SummaryStatus != worktreeSummaryUnavailable {
		test.Errorf("summary status = %q, want %q", worktree.SummaryStatus, worktreeSummaryUnavailable)
	}
	if worktree.SummaryMessage == "" {
		test.Errorf("summary message is empty for unavailable target")
	}
}

func TestRemoveRejectsCurrentWorktree(test *testing.T) {
	root := test.TempDir()
	mainPath := filepath.Join(root, "main")
	linkedPath := filepath.Join(root, "linked")
	readOnlyStatusGit(test, root, "init", "--quiet", "--initial-branch=main", mainPath)
	readOnlyStatusGit(test, mainPath, "config", "user.name", "当前工作区移除测试")
	readOnlyStatusGit(test, mainPath, "config", "user.email", "remove-current-worktree@example.invalid")
	writeReadOnlyStatusFile(test, filepath.Join(mainPath, "tracked.txt"), "已提交内容\n")
	readOnlyStatusGit(test, mainPath, "add", "tracked.txt")
	readOnlyStatusGit(test, mainPath, "commit", "--quiet", "-m", "创建当前工作区移除测试基础提交")
	readOnlyStatusGit(test, mainPath, "worktree", "add", "--quiet", "-b", "linked", linkedPath)

	repo, err := Open(linkedPath)
	if err != nil {
		test.Fatalf("Open(linked): %v", err)
	}
	if err := repo.Remove(linkedPath, true); err == nil {
		test.Fatal("Remove() unexpectedly removed the current worktree")
	} else if !strings.Contains(err.Error(), "不能移除当前工作区") {
		test.Fatalf("Remove() error = %q, want current-worktree protection", err)
	}
	if _, err := os.Stat(linkedPath); err != nil {
		test.Fatalf("current worktree directory was removed: %v", err)
	}
	worktreeList := readOnlyStatusGit(test, mainPath, "worktree", "list", "--porcelain")
	if !strings.Contains(worktreeList, "worktree "+linkedPath+"\n") {
		test.Fatalf("current worktree is no longer registered:\n%s", worktreeList)
	}
}

func TestCreateNewBranchFromNamedBase(test *testing.T) {
	repoPath := test.TempDir()
	readOnlyStatusGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	readOnlyStatusGit(test, repoPath, "config", "user.name", "工作区创建测试")
	readOnlyStatusGit(test, repoPath, "config", "user.email", "create-worktree-test@example.invalid")
	writeReadOnlyStatusFile(test, filepath.Join(repoPath, "main.txt"), "main\n")
	readOnlyStatusGit(test, repoPath, "add", "main.txt")
	readOnlyStatusGit(test, repoPath, "commit", "--quiet", "-m", "创建主分支基础提交")
	readOnlyStatusGit(test, repoPath, "branch", "base")
	readOnlyStatusGit(test, repoPath, "switch", "--quiet", "base")
	writeReadOnlyStatusFile(test, filepath.Join(repoPath, "base.txt"), "base\n")
	readOnlyStatusGit(test, repoPath, "add", "base.txt")
	readOnlyStatusGit(test, repoPath, "commit", "--quiet", "-m", "创建指定基准提交")
	baseCommit := strings.TrimSpace(readOnlyStatusGit(test, repoPath, "rev-parse", "HEAD"))
	readOnlyStatusGit(test, repoPath, "switch", "--quiet", "main")

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	worktreePath := filepath.Join(test.TempDir(), "feature workspace")
	createdPath, err := repo.Create("feature/from-base", "base", worktreePath, true)
	if err != nil {
		test.Fatalf("Create(): %v", err)
	}
	if createdPath != worktreePath {
		test.Fatalf("Create() path = %q, want %q", createdPath, worktreePath)
	}
	if got := strings.TrimSpace(readOnlyStatusGit(test, worktreePath, "symbolic-ref", "--short", "HEAD")); got != "feature/from-base" {
		test.Fatalf("created branch = %q, want feature/from-base", got)
	}
	if got := strings.TrimSpace(readOnlyStatusGit(test, worktreePath, "rev-parse", "HEAD")); got != baseCommit {
		test.Fatalf("created commit = %q, want base commit %q", got, baseCommit)
	}
	if content, err := os.ReadFile(filepath.Join(worktreePath, "base.txt")); err != nil || string(content) != "base\n" {
		test.Fatalf("created worktree base file = %q, err = %v", content, err)
	}
	if _, err := os.Stat(filepath.Join(worktreePath, "main.txt")); err != nil {
		test.Fatalf("created worktree is missing main file: %v", err)
	}
}

func TestCreateInvalidBaseDoesNotCreateParentDirectories(test *testing.T) {
	repoPath := test.TempDir()
	readOnlyStatusGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	readOnlyStatusGit(test, repoPath, "config", "user.name", "工作区创建测试")
	readOnlyStatusGit(test, repoPath, "config", "user.email", "create-worktree-test@example.invalid")
	writeReadOnlyStatusFile(test, filepath.Join(repoPath, "main.txt"), "main\n")
	readOnlyStatusGit(test, repoPath, "add", "main.txt")
	readOnlyStatusGit(test, repoPath, "commit", "--quiet", "-m", "创建主分支基础提交")

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	parentPath := filepath.Join(test.TempDir(), "new parent")
	worktreePath := filepath.Join(parentPath, "feature")
	if _, err := repo.Create("feature/missing-base", "does-not-exist", worktreePath, true); err == nil {
		test.Fatal("Create() unexpectedly succeeded with a missing base")
	}
	if _, err := os.Lstat(parentPath); !os.IsNotExist(err) {
		test.Fatalf("invalid base created parent directory: err = %v", err)
	}
	if _, err := os.Lstat(worktreePath); !os.IsNotExist(err) {
		test.Fatalf("invalid base created worktree directory: err = %v", err)
	}
	command := exec.Command("git", "show-ref", "--verify", "--quiet", "refs/heads/feature/missing-base")
	command.Dir = repoPath
	if err := command.Run(); err == nil {
		test.Fatal("invalid base created a branch")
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
