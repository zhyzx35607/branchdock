package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeListDisplaysStatusAndMarkers(t *testing.T) {
	repository, linked := newWorktreeCLIRepo(t)
	if err := os.WriteFile(filepath.Join(linked, "pending.txt"), []byte("未提交\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err := run([]string{"worktree", "list", "--root", linked}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("worktree list failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	output := stdout.String()
	for _, expected := range []string{"标记", "分支", "未提交", "路径", "主工作区", "当前工作区", "main", "feature/list", "有", repository, linked} {
		if !strings.Contains(output, expected) {
			t.Errorf("worktree list output omitted %q: %s", expected, output)
		}
	}
	mainRow := worktreeCLIRow(output, repository)
	if len(mainRow) < 4 || !strings.Contains(mainRow[0], "主工作区") || strings.Contains(mainRow[0], "当前工作区") || mainRow[2] != "无" {
		t.Errorf("main worktree row = %v, want main marker and clean status", mainRow)
	}
	linkedRow := worktreeCLIRow(output, linked)
	if len(linkedRow) < 4 || !strings.Contains(linkedRow[0], "当前工作区") || strings.Contains(linkedRow[0], "主工作区") || linkedRow[1] != "feature/list" || linkedRow[2] != "有" {
		t.Errorf("linked worktree row = %v, want current marker, feature branch, and dirty status", linkedRow)
	}
}

func TestWorktreeHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"worktree", "--help"}, {"worktree", "list", "--help"}} {
		var stdout, stderr bytes.Buffer
		if err := run(args, &stdout, &stderr); err != nil {
			t.Fatalf("%v failed: %v; stdout=%s stderr=%s", args, err, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String()+stderr.String(), "--root") {
			t.Errorf("%v help omitted --root: stdout=%s stderr=%s", args, stdout.String(), stderr.String())
		}
	}
}

func worktreeCLIRow(output, path string) []string {
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, path) {
			return strings.Fields(line)
		}
	}
	return nil
}

func newWorktreeCLIRepo(t *testing.T) (string, string) {
	t.Helper()
	repository := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repository, 0o755); err != nil {
		t.Fatal(err)
	}
	worktreeCLIGit(t, repository, "init", "--quiet", "--initial-branch=main")
	worktreeCLIGit(t, repository, "config", "user.name", "Branchdock Test")
	worktreeCLIGit(t, repository, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repository, "tracked.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	worktreeCLIGit(t, repository, "add", "tracked.txt")
	worktreeCLIGit(t, repository, "commit", "--quiet", "-m", "创建工作区列表测试基础提交")
	linked := filepath.Join(t.TempDir(), "feature")
	worktreeCLIGit(t, repository, "worktree", "add", "--quiet", "-b", "feature/list", linked)
	return repository, linked
}

func worktreeCLIGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
