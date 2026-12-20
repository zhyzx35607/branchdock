package gitrepo

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

type worktreeComparisonFixture struct {
	repo       *Repo
	mainPath   string
	feature    string
	ahead      string
	diverged   string
	detached   string
	base       string
	indexFiles map[string][]byte
	indexTimes map[string]time.Time
}

func TestListWorktreesAgainstBaseReportsRangesAndDirtyFiles(test *testing.T) {
	fixture := newWorktreeComparisonFixture(test)

	worktrees, err := fixture.repo.ListWorktreesAgainstBase("refs/heads/main")
	if err != nil {
		test.Fatalf("ListWorktreesAgainstBase(): %v", err)
	}
	if len(worktrees) != 5 {
		test.Fatalf("ListWorktreesAgainstBase() returned %d worktrees, want 5", len(worktrees))
	}
	if !worktrees[0].IsMain || worktrees[0].Path != fixture.mainPath {
		test.Errorf("first worktree = {path:%q main:%t}, want main path %q", worktrees[0].Path, worktrees[0].IsMain, fixture.mainPath)
	}
	for i := 1; i < len(worktrees); i++ {
		if worktrees[i-1].IsMain == worktrees[i].IsMain && worktrees[i-1].Path > worktrees[i].Path {
			test.Errorf("worktrees are not sorted by path: %q before %q", worktrees[i-1].Path, worktrees[i].Path)
		}
	}

	byPath := make(map[string]Worktree, len(worktrees))
	for _, worktree := range worktrees {
		byPath[worktree.Path] = worktree
		if worktree.BaseRef != "main" || worktree.Target != "main" {
			test.Errorf("%q base/target = %q/%q, want main/main", worktree.Path, worktree.BaseRef, worktree.Target)
		}
		if worktree.Head == "" {
			test.Errorf("%q has an empty HEAD", worktree.Path)
		}
	}

	main := byPath[fixture.mainPath]
	if main.Ahead != 0 || main.Behind != 0 || main.Dirty || main.Changes != 0 || len(main.AheadCommits) != 0 || len(main.UncommittedFiles) != 0 {
		test.Errorf("main comparison = %+v, want clean 0/0 with no commits/files", main)
	}

	feature := byPath[fixture.feature]
	if feature.Ahead != 0 || feature.Behind != 1 || feature.Dirty || feature.Changes != 0 || len(feature.AheadCommits) != 0 || len(feature.UncommittedFiles) != 0 {
		test.Errorf("merged feature comparison = %+v, want behind 1 only", feature)
	}

	ahead := byPath[fixture.ahead]
	if ahead.Ahead != 1 || ahead.Behind != 0 || ahead.Dirty || ahead.Changes != 0 || len(ahead.UncommittedFiles) != 0 {
		test.Errorf("ahead-only comparison = %+v, want clean ahead 1 only", ahead)
	}
	if len(ahead.AheadCommits) != 1 || ahead.AheadCommits[0].Subject != "ahead commit" {
		test.Errorf("ahead-only commits = %+v, want one newest commit with subject %q", ahead.AheadCommits, "ahead commit")
	}

	diverged := byPath[fixture.diverged]
	if diverged.Ahead != 1 || diverged.Behind != 2 || !diverged.Dirty || diverged.Changes != 2 || len(diverged.UncommittedFiles) != 2 {
		test.Errorf("diverged dirty comparison = %+v, want ahead/behind 1/2 and two files", diverged)
	}
	changes := make(map[string]FileChange, len(diverged.UncommittedFiles))
	for _, file := range diverged.UncommittedFiles {
		changes[file.Path] = file
	}
	if got := changes["root.txt"]; got.Status != "M " || !got.Staged || got.Unstaged || got.Untracked {
		test.Errorf("staged tracked change = %+v, want M  staged only", got)
	}
	if got := changes["untracked.txt"]; got.Status != "??" || !got.Untracked || !got.Unstaged || got.Staged {
		test.Errorf("untracked change = %+v, want ?? untracked and unstaged", got)
	}
	if len(diverged.AheadCommits) != 1 || diverged.AheadCommits[0].Subject != "diverged commit" {
		test.Errorf("ahead commits = %+v, want one newest commit with subject %q", diverged.AheadCommits, "diverged commit")
	}
	if len(diverged.AheadCommits) == 1 && !validCommitHash(diverged.AheadCommits[0].Hash) {
		test.Errorf("ahead commit hash = %q, want hexadecimal commit hash", diverged.AheadCommits[0].Hash)
	}

	detached := byPath[fixture.detached]
	if detached.Branch != "" || !detached.Detached || detached.Ahead != 0 || detached.Behind != 0 || detached.Dirty || len(detached.AheadCommits) != 0 {
		test.Errorf("detached comparison = %+v, want valid clean 0/0 with no branch", detached)
	}
}

func TestListWorktreesAgainstBaseAcceptsLocalBranchRefOnly(test *testing.T) {
	fixture := newWorktreeComparisonFixture(test)

	for _, base := range []string{"main", "refs/heads/main"} {
		worktrees, err := fixture.repo.ListWorktreesAgainstBase(base)
		if err != nil {
			test.Fatalf("ListWorktreesAgainstBase(%q): %v", base, err)
		}
		for _, worktree := range worktrees {
			if worktree.BaseRef != "main" {
				test.Errorf("ListWorktreesAgainstBase(%q) normalized base to %q for %q, want main", base, worktree.BaseRef, worktree.Path)
			}
		}
	}

	runComparisonFixtureGit(test, fixture.mainPath, "tag", "v1")
	for _, base := range []string{
		"refs/remotes/origin/main",
		"refs/tags/v1",
		"v1",
		"missing",
		"main~1",
		"refs/heads/",
		" refs/heads/main",
	} {
		if _, err := fixture.repo.ListWorktreesAgainstBase(base); err == nil {
			test.Errorf("ListWorktreesAgainstBase(%q) unexpectedly succeeded", base)
		} else if !strings.Contains(err.Error(), "invalid local base") {
			test.Errorf("ListWorktreesAgainstBase(%q) error = %v, want invalid local base context", base, err)
		}
	}
}

func TestListWorktreesAgainstBasePreservesRepositoryState(test *testing.T) {
	fixture := newWorktreeComparisonFixture(test)
	beforeRefs := runComparisonFixtureGit(test, fixture.mainPath, "show-ref")
	beforeWorktrees := runComparisonFixtureGit(test, fixture.mainPath, "worktree", "list", "--porcelain", "-z")
	beforeIndexes := make(map[string][]byte, len(fixture.indexFiles))
	beforeIndexTimes := make(map[string]time.Time, len(fixture.indexTimes))
	for path, data := range fixture.indexFiles {
		beforeIndexes[path] = append([]byte(nil), data...)
		beforeIndexTimes[path] = fixture.indexTimes[path]
	}

	if _, err := fixture.repo.ListWorktreesAgainstBase("main"); err != nil {
		test.Fatalf("ListWorktreesAgainstBase(): %v", err)
	}

	if got := runComparisonFixtureGit(test, fixture.mainPath, "show-ref"); got != beforeRefs {
		test.Errorf("show-ref changed after comparison:\nbefore %q\nafter %q", beforeRefs, got)
	}
	if got := runComparisonFixtureGit(test, fixture.mainPath, "worktree", "list", "--porcelain", "-z"); got != beforeWorktrees {
		test.Errorf("worktree registrations changed after comparison:\nbefore %q\nafter %q", beforeWorktrees, got)
	}
	for path, before := range beforeIndexes {
		indexPath := strings.TrimSpace(runComparisonFixtureGit(test, path, "rev-parse", "--git-path", "index"))
		if !filepath.IsAbs(indexPath) {
			indexPath = filepath.Join(path, indexPath)
		}
		after, err := os.ReadFile(indexPath)
		if err != nil {
			test.Fatalf("read index for %q: %v", path, err)
		}
		info, err := os.Stat(indexPath)
		if err != nil {
			test.Fatalf("stat index for %q: %v", path, err)
		}
		if !bytes.Equal(before, after) {
			test.Errorf("comparison changed index bytes for %q", path)
		}
		if !info.ModTime().Equal(beforeIndexTimes[path]) {
			test.Errorf("comparison changed index mtime for %q: before %s, after %s", path, beforeIndexTimes[path], info.ModTime())
		}
	}
}

func TestListWorktreesAgainstBaseRejectsUnbornHead(test *testing.T) {
	repoPath := test.TempDir()
	runComparisonFixtureGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	runComparisonFixtureGit(test, repoPath, "config", "user.name", "unborn worktree test")
	runComparisonFixtureGit(test, repoPath, "config", "user.email", "unborn-worktree@example.invalid")
	writeComparisonFixtureFile(test, filepath.Join(repoPath, "root.txt"), "root\n")
	runComparisonFixtureGit(test, repoPath, "add", "root.txt")
	runComparisonFixtureGit(test, repoPath, "commit", "--quiet", "-m", "root commit")
	unbornPath := filepath.Join(repoPath, "unborn")
	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "--orphan", unbornPath)

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	if _, err := repo.ListWorktreesAgainstBase("main"); err == nil {
		test.Fatal("ListWorktreesAgainstBase() unexpectedly succeeded with an unborn HEAD")
	} else if !strings.Contains(err.Error(), "HEAD") || !strings.Contains(err.Error(), unbornPath) {
		test.Errorf("unborn HEAD error = %v, want path and HEAD context", err)
	}
}

func newWorktreeComparisonFixture(test *testing.T) worktreeComparisonFixture {
	test.Helper()
	fixtureRoot := test.TempDir()
	repoPath := filepath.Join(fixtureRoot, "repo")
	mainPath := repoPath
	featurePath := filepath.Join(fixtureRoot, "feature")
	aheadPath := filepath.Join(fixtureRoot, "ahead")
	divergedPath := filepath.Join(fixtureRoot, "diverged")
	detachedPath := filepath.Join(fixtureRoot, "detached")

	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		test.Fatalf("create repository directory: %v", err)
	}
	runComparisonFixtureGit(test, repoPath, "init", "--quiet", "--initial-branch=main")
	runComparisonFixtureGit(test, repoPath, "config", "user.name", "worktree comparison test")
	runComparisonFixtureGit(test, repoPath, "config", "user.email", "worktree-comparison@example.invalid")
	writeComparisonFixtureFile(test, filepath.Join(repoPath, "root.txt"), "root\n")
	runComparisonFixtureGit(test, repoPath, "add", "root.txt")
	runComparisonFixtureGit(test, repoPath, "commit", "--quiet", "-m", "root commit")

	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "-b", "feature", featurePath)
	writeComparisonFixtureFile(test, filepath.Join(featurePath, "feature.txt"), "feature\n")
	runComparisonFixtureGit(test, featurePath, "add", "feature.txt")
	runComparisonFixtureGit(test, featurePath, "commit", "--quiet", "-m", "feature commit")

	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "-b", "diverged", divergedPath)
	writeComparisonFixtureFile(test, filepath.Join(divergedPath, "diverged.txt"), "diverged\n")
	runComparisonFixtureGit(test, divergedPath, "add", "diverged.txt")
	runComparisonFixtureGit(test, divergedPath, "commit", "--quiet", "-m", "diverged commit")
	runComparisonFixtureGit(test, repoPath, "merge", "--quiet", "--no-ff", "feature", "-m", "merge feature")

	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "-b", "ahead", aheadPath)
	writeComparisonFixtureFile(test, filepath.Join(aheadPath, "ahead.txt"), "ahead\n")
	runComparisonFixtureGit(test, aheadPath, "add", "ahead.txt")
	runComparisonFixtureGit(test, aheadPath, "commit", "--quiet", "-m", "ahead commit")

	runComparisonFixtureGit(test, repoPath, "worktree", "add", "--quiet", "--detach", detachedPath, "HEAD")
	writeComparisonFixtureFile(test, filepath.Join(divergedPath, "root.txt"), "staged from diverged\n")
	runComparisonFixtureGit(test, divergedPath, "add", "root.txt")
	writeComparisonFixtureFile(test, filepath.Join(divergedPath, "untracked.txt"), "untracked\n")

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	indexFiles := make(map[string][]byte)
	indexTimes := make(map[string]time.Time)
	for _, path := range []string{mainPath, featurePath, aheadPath, divergedPath, detachedPath} {
		indexPath := strings.TrimSpace(runComparisonFixtureGit(test, path, "rev-parse", "--git-path", "index"))
		if !filepath.IsAbs(indexPath) {
			indexPath = filepath.Join(path, indexPath)
		}
		data, err := os.ReadFile(indexPath)
		if err != nil {
			test.Fatalf("read index for %q: %v", path, err)
		}
		info, err := os.Stat(indexPath)
		if err != nil {
			test.Fatalf("stat index for %q: %v", path, err)
		}
		indexFiles[path] = data
		indexTimes[path] = info.ModTime()
	}

	return worktreeComparisonFixture{
		repo:       repo,
		mainPath:   mainPath,
		feature:    featurePath,
		ahead:      aheadPath,
		diverged:   divergedPath,
		detached:   detachedPath,
		base:       "main",
		indexFiles: indexFiles,
		indexTimes: indexTimes,
	}
}

func TestWorktreeComparisonFixtureHasExpectedBranches(test *testing.T) {
	fixture := newWorktreeComparisonFixture(test)
	refs := strings.Fields(runComparisonFixtureGit(test, fixture.mainPath, "for-each-ref", "--format=%(refname)", "refs/heads"))
	sort.Strings(refs)
	expected := []string{"refs/heads/ahead", "refs/heads/diverged", "refs/heads/feature", "refs/heads/main"}
	if !reflect.DeepEqual(refs, expected) {
		test.Errorf("fixture branches = %v, want %v", refs, expected)
	}
}

func writeComparisonFixtureFile(test *testing.T, path, contents string) {
	test.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		test.Fatalf("write %s: %v", path, err)
	}
}

func runComparisonFixtureGit(test *testing.T, path string, args ...string) string {
	test.Helper()
	command := exec.Command("git", args...)
	command.Dir = path
	output, err := command.CombinedOutput()
	if err != nil {
		test.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}
