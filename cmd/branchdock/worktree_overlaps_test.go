package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
)

func TestWorktreeOverlapsCommandReportsSharedPathsAndAreas(t *testing.T) {
	repository, linked := newWorktreeCLIRepo(t)
	if err := os.WriteFile(filepath.Join(repository, "tracked.txt"), []byte("base\nmain staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	worktreeCLIGit(t, repository, "add", "tracked.txt")
	if err := os.WriteFile(filepath.Join(linked, "tracked.txt"), []byte("base\nlinked unstaged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, worktreePath := range []string{repository, linked} {
		if err := os.WriteFile(filepath.Join(worktreePath, "shared-untracked.txt"), []byte("untracked\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var stdout, stderr bytes.Buffer
	err := run([]string{"worktree", "overlaps", "--root", repository, "--json"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("worktree overlaps JSON failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	var overlaps []gitrepo.OverlappingWorktreeFile
	if err := json.Unmarshal(stdout.Bytes(), &overlaps); err != nil {
		t.Fatalf("decode worktree overlaps JSON: %v; output=%s", err, stdout.String())
	}
	if len(overlaps) != 2 {
		t.Fatalf("worktree overlaps JSON has %d files, want 2: %+v", len(overlaps), overlaps)
	}
	byPath := make(map[string]gitrepo.OverlappingWorktreeFile, len(overlaps))
	for _, overlap := range overlaps {
		byPath[overlap.Path] = overlap
	}
	tracked := byPath["tracked.txt"]
	if len(tracked.Worktrees) != 2 {
		t.Fatalf("tracked.txt has %d worktrees, want 2: %+v", len(tracked.Worktrees), tracked)
	}
	seenBranches := make(map[string]bool)
	for _, worktree := range tracked.Worktrees {
		seenBranches[worktree.Branch] = true
		if worktree.WorktreePath == "" || worktree.Status == "" {
			t.Errorf("tracked.txt worktree is missing path or status: %+v", worktree)
		}
		if worktree.Branch == "main" && !worktreeOverlapFlagSet(worktree.Staged) {
			t.Errorf("main tracked.txt change is not marked staged: %+v", worktree)
		}
		if worktree.Branch == "feature/list" && !worktreeOverlapFlagSet(worktree.Unstaged) {
			t.Errorf("feature tracked.txt change is not marked unstaged: %+v", worktree)
		}
	}
	if !seenBranches["main"] {
		t.Errorf("tracked.txt overlap omits main worktree: %+v", tracked)
	}
	if !seenBranches["feature/list"] {
		t.Errorf("tracked.txt overlap omits linked worktree: %+v", tracked)
	}
	untracked := byPath["shared-untracked.txt"]
	if len(untracked.Worktrees) != 2 {
		t.Fatalf("shared-untracked.txt has %d worktrees, want 2: %+v", len(untracked.Worktrees), untracked)
	}
	for _, worktree := range untracked.Worktrees {
		if !worktreeOverlapFlagSet(worktree.Untracked) {
			t.Errorf("untracked path is not marked untracked: %+v", worktree)
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("JSON worktree overlaps unexpectedly wrote to stderr: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"worktree", "overlaps", "--root", repository}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("worktree overlaps text failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	for _, expected := range []string{"重复文件路径", "工作区路径", "暂存", "未暂存", "未跟踪", "是", "否", "tracked.txt", "shared-untracked.txt", "feature/list"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("worktree overlaps text output omitted %q: %s", expected, stdout.String())
		}
	}
}

func TestWorktreeOverlapsCommandEmptyHelpAndValidation(t *testing.T) {
	repository, _ := newWorktreeCLIRepo(t)
	var stdout, stderr bytes.Buffer
	err := run([]string{"--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "worktree overlaps [选项]") {
		t.Fatalf("top-level help omits worktree overlaps: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"worktree", "--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "overlaps 查看多个工作区") {
		t.Fatalf("worktree help omits overlaps: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"worktree", "overlaps", "--root", repository}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "没有发现跨工作区重复修改的文件") {
		t.Fatalf("empty overlaps output = %q, error = %v; want clear Chinese message", stdout.String(), err)
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"worktree", "overlaps", "--root", repository, "--json"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("empty overlaps JSON failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	var empty []gitrepo.OverlappingWorktreeFile
	if err := json.Unmarshal(stdout.Bytes(), &empty); err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("empty overlaps JSON = %q, decoded=%v error=%v; want empty array", stdout.String(), empty, err)
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"worktree", "overlaps", "--help"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("worktree overlaps help failed: %v", err)
	}
	for _, expected := range []string{"--root", "--json", "重复修改"} {
		if !strings.Contains(stdout.String()+stderr.String(), expected) {
			t.Errorf("worktree overlaps help omitted %q: stdout=%s stderr=%s", expected, stdout.String(), stderr.String())
		}
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"worktree", "overlaps", "--root", "  "}, expected: "Git 仓库目录不能为空"},
		{args: []string{"worktree", "overlaps", "unexpected"}, expected: "不接受位置参数"},
	} {
		stdout.Reset()
		stderr.Reset()
		err := run(testCase.args, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), testCase.expected) {
			t.Errorf("run(%v) error = %v, want %q", testCase.args, err, testCase.expected)
		}
	}
}

func worktreeOverlapFlagSet(value any) bool {
	formatted := fmt.Sprint(value)
	return formatted != "" && formatted != "false" && formatted != "0"
}
