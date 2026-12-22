package branch_diff_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
)

func TestListCommitRangeCommitsReturnsLatestFirst(t *testing.T) {
	repo := newCommitRangeRepo(t)

	commits, err := branch_diff.ListCommitRangeCommits(repo, "main")
	if err != nil {
		t.Fatalf("list commit range commits: %v", err)
	}
	if got, want := commitRangeSubjects(commits), []string{"range end", "range start", "root commit"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("commit subjects = %v, want latest-first %v", got, want)
	}
	for _, commit := range commits {
		if commit.Hash == "" {
			t.Errorf("commit summary has an empty hash: %+v", commit)
		}
	}
}

func TestCompareCommitRangeIncludesEndpointsAndDiffsFromStartParent(t *testing.T) {
	repo := newCommitRangeRepo(t)
	start := commitRangeGit(t, repo, "rev-parse", "HEAD~1")
	end := commitRangeGit(t, repo, "rev-parse", "HEAD")

	result, err := branch_diff.CompareCommitRange(repo, strings.TrimSpace(start), "main")
	if err != nil {
		t.Fatalf("compare commit range: %v", err)
	}
	if result.Start.Hash != strings.TrimSpace(start) || result.Start.Subject != "range start" {
		t.Errorf("start summary = %+v, want range start %s", result.Start, strings.TrimSpace(start))
	}
	if result.End.Hash != strings.TrimSpace(end) || result.End.Subject != "range end" {
		t.Errorf("end summary = %+v, want range end %s", result.End, strings.TrimSpace(end))
	}
	if got, want := commitRangeSubjects(result.Commits), []string{"range start", "range end"}; !reflect.DeepEqual(got, want) {
		t.Errorf("range subjects = %v, want chronological %v", got, want)
	}
	if got, want := commitRangeFilePaths(result.Files), []string{"range-end.txt", "range-start.txt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("range files = %v, want %v", got, want)
	}
	if result.Insertions != 2 || result.Deletions != 0 || result.Empty {
		t.Errorf("range aggregate = +%d/-%d, empty=%t; want +2/-0, non-empty", result.Insertions, result.Deletions, result.Empty)
	}
	if !strings.Contains(result.Patch, "range-start.txt") || !strings.Contains(result.Patch, "range-end.txt") {
		t.Errorf("range patch omits an endpoint change: %s", result.Patch)
	}
}

func TestCompareCommitRangeSupportsRootStart(t *testing.T) {
	repo := newCommitRangeRepo(t)
	root := strings.TrimSpace(commitRangeGit(t, repo, "rev-list", "--max-parents=0", "HEAD"))

	result, err := branch_diff.CompareCommitRange(repo, root, "main")
	if err != nil {
		t.Fatalf("compare root commit range: %v", err)
	}
	if got, want := commitRangeSubjects(result.Commits), []string{"root commit", "range start", "range end"}; !reflect.DeepEqual(got, want) {
		t.Errorf("root range subjects = %v, want chronological %v", got, want)
	}
	if got, want := commitRangeFilePaths(result.Files), []string{"range-end.txt", "range-start.txt", "root.txt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("root range files = %v, want %v", got, want)
	}
	if result.Insertions != 3 || result.Deletions != 0 || result.Empty {
		t.Errorf("root range aggregate = +%d/-%d, empty=%t; want +3/-0, non-empty", result.Insertions, result.Deletions, result.Empty)
	}
}

func TestCompareCommitRangeRejectsNonAncestorAndDoesNotMutateRepository(t *testing.T) {
	repo := newCommitRangeRepo(t)
	root := strings.TrimSpace(commitRangeGit(t, repo, "rev-list", "--max-parents=0", "HEAD"))
	end := strings.TrimSpace(commitRangeGit(t, repo, "rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "root.txt"), []byte("staged change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitRangeGit(t, repo, "add", "root.txt")
	if err := os.WriteFile(filepath.Join(repo, "root.txt"), []byte("worktree change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotCommitRangeRepo(t, repo)

	if _, err := branch_diff.CompareCommitRange(repo, end, root); err == nil || !strings.Contains(err.Error(), "not an ancestor") {
		t.Fatalf("reverse range error = %v, want non-ancestor rejection", err)
	}
	if _, err := branch_diff.CompareCommitRange(repo, root, end); err != nil {
		t.Fatalf("valid dirty-worktree range: %v", err)
	}
	if _, err := branch_diff.ListCommitRangeCommits(repo, "main"); err != nil {
		t.Fatalf("list commits with dirty worktree: %v", err)
	}
	if after := snapshotCommitRangeRepo(t, repo); !reflect.DeepEqual(after, before) {
		t.Errorf("range operations mutated repository state: before %+v, after %+v", before, after)
	}
}

func newCommitRangeRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	commitRangeGit(t, repo, "init", "--quiet", "--initial-branch=main")
	commitRangeGit(t, repo, "config", "user.name", "Commit Range Test")
	commitRangeGit(t, repo, "config", "user.email", "commit-range@example.invalid")
	writeCommitRangeFile(t, repo, "root.txt", "root\n")
	commitRangeGit(t, repo, "add", "root.txt")
	commitRangeGit(t, repo, "commit", "--quiet", "-m", "root commit")
	writeCommitRangeFile(t, repo, "range-start.txt", "start\n")
	commitRangeGit(t, repo, "add", "range-start.txt")
	commitRangeGit(t, repo, "commit", "--quiet", "-m", "range start")
	writeCommitRangeFile(t, repo, "range-end.txt", "end\n")
	commitRangeGit(t, repo, "add", "range-end.txt")
	commitRangeGit(t, repo, "commit", "--quiet", "-m", "range end")
	return repo
}

func commitRangeGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", repo}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

func writeCommitRangeFile(t *testing.T, repo, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

type commitRangeRepoSnapshot struct {
	Head   string
	Refs   string
	Status string
	Index  []byte
}

func snapshotCommitRangeRepo(t *testing.T, repo string) commitRangeRepoSnapshot {
	t.Helper()
	index, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	return commitRangeRepoSnapshot{
		Head:   strings.TrimSpace(commitRangeGit(t, repo, "rev-parse", "HEAD")),
		Refs:   commitRangeGit(t, repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/"),
		Status: commitRangeGit(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all"),
		Index:  index,
	}
}

func commitRangeSubjects(commits []branch_diff.Commit) []string {
	subjects := make([]string, 0, len(commits))
	for _, commit := range commits {
		subjects = append(subjects, commit.Subject)
	}
	return subjects
}

func commitRangeFilePaths(files []branch_diff.FileStat) []string {
	paths := make([]string, 0, len(files))
	for _, file := range files {
		paths = append(paths, file.Path)
	}
	return paths
}
