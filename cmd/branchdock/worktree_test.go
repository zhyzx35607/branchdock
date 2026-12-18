package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
)

func TestWorktreeListDisplaysStatusAndMarkers(t *testing.T) {
	repository, linked := newWorktreeCLIRepo(t)
	if err := os.WriteFile(filepath.Join(linked, "tracked.txt"), []byte("feature\nextra\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(linked, "feature-only.txt"), []byte("feature file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	worktreeCLIGit(t, linked, "add", "tracked.txt", "feature-only.txt")
	worktreeCLIGit(t, linked, "commit", "--quiet", "-m", "添加工作区摘要测试差异")
	if err := os.WriteFile(filepath.Join(linked, "pending.txt"), []byte("未提交\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err := run([]string{"worktree", "list", "--root", linked}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("worktree list failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	output := stdout.String()
	for _, expected := range []string{"标记", "分支", "未提交", "领先提交数", "文件数", "新增行", "删除行", "摘要说明", "路径", "主工作区", "当前工作区", "main", "feature/list", "有", repository, linked} {
		if !strings.Contains(output, expected) {
			t.Errorf("worktree list output omitted %q: %s", expected, output)
		}
	}
	mainRow := worktreeCLIRow(output, repository)
	if len(mainRow) < 4 || !strings.Contains(mainRow[0], "主工作区") || strings.Contains(mainRow[0], "当前工作区") || mainRow[2] != "无" {
		t.Errorf("main worktree row = %v, want main marker and clean status", mainRow)
	}
	if len(mainRow) < 9 || mainRow[3] != "—" || mainRow[7] == "摘要暂不可用" {
		t.Errorf("main worktree summary row = %v, want a clean-summary message rather than numeric zeros", mainRow)
	}
	linkedRow := worktreeCLIRow(output, linked)
	if len(linkedRow) < 9 || !strings.Contains(linkedRow[0], "当前工作区") || strings.Contains(linkedRow[0], "主工作区") || linkedRow[1] != "feature/list" || linkedRow[2] != "有" {
		t.Errorf("linked worktree row = %v, want current marker, feature branch, and dirty status", linkedRow)
	}
	if linkedRow[3] != "1" || linkedRow[4] != "3" || linkedRow[5] != "4" || linkedRow[6] != "1" {
		t.Errorf("linked worktree summary counts = %v, want 1 commit, 3 files (including untracked pending.txt), +4/-1 lines", linkedRow[3:7])
	}
}

func TestWorktreeChangeSummaryUsesMessageForCleanAndUnavailable(t *testing.T) {
	for _, test := range []struct {
		status  string
		message string
	}{
		{status: "clean", message: "没有本地提交或文件变化"},
		{status: "unavailable", message: "无法读取差异"},
	} {
		worktree := gitrepo.Worktree{SummaryStatus: test.status, SummaryMessage: test.message}
		ahead, files, insertions, deletions, message := worktreeChangeSummary(worktree)
		if ahead != "—" || files != "—" || insertions != "—" || deletions != "—" || message != test.message {
			t.Errorf("%s summary = %q/%q/%q/%q/%q, want message and no misleading zero counts", test.status, ahead, files, insertions, deletions, message)
		}
	}
}

func TestWorktreeHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"worktree", "--help"}, {"worktree", "list", "--help"}, {"worktree", "create", "--help"}, {"worktree", "remove", "--help"}} {
		var stdout, stderr bytes.Buffer
		if err := run(args, &stdout, &stderr); err != nil {
			t.Fatalf("%v failed: %v; stdout=%s stderr=%s", args, err, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String()+stderr.String(), "--root") {
			t.Errorf("%v help omitted --root: stdout=%s stderr=%s", args, stdout.String(), stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if err := run([]string{"worktree", "create", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("worktree create help failed: %v", err)
	}
	if !strings.Contains(stdout.String()+stderr.String(), "--branch") {
		t.Errorf("worktree create help omitted --branch: stdout=%s stderr=%s", stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"worktree", "remove", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("worktree remove help failed: %v", err)
	}
	if !strings.Contains(stdout.String()+stderr.String(), "--yes") {
		t.Errorf("worktree remove help omitted confirmation flag: stdout=%s stderr=%s", stdout.String(), stderr.String())
	}
}

func TestWorktreeCreateNewBranch(t *testing.T) {
	repository, _ := newWorktreeCLIRepo(t)
	path := filepath.Join(t.TempDir(), "feature with spaces")
	var stdout, stderr bytes.Buffer
	err := run([]string{"worktree", "create", "--root", repository, "--branch", "feature/create", "--base", "main", "--path", path}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("worktree create failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), path) || !strings.Contains(stdout.String(), "feature/create") {
		t.Errorf("worktree create output omitted created path or branch: %s", stdout.String())
	}
	if got := strings.TrimSpace(worktreeCLIGit(t, path, "symbolic-ref", "--short", "HEAD")); got != "feature/create" {
		t.Errorf("created branch = %q, want feature/create", got)
	}
}

func TestWorktreeRemoveRequiresConfirmationAndProtectsChanges(t *testing.T) {
	repository, linked := newWorktreeCLIRepo(t)
	var stdout, stderr bytes.Buffer
	err := run([]string{"worktree", "remove", "--root", repository, "--path", linked}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("worktree remove without confirmation error = %v, want --yes guidance", err)
	}
	if _, err := os.Stat(linked); err != nil {
		t.Fatalf("worktree was removed without confirmation: %v", err)
	}

	if err := os.WriteFile(filepath.Join(linked, "pending.txt"), []byte("未提交\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	err = run([]string{"worktree", "remove", "--root", repository, "--path", linked, "--yes"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "未提交改动") {
		t.Fatalf("removing dirty worktree error = %v, want uncommitted-change guard", err)
	}
	if _, err := os.Stat(filepath.Join(linked, "pending.txt")); err != nil {
		t.Fatalf("dirty worktree contents were removed: %v", err)
	}
}

func TestWorktreeRemoveCleanLinkedWorktreeKeepsBranch(t *testing.T) {
	repository, linked := newWorktreeCLIRepo(t)
	var stdout, stderr bytes.Buffer
	err := run([]string{"worktree", "remove", "--root", repository, "--path", linked, "--yes"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("worktree remove failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(linked); !os.IsNotExist(err) {
		t.Fatalf("removed worktree path still exists: err=%v", err)
	}
	if got := strings.TrimSpace(worktreeCLIGit(t, repository, "branch", "--list", "feature/list")); got != "feature/list" {
		t.Fatalf("branch after worktree removal = %q, want feature/list retained", got)
	}
	if !strings.Contains(stdout.String(), "关联分支保留") {
		t.Errorf("worktree remove output omitted branch-retention notice: %s", stdout.String())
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
