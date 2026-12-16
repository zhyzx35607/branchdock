package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gitstatus "github.com/zhyzx35607/branchdock/internal/git"
)

func TestBranchCommitRangeCommandReportsCommitSummariesWithoutMutatingRepository(t *testing.T) {
	repo := newBranchCommitRangeRepo(t)
	before := snapshotBranchCommitRangeRepo(t, repo)

	var stdout, stderr bytes.Buffer
	err := run([]string{"branch-commit-range", "--repo", repo, "--base", "base", "--target", "target"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("branch-commit-range text output failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	for _, expected := range []string{
		"比较分支：base...target",
		"目标分支领先基准分支：2 个提交",
		"目标分支落后基准分支：1 个提交",
		"领先提交清单（目标分支独有）：",
		"目标分支提交一",
		"目标分支提交二",
		"落后提交清单（基准分支独有）：",
		"基准分支提交",
		"文件变化：2 个，+2 / -0",
		"target-one.txt",
		"target-two.txt",
		"不执行合并、切换分支或改写提交",
	} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("branch-commit-range text output omits %q: %s", expected, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("branch-commit-range text output unexpectedly wrote to stderr: %s", stderr.String())
	}
	if after := snapshotBranchCommitRangeRepo(t, repo); after != before {
		t.Errorf("text output mutated repository state: before %+v, after %+v", before, after)
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"branch-commit-range", "--repo", repo, "--base", "base", "--target", "target", "--json"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("branch-commit-range JSON output failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	var comparison gitstatus.Comparison
	if err := json.Unmarshal(stdout.Bytes(), &comparison); err != nil {
		t.Fatalf("decode branch-commit-range JSON: %v; output=%s", err, stdout.String())
	}
	if comparison.Base != "base" || comparison.Target != "target" || comparison.Ahead != 2 || comparison.Behind != 1 {
		t.Errorf("branch-commit-range comparison = %+v, want base/target with 2 ahead and 1 behind", comparison)
	}
	if len(comparison.AheadCommits) != 2 || len(comparison.BehindCommits) != 1 {
		t.Errorf("branch-commit-range commit lists = ahead %+v, behind %+v; want 2 ahead and 1 behind", comparison.AheadCommits, comparison.BehindCommits)
	} else {
		if got := branchCommitRangeSubjects(comparison.AheadCommits); !got["目标分支提交一"] || !got["目标分支提交二"] {
			t.Errorf("ahead commit summaries omit expected subjects: %+v", comparison.AheadCommits)
		}
		if got := branchCommitRangeSubjects(comparison.BehindCommits); !got["基准分支提交"] {
			t.Errorf("behind commit summaries omit base-only subject: %+v", comparison.BehindCommits)
		}
		for _, commit := range append(comparison.AheadCommits, comparison.BehindCommits...) {
			if commit.Hash == "" {
				t.Errorf("commit summary has an empty hash: %+v", commit)
			}
		}
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(stdout.Bytes(), &object); err != nil {
		t.Fatalf("decode branch-commit-range JSON object: %v", err)
	}
	for _, key := range []string{"base", "target", "merge_base", "ahead", "behind", "ahead_commits", "behind_commits", "changed_files", "files", "files_changed", "insertions", "deletions", "diff_summary"} {
		if _, ok := object[key]; !ok {
			t.Errorf("branch-commit-range JSON object omits %q: %s", key, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("branch-commit-range JSON output unexpectedly wrote to stderr: %s", stderr.String())
	}
	if after := snapshotBranchCommitRangeRepo(t, repo); after != before {
		t.Errorf("JSON output mutated repository state: before %+v, after %+v", before, after)
	}
}

func TestBranchCommitRangeHelpAndRequiredArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run([]string{"--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "branch-commit-range --repo DIR --base BRANCH --target BRANCH [--json]") {
		t.Fatalf("top-level help omits branch-commit-range: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"branch-commit-range", "--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String()+stderr.String(), "不执行合并、切换分支或改写提交") {
		t.Errorf("branch-commit-range help omits read-only behavior: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--base", "base", "--target", "target"}, expected: "请通过 --repo"},
		{args: []string{"--repo", ".", "--target", "target"}, expected: "请通过 --base"},
		{args: []string{"--repo", ".", "--base", "base"}, expected: "请通过 --target"},
		{args: []string{"--repo", ".", "--base", "base", "--target", "target", "extra"}, expected: "不接受位置参数"},
	} {
		stdout.Reset()
		stderr.Reset()
		err := run(append([]string{"branch-commit-range"}, testCase.args...), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), testCase.expected) {
			t.Errorf("arguments %v error = %v, want error containing %q", testCase.args, err, testCase.expected)
		}
	}
}

func newBranchCommitRangeRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForBranchCommitRangeTest(t, repo, "init", "--quiet", "--initial-branch=main")
	gitForBranchCommitRangeTest(t, repo, "config", "user.name", "Branchdock Test")
	gitForBranchCommitRangeTest(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	writeBranchCommitRangeFile(t, repo, "root.txt", "root\n")
	gitForBranchCommitRangeTest(t, repo, "add", "root.txt")
	gitForBranchCommitRangeTest(t, repo, "commit", "--quiet", "-m", "初始提交")

	gitForBranchCommitRangeTest(t, repo, "switch", "-c", "base")
	writeBranchCommitRangeFile(t, repo, "base.txt", "base\n")
	gitForBranchCommitRangeTest(t, repo, "add", "base.txt")
	gitForBranchCommitRangeTest(t, repo, "commit", "--quiet", "-m", "基准分支提交")
	gitForBranchCommitRangeTest(t, repo, "switch", "main")
	gitForBranchCommitRangeTest(t, repo, "switch", "-c", "target")
	writeBranchCommitRangeFile(t, repo, "target-one.txt", "target one\n")
	gitForBranchCommitRangeTest(t, repo, "add", "target-one.txt")
	gitForBranchCommitRangeTest(t, repo, "commit", "--quiet", "-m", "目标分支提交一")
	writeBranchCommitRangeFile(t, repo, "target-two.txt", "target two\n")
	gitForBranchCommitRangeTest(t, repo, "add", "target-two.txt")
	gitForBranchCommitRangeTest(t, repo, "commit", "--quiet", "-m", "目标分支提交二")
	writeBranchCommitRangeFile(t, repo, "untracked.txt", "existing untracked file\n")
	return repo
}

func gitForBranchCommitRangeTest(t *testing.T, repo string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", repo}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

func writeBranchCommitRangeFile(t *testing.T, repo, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

type branchCommitRangeRepoSnapshot struct {
	Branch string
	HEAD   string
	Refs   string
	Status string
}

func snapshotBranchCommitRangeRepo(t *testing.T, repo string) branchCommitRangeRepoSnapshot {
	t.Helper()
	return branchCommitRangeRepoSnapshot{
		Branch: strings.TrimSpace(gitForBranchCommitRangeTest(t, repo, "branch", "--show-current")),
		HEAD:   strings.TrimSpace(gitForBranchCommitRangeTest(t, repo, "rev-parse", "HEAD")),
		Refs:   gitForBranchCommitRangeTest(t, repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/"),
		Status: gitForBranchCommitRangeTest(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all"),
	}
}

func branchCommitRangeSubjects(commits []gitstatus.CommitSummary) map[string]bool {
	subjects := make(map[string]bool, len(commits))
	for _, commit := range commits {
		subjects[commit.Subject] = true
	}
	return subjects
}
