package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBranchActivityCommandListsAllBranchesInRecentCommitOrderReadOnly(t *testing.T) {
	repo := newBranchActivityRepo(t)
	createBranchActivityCommit(t, repo, "recent", "近期提交", time.Now().Add(-24*time.Hour))
	branchActivityGit(t, repo, "switch", "main")
	branchActivityGit(t, repo, "branch", "stale")
	if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchBefore := strings.TrimSpace(branchActivityGit(t, repo, "branch", "--show-current"))
	headBefore := strings.TrimSpace(branchActivityGit(t, repo, "rev-parse", "HEAD"))
	refsBefore := branchActivityGit(t, repo, "show-ref", "--heads")
	statusBefore := branchActivityGit(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")

	var stdout, stderr bytes.Buffer
	err := run([]string{"branch-activity", "--repo", repo, "--stale-after", "30d"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("branch-activity text output failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("branch-activity output has %d lines, want heading, header, and all 3 branches: %s", len(lines), stdout.String())
	}
	if !strings.Contains(lines[2], "recent") || !strings.Contains(lines[2], "近期活跃") || !strings.Contains(lines[2], "近期提交") {
		t.Errorf("newest branch should appear first and be marked active: %s", lines[2])
	}
	if !strings.Contains(lines[3], "main") || !strings.Contains(lines[3], "可能停滞") || !strings.Contains(lines[4], "stale") || !strings.Contains(lines[4], "可能停滞") {
		t.Errorf("old branches should remain visible and be marked stale: %s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("branch-activity text output unexpectedly wrote to stderr: %s", stderr.String())
	}
	if got := strings.TrimSpace(branchActivityGit(t, repo, "branch", "--show-current")); got != branchBefore {
		t.Errorf("current branch changed from %q to %q", branchBefore, got)
	}
	if got := strings.TrimSpace(branchActivityGit(t, repo, "rev-parse", "HEAD")); got != headBefore {
		t.Errorf("HEAD changed from %q to %q", headBefore, got)
	}
	if got := branchActivityGit(t, repo, "show-ref", "--heads"); got != refsBefore {
		t.Errorf("local branches changed during branch-activity: before %q, after %q", refsBefore, got)
	}
	if got := branchActivityGit(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all"); got != statusBefore {
		t.Errorf("worktree status changed during branch-activity: before %q, after %q", statusBefore, got)
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"branch-activity", "--repo", repo, "--stale-after", "30d", "--json"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("branch-activity JSON output failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	var result struct {
		StaleAfter string `json:"stale_after"`
		Branches   []struct {
			Branch            string `json:"branch"`
			LastCommit        string `json:"last_commit"`
			LastCommitTime    string `json:"last_commit_time"`
			LastCommitMessage string `json:"last_commit_message"`
			RecentActive      bool   `json:"recent_active"`
		} `json:"branches"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode branch-activity JSON: %v; output=%s", err, stdout.String())
	}
	if result.StaleAfter != "30d" || len(result.Branches) != 3 {
		t.Fatalf("branch-activity JSON threshold/branches = %q/%d, want 30d/3", result.StaleAfter, len(result.Branches))
	}
	if result.Branches[0].Branch != "recent" || !result.Branches[0].RecentActive || result.Branches[0].LastCommit == "" || result.Branches[0].LastCommitTime == "" || result.Branches[0].LastCommitMessage != "近期提交" {
		t.Errorf("recent JSON branch = %+v, want recent branch details and active classification", result.Branches[0])
	}
	for _, branch := range result.Branches[1:] {
		if branch.RecentActive {
			t.Errorf("old branch %q unexpectedly classified as active", branch.Branch)
		}
	}
}

func TestBranchActivityHelpAndValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run([]string{"--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "branch-activity --repo DIR [--stale-after 30d] [--json]") {
		t.Fatalf("top-level help omits branch-activity: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	err = run([]string{"branch-activity", "--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String()+stderr.String(), "不會隐藏旧分支") && !strings.Contains(stdout.String()+stderr.String(), "不会隐藏旧分支") {
		t.Errorf("branch-activity help omits threshold behavior: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--stale-after", "30d"}, expected: "请通过 --repo"},
		{args: []string{"--repo", ".", "--stale-after", ""}, expected: "--stale-after"},
		{args: []string{"--repo", ".", "--stale-after", "0d"}, expected: "--stale-after"},
		{args: []string{"--repo", ".", "--stale-after", "invalid"}, expected: "--stale-after"},
		{args: []string{"--repo", ".", "--stale-after", "-1h"}, expected: "--stale-after"},
		{args: []string{"--repo", ".", "--stale-after", "30d", "extra"}, expected: "不接受位置参数"},
	} {
		stdout.Reset()
		stderr.Reset()
		err := run(append([]string{"branch-activity"}, testCase.args...), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), testCase.expected) {
			t.Errorf("arguments %v error = %v, want error containing %q", testCase.args, err, testCase.expected)
		}
	}
	if duration, err := parseBranchActivityDuration("720h"); err != nil || duration != 30*24*time.Hour {
		t.Errorf("parse Go duration 720h = %v, %v; want 30 days", duration, err)
	}
}

func newBranchActivityRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	branchActivityGit(t, repo, "init", "--quiet", "--initial-branch=main")
	branchActivityGit(t, repo, "config", "user.name", "Branchdock Test")
	branchActivityGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchActivityGit(t, repo, "add", "base.txt")
	commitAt := time.Now().Add(-50 * 24 * time.Hour)
	branchActivityCommit(t, repo, "initial stale commit", commitAt)
	return repo
}

func createBranchActivityCommit(t *testing.T, repo, branch, message string, committedAt time.Time) {
	t.Helper()
	branchActivityGit(t, repo, "switch", "-c", branch)
	if err := os.WriteFile(filepath.Join(repo, branch+".txt"), []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchActivityGit(t, repo, "add", branch+".txt")
	branchActivityCommit(t, repo, message, committedAt)
}

func branchActivityCommit(t *testing.T, repo, message string, committedAt time.Time) {
	t.Helper()
	command := exec.Command("git", "-C", repo, "commit", "--quiet", "-m", message)
	date := committedAt.UTC().Format(time.RFC3339)
	command.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git commit failed: %v\n%s", err, output)
	}
}

func branchActivityGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", repo}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
