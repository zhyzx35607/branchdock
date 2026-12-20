package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeFileDiffCommandShowsSelectedWorktreeAndKeepsGitState(t *testing.T) {
	repository, linked := newWorktreeCLIRepo(t)
	if err := os.WriteFile(filepath.Join(repository, "tracked.txt"), []byte("base\nmain unstaged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(linked, "tracked.txt"), []byte("base\nlinked staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	worktreeCLIGit(t, linked, "add", "tracked.txt")
	if err := os.WriteFile(filepath.Join(linked, "tracked.txt"), []byte("base\nlinked staged\nlinked unstaged\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	before := []worktreeFileDiffCLISnapshot{
		snapshotWorktreeFileDiffCLIState(t, repository),
		snapshotWorktreeFileDiffCLIState(t, linked),
	}

	var stdout, stderr bytes.Buffer
	err := run([]string{
		"worktree", "diff-file", "--root", repository,
		"--file", "tracked.txt", "--area", "unstaged",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("worktree diff-file default target failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "区域：unstaged") || !strings.Contains(stdout.String(), "+main unstaged") || strings.Contains(stdout.String(), "linked staged") {
		t.Errorf("default worktree diff omitted main worktree's unstaged change: %s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("worktree diff-file unexpectedly wrote to stderr: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{
		"worktree", "diff-file", "--root", repository, "--path", linked,
		"--file", "tracked.txt", "--area", "unstaged", "--json",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("worktree diff-file JSON failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	var diff struct {
		Path   string `json:"path"`
		Area   string `json:"area"`
		Status string `json:"status"`
		Diff   string `json:"diff"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &diff); err != nil {
		t.Fatalf("decode worktree diff-file JSON: %v; output=%s", err, stdout.String())
	}
	if diff.Path != "tracked.txt" || diff.Area != "unstaged" || diff.Status != "M" || !strings.Contains(diff.Diff, "+linked unstaged") || strings.Contains(diff.Diff, "+linked staged") {
		t.Errorf("selected worktree JSON diff = %+v, want only its unstaged change", diff)
	}
	if stderr.Len() != 0 {
		t.Errorf("JSON worktree diff-file unexpectedly wrote to stderr: %s", stderr.String())
	}

	for index, path := range []string{repository, linked} {
		after := snapshotWorktreeFileDiffCLIState(t, path)
		if !bytes.Equal(after.status, before[index].status) || after.head != before[index].head || !bytes.Equal(after.index, before[index].index) || !bytes.Equal(after.file, before[index].file) {
			t.Errorf("worktree diff-file changed Git or file state for %q", path)
		}
	}
}

func TestWorktreeFileDiffCommandHelpAndValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("top-level help failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "worktree <create|list|remove|diff-file>") {
		t.Errorf("top-level help omitted diff-file command: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"worktree", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("worktree help failed: %v", err)
	}
	for _, expected := range []string{"diff-file", "--path", "--file", "--area", "staged", "unstaged", "untracked", "--json"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("worktree help omitted %q: %s", expected, stdout.String())
		}
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"worktree", "diff-file", "--area", "staged"}, expected: "请通过 --file"},
		{args: []string{"worktree", "diff-file", "--file", "tracked.txt"}, expected: "请通过 --area"},
		{args: []string{"worktree", "diff-file", "--file", "tracked.txt", "--area", "invalid"}, expected: "差异区域必须是 staged、unstaged 或 untracked"},
		{args: []string{"worktree", "diff-file", "--file", "tracked.txt", "--area", "staged", "unexpected"}, expected: "不接受位置参数"},
	} {
		stdout.Reset()
		stderr.Reset()
		err := run(testCase.args, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), testCase.expected) {
			t.Errorf("run(%v) error = %v, want %q", testCase.args, err, testCase.expected)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"worktree", "diff-file", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("worktree diff-file help failed: %v", err)
	}
	for _, expected := range []string{"--root", "--path", "--file", "--area", "--json"} {
		if !strings.Contains(stderr.String(), expected) {
			t.Errorf("worktree diff-file help omitted %q: %s", expected, stderr.String())
		}
	}
}

type worktreeFileDiffCLISnapshot struct {
	status []byte
	head   string
	index  []byte
	file   []byte
}

func snapshotWorktreeFileDiffCLIState(t *testing.T, worktreePath string) worktreeFileDiffCLISnapshot {
	t.Helper()
	gitDir := strings.TrimSpace(worktreeCLIGit(t, worktreePath, "rev-parse", "--absolute-git-dir"))
	index, err := os.ReadFile(filepath.Join(gitDir, "index"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join(worktreePath, "tracked.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return worktreeFileDiffCLISnapshot{
		status: []byte(worktreeCLIGit(t, worktreePath, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all")),
		head:   strings.TrimSpace(worktreeCLIGit(t, worktreePath, "rev-parse", "HEAD")),
		index:  index,
		file:   file,
	}
}
