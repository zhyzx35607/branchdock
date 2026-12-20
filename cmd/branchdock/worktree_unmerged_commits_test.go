package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
)

func TestUnmergedWorktreeCommitsCommandJSONAndAlias(t *testing.T) {
	repository, linked := newWorktreeCLIRepo(t)
	if err := os.WriteFile(filepath.Join(repository, "base-only.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	worktreeCLIGit(t, repository, "add", "base-only.txt")
	worktreeCLIGit(t, repository, "commit", "--quiet", "-m", "base-only commit")

	if err := os.WriteFile(filepath.Join(linked, "feature-only.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	worktreeCLIGit(t, linked, "add", "feature-only.txt")
	worktreeCLIGit(t, linked, "commit", "--quiet", "-m", "feature-only commit")
	if err := os.WriteFile(filepath.Join(linked, "staged.txt"), []byte("staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	worktreeCLIGit(t, linked, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(linked, "untracked.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err := run([]string{"unmerged-worktree-commits", "--repo", repository, "--base", "main", "--json"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("unmerged-worktree-commits JSON failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.HasPrefix(strings.TrimSpace(stdout.String()), "[") {
		t.Fatalf("JSON output is not a raw worktree array: %s", stdout.String())
	}
	var worktrees []gitrepo.Worktree
	if err := json.Unmarshal(stdout.Bytes(), &worktrees); err != nil {
		t.Fatalf("decode unmerged worktree JSON: %v; output=%s", err, stdout.String())
	}
	if len(worktrees) != 2 {
		t.Fatalf("JSON contains %d worktrees, want 2: %+v", len(worktrees), worktrees)
	}
	byPath := make(map[string]gitrepo.Worktree, len(worktrees))
	for _, worktree := range worktrees {
		byPath[worktree.Path] = worktree
	}
	main := byPath[repository]
	if !main.IsMain || main.Ahead != 0 || main.Behind != 0 || len(main.AheadCommits) != 0 {
		t.Errorf("main worktree comparison = %+v, want clean main at base", main)
	}
	feature := byPath[linked]
	if feature.Branch != "feature/list" || feature.Ahead != 1 || feature.Behind != 1 {
		t.Errorf("feature worktree comparison = %+v, want feature/list ahead and behind by 1", feature)
	}
	if len(feature.AheadCommits) != 1 || feature.AheadCommits[0].Subject != "feature-only commit" {
		t.Errorf("feature ahead commits = %+v, want feature-only commit", feature.AheadCommits)
	}
	files := make(map[string]gitrepo.FileChange, len(feature.UncommittedFiles))
	for _, file := range feature.UncommittedFiles {
		files[file.Path] = file
	}
	if !files["staged.txt"].Staged || !files["untracked.txt"].Untracked {
		t.Errorf("feature uncommitted files = %+v, want staged.txt and untracked.txt with their states", feature.UncommittedFiles)
	}
	if stderr.Len() != 0 {
		t.Errorf("JSON command unexpectedly wrote to stderr: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"worktree", "unmerged-commits", "--root", linked, "--base", "main"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("worktree unmerged-commits alias failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	for _, expected := range []string{"基准分支：main", linked, "feature/list", "feature-only commit", "staged.txt", "untracked.txt"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("text output omitted %q: %s", expected, stdout.String())
		}
	}
}

func TestUnmergedWorktreeCommitsCommandRequiresBaseAndShowsHelp(t *testing.T) {
	repository, _ := newWorktreeCLIRepo(t)
	var stdout, stderr bytes.Buffer
	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--help"}, expected: "unmerged-worktree-commits"},
		{args: []string{"worktree", "--help"}, expected: "unmerged-commits"},
	} {
		stdout.Reset()
		stderr.Reset()
		if err := run(testCase.args, &stdout, &stderr); err != nil {
			t.Fatalf("help %v failed: %v; stdout=%s stderr=%s", testCase.args, err, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String()+stderr.String(), testCase.expected) {
			t.Errorf("help %v omits %q: stdout=%s stderr=%s", testCase.args, testCase.expected, stdout.String(), stderr.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	err := run([]string{"unmerged-worktree-commits", "--repo", repository}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "--base") {
		t.Errorf("command without --base error = %v, want required --base guidance", err)
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"worktree", "unmerged-commits", "--root", repository, "--base", "main", "unexpected"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "不接受位置参数") {
		t.Errorf("command with a positional argument error = %v, want positional-argument validation", err)
	}
}
