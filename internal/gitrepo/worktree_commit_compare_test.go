package gitrepo

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCompareWorktreesReportsUniqueCommitsDirtyFilesAndDetachedHeads(test *testing.T) {
	test.Setenv("GIT_OPTIONAL_LOCKS", "1")
	test.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	test.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	repoPath := test.TempDir()
	firstPath := filepath.Join(test.TempDir(), "first")
	secondPath := filepath.Join(test.TempDir(), "second")
	detachedPath := filepath.Join(test.TempDir(), "detached")
	runComparisonFixtureGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	runComparisonFixtureGit(test, repoPath, "config", "user.name", "worktree commit comparison test")
	runComparisonFixtureGit(test, repoPath, "config", "user.email", "worktree-commit-comparison@example.invalid")
	writeComparisonFixtureFile(test, filepath.Join(repoPath, "root.txt"), "root\n")
	runComparisonFixtureGit(test, repoPath, "add", "root.txt")
	runComparisonFixtureGit(test, repoPath, "commit", "--quiet", "-m", "root commit")
	rootHead := strings.TrimSpace(runComparisonFixtureGit(test, repoPath, "rev-parse", "HEAD"))

	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "-b", "first", firstPath, "main")
	writeComparisonFixtureFile(test, filepath.Join(firstPath, "first.txt"), "first commit file\n")
	runComparisonFixtureGit(test, firstPath, "add", "first.txt")
	runComparisonFixtureGit(test, firstPath, "commit", "--quiet", "-m", "first-only commit")
	firstHead := strings.TrimSpace(runComparisonFixtureGit(test, firstPath, "rev-parse", "HEAD"))

	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "-b", "second", secondPath, "main")
	writeComparisonFixtureFile(test, filepath.Join(secondPath, "second.txt"), "second commit file\n")
	runComparisonFixtureGit(test, secondPath, "add", "second.txt")
	runComparisonFixtureGit(test, secondPath, "commit", "--quiet", "-m", "second-only commit")
	secondHead := strings.TrimSpace(runComparisonFixtureGit(test, secondPath, "rev-parse", "HEAD"))

	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "--detach", detachedPath, firstHead)
	writeComparisonFixtureFile(test, filepath.Join(firstPath, "staged-dirty.txt"), "staged dirty\n")
	runComparisonFixtureGit(test, firstPath, "add", "staged-dirty.txt")
	writeComparisonFixtureFile(test, filepath.Join(secondPath, "untracked-dirty.txt"), "untracked dirty\n")

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	comparison, err := repo.CompareWorktrees(firstPath, secondPath)
	if err != nil {
		test.Fatalf("CompareWorktrees(): %v", err)
	}
	if comparison.First.Path != firstPath || comparison.First.Branch != "first" || comparison.First.Head != firstHead || comparison.First.Detached {
		test.Errorf("first worktree = %+v, want first branch at %s", comparison.First, firstHead)
	}
	if comparison.Second.Path != secondPath || comparison.Second.Branch != "second" || comparison.Second.Head != secondHead || comparison.Second.Detached {
		test.Errorf("second worktree = %+v, want second branch at %s", comparison.Second, secondHead)
	}
	if comparison.SameHead || !comparison.HasCommonBase || comparison.MergeBase != rootHead {
		test.Errorf("comparison base state = {same:%t has_base:%t base:%q}, want false/true/%q", comparison.SameHead, comparison.HasCommonBase, comparison.MergeBase, rootHead)
	}
	wantFirstCommits := []WorktreeCommit{{Hash: firstHead, Subject: "first-only commit", Files: []ComparedCommitFile{{Path: "first.txt", Status: "A"}}}}
	wantSecondCommits := []WorktreeCommit{{Hash: secondHead, Subject: "second-only commit", Files: []ComparedCommitFile{{Path: "second.txt", Status: "A"}}}}
	if !reflect.DeepEqual(comparison.FirstOnly, wantFirstCommits) || !reflect.DeepEqual(comparison.SecondOnly, wantSecondCommits) {
		test.Errorf("unique commits = first:%+v second:%+v, want first:%+v second:%+v", comparison.FirstOnly, comparison.SecondOnly, wantFirstCommits, wantSecondCommits)
	}
	if !comparison.First.Dirty || !comparison.Second.Dirty || !reflect.DeepEqual(comparison.First.DirtyFiles, []FileChange{{Path: "staged-dirty.txt", Status: "A ", Staged: true}}) || !reflect.DeepEqual(comparison.Second.DirtyFiles, []FileChange{{Path: "untracked-dirty.txt", Status: "??", Unstaged: true, Untracked: true}}) {
		test.Errorf("dirty worktree state = first:%+v second:%+v", comparison.First, comparison.Second)
	}

	detached, err := repo.CompareWorktrees(detachedPath, repoPath)
	if err != nil {
		test.Fatalf("CompareWorktrees(detached): %v", err)
	}
	if !detached.First.Detached || detached.First.Branch != "" || detached.First.Head != firstHead {
		test.Errorf("detached first side = %+v, want detached HEAD %s", detached.First, firstHead)
	}
	if detached.SameHead || !detached.HasCommonBase || detached.MergeBase != rootHead || len(detached.FirstOnly) != 1 || detached.FirstOnly[0].Hash != firstHead || len(detached.SecondOnly) != 0 {
		test.Errorf("detached comparison = %+v, want first commit unique against main", detached)
	}
}

func TestCompareWorktreesReportsSameHeadWithoutUniqueCommits(test *testing.T) {
	repoPath := test.TempDir()
	detachedPath := filepath.Join(test.TempDir(), "detached")
	runComparisonFixtureGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	runComparisonFixtureGit(test, repoPath, "config", "user.name", "same HEAD comparison test")
	runComparisonFixtureGit(test, repoPath, "config", "user.email", "same-head-comparison@example.invalid")
	writeComparisonFixtureFile(test, filepath.Join(repoPath, "root.txt"), "root\n")
	runComparisonFixtureGit(test, repoPath, "add", "root.txt")
	runComparisonFixtureGit(test, repoPath, "commit", "--quiet", "-m", "root commit")
	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "--detach", detachedPath, "HEAD")

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	comparison, err := repo.CompareWorktrees(repoPath, detachedPath)
	if err != nil {
		test.Fatalf("CompareWorktrees(): %v", err)
	}
	if !comparison.SameHead || !comparison.HasCommonBase || comparison.MergeBase != comparison.First.Head || comparison.First.Head != comparison.Second.Head || len(comparison.FirstOnly) != 0 || len(comparison.SecondOnly) != 0 {
		test.Errorf("same-HEAD comparison = %+v, want matching HEADs and no unique commits", comparison)
	}
}

func TestCompareWorktreesReportsUnrelatedHistories(test *testing.T) {
	repoPath := test.TempDir()
	unrelatedPath := filepath.Join(test.TempDir(), "unrelated")
	runComparisonFixtureGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	runComparisonFixtureGit(test, repoPath, "config", "user.name", "unrelated comparison test")
	runComparisonFixtureGit(test, repoPath, "config", "user.email", "unrelated-comparison@example.invalid")
	writeComparisonFixtureFile(test, filepath.Join(repoPath, "root.txt"), "root\n")
	runComparisonFixtureGit(test, repoPath, "add", "root.txt")
	runComparisonFixtureGit(test, repoPath, "commit", "--quiet", "-m", "main root")
	mainHead := strings.TrimSpace(runComparisonFixtureGit(test, repoPath, "rev-parse", "HEAD"))
	runComparisonFixtureGit(test, repoPath, "checkout", "--quiet", "--orphan", "unrelated")
	runComparisonFixtureGit(test, repoPath, "rm", "--quiet", "-rf", ".")
	writeComparisonFixtureFile(test, filepath.Join(repoPath, "unrelated.txt"), "other root\n")
	runComparisonFixtureGit(test, repoPath, "add", "unrelated.txt")
	runComparisonFixtureGit(test, repoPath, "commit", "--quiet", "-m", "unrelated root")
	unrelatedHead := strings.TrimSpace(runComparisonFixtureGit(test, repoPath, "rev-parse", "HEAD"))
	runComparisonFixtureGit(test, repoPath, "checkout", "--quiet", "main")
	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", unrelatedPath, "unrelated")

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	comparison, err := repo.CompareWorktrees(repoPath, unrelatedPath)
	if err != nil {
		test.Fatalf("CompareWorktrees(): %v", err)
	}
	if comparison.HasCommonBase || comparison.MergeBase != "" || comparison.SameHead {
		test.Errorf("unrelated base state = {has_base:%t base:%q same:%t}, want false/empty/false", comparison.HasCommonBase, comparison.MergeBase, comparison.SameHead)
	}
	if len(comparison.FirstOnly) != 1 || comparison.FirstOnly[0].Hash != mainHead || len(comparison.SecondOnly) != 1 || comparison.SecondOnly[0].Hash != unrelatedHead {
		test.Errorf("unrelated unique commits = first:%+v second:%+v, want each root commit", comparison.FirstOnly, comparison.SecondOnly)
	}
}

func TestCompareWorktreesDoesNotMutateWorktreeIndexes(test *testing.T) {
	test.Setenv("GIT_OPTIONAL_LOCKS", "1")
	test.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	test.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo, worktrees := newReadOnlyStatusRepo(test)
	indexData := make(map[string][]byte, len(worktrees))
	indexTimes := make(map[string]time.Time, len(worktrees))
	for _, worktree := range worktrees {
		data, err := os.ReadFile(worktree.indexPath)
		if err != nil {
			test.Fatalf("read index before compare: %v", err)
		}
		info, err := os.Stat(worktree.indexPath)
		if err != nil {
			test.Fatalf("stat index before compare: %v", err)
		}
		indexData[worktree.indexPath] = data
		indexTimes[worktree.indexPath] = info.ModTime()
	}
	if _, err := repo.CompareWorktrees(worktrees[0].path, worktrees[1].path); err != nil {
		test.Fatalf("CompareWorktrees(): %v", err)
	}
	for _, worktree := range worktrees {
		data, err := os.ReadFile(worktree.indexPath)
		if err != nil {
			test.Fatalf("read index after compare: %v", err)
		}
		info, err := os.Stat(worktree.indexPath)
		if err != nil {
			test.Fatalf("stat index after compare: %v", err)
		}
		if !bytes.Equal(data, indexData[worktree.indexPath]) || !info.ModTime().Equal(indexTimes[worktree.indexPath]) {
			test.Errorf("CompareWorktrees() changed index %q", worktree.indexPath)
		}
	}
}

func TestWorktreeCommitFilesReportsMergeCommitAgainstFirstParent(test *testing.T) {
	repoPath := test.TempDir()
	runComparisonFixtureGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	runComparisonFixtureGit(test, repoPath, "config", "user.name", "merge file comparison test")
	runComparisonFixtureGit(test, repoPath, "config", "user.email", "merge-file-comparison@example.invalid")
	writeComparisonFixtureFile(test, filepath.Join(repoPath, "base.txt"), "base\n")
	runComparisonFixtureGit(test, repoPath, "add", "base.txt")
	runComparisonFixtureGit(test, repoPath, "commit", "--quiet", "-m", "root commit")
	runComparisonFixtureGit(test, repoPath, "switch", "--quiet", "-c", "first")
	writeComparisonFixtureFile(test, filepath.Join(repoPath, "first.txt"), "first side\n")
	runComparisonFixtureGit(test, repoPath, "add", "first.txt")
	runComparisonFixtureGit(test, repoPath, "commit", "--quiet", "-m", "first side commit")
	runComparisonFixtureGit(test, repoPath, "switch", "--quiet", "main")
	runComparisonFixtureGit(test, repoPath, "switch", "--quiet", "-c", "second")
	writeComparisonFixtureFile(test, filepath.Join(repoPath, "second.txt"), "second side\n")
	runComparisonFixtureGit(test, repoPath, "add", "second.txt")
	runComparisonFixtureGit(test, repoPath, "commit", "--quiet", "-m", "second side commit")
	runComparisonFixtureGit(test, repoPath, "switch", "--quiet", "first")
	runComparisonFixtureGit(test, repoPath, "merge", "--quiet", "--no-ff", "second", "-m", "merge second side")
	mergeHead := strings.TrimSpace(runComparisonFixtureGit(test, repoPath, "rev-parse", "HEAD"))

	files, err := worktreeCommitFiles(repoPath, mergeHead)
	if err != nil {
		test.Fatalf("worktreeCommitFiles(): %v", err)
	}
	want := []ComparedCommitFile{{Path: "second.txt", Status: "A"}}
	if !reflect.DeepEqual(files, want) {
		test.Errorf("merge commit files = %+v, want first-parent changes %+v", files, want)
	}
}

func TestCompareWorktreesReportsExclusiveMergeCommitAgainstFirstParent(test *testing.T) {
	repoPath := test.TempDir()
	firstPath := filepath.Join(test.TempDir(), "first")
	secondPath := filepath.Join(test.TempDir(), "second")
	runComparisonFixtureGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	runComparisonFixtureGit(test, repoPath, "config", "user.name", "exclusive merge comparison test")
	runComparisonFixtureGit(test, repoPath, "config", "user.email", "exclusive-merge-comparison@example.invalid")
	writeComparisonFixtureFile(test, filepath.Join(repoPath, "root.txt"), "root\n")
	runComparisonFixtureGit(test, repoPath, "add", "root.txt")
	runComparisonFixtureGit(test, repoPath, "commit", "--quiet", "-m", "root commit")
	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "-b", "first", firstPath, "main")
	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "-b", "second", secondPath, "main")

	writeComparisonFixtureFile(test, filepath.Join(firstPath, "first.txt"), "first side\n")
	runComparisonFixtureGit(test, firstPath, "add", "first.txt")
	runComparisonFixtureGit(test, firstPath, "commit", "--quiet", "-m", "first side commit")
	writeComparisonFixtureFile(test, filepath.Join(secondPath, "second.txt"), "second side\n")
	runComparisonFixtureGit(test, secondPath, "add", "second.txt")
	runComparisonFixtureGit(test, secondPath, "commit", "--quiet", "-m", "second side commit")
	secondHead := strings.TrimSpace(runComparisonFixtureGit(test, secondPath, "rev-parse", "HEAD"))
	runComparisonFixtureGit(test, firstPath, "merge", "--quiet", "--no-ff", "second", "-m", "merge second side")
	mergeHead := strings.TrimSpace(runComparisonFixtureGit(test, firstPath, "rev-parse", "HEAD"))

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	comparison, err := repo.CompareWorktrees(firstPath, secondPath)
	if err != nil {
		test.Fatalf("CompareWorktrees(): %v", err)
	}
	if comparison.First.Head != mergeHead || comparison.Second.Head != secondHead || len(comparison.SecondOnly) != 0 {
		test.Fatalf("comparison heads/second-only commits = first:%s second:%s second-only:%+v, want merge HEAD %s, second parent %s, and no second-only commits", comparison.First.Head, comparison.Second.Head, comparison.SecondOnly, mergeHead, secondHead)
	}

	var mergeCommit *WorktreeCommit
	for index := range comparison.FirstOnly {
		if comparison.FirstOnly[index].Hash == mergeHead {
			mergeCommit = &comparison.FirstOnly[index]
			break
		}
	}
	if mergeCommit == nil {
		test.Fatalf("first-only commits = %+v, want exclusive merge commit %s", comparison.FirstOnly, mergeHead)
	}
	want := []ComparedCommitFile{{Path: "second.txt", Status: "A"}}
	if !reflect.DeepEqual(mergeCommit.Files, want) {
		test.Errorf("exclusive merge commit files = %+v, want first-parent changes %+v", mergeCommit.Files, want)
	}
}
