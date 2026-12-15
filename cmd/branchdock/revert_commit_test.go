package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRevertCommandHelpAndValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("top-level help failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "revert <preview|apply|status|continue|abort>") {
		t.Fatalf("top-level help omitted revert: %s", stdout.String())
	}

	stdout.Reset()
	if err := run([]string{"revert", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("revert help failed: %v", err)
	}
	for _, expected := range []string{"preview", "apply", "status", "continue", "abort", "--path", "--root", "--commit", "--yes"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("revert help omitted %q: %s", expected, stdout.String())
		}
	}

	if err := run([]string{"revert", "preview", "--root", t.TempDir()}, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "请通过 --commit") {
		t.Errorf("missing commit error = %v, want a localized --commit error", err)
	}
	if err := run([]string{"revert", "status", "unexpected"}, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "不接受位置参数") {
		t.Errorf("unexpected positional argument error = %v", err)
	}
}

func TestRevertPreviewCommandIsReadOnly(t *testing.T) {
	repo, commitHash := newCLIRevertRepo(t)
	filePath := filepath.Join(repo, "story.txt")
	fileBefore, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(repo, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	headBefore := cliRevertGit(t, repo, "rev-parse", "HEAD")
	statusBefore := cliRevertGit(t, repo, "status", "--porcelain")

	var stdout, stderr bytes.Buffer
	if err := run([]string{"revert", "preview", "--path", repo, "--commit", commitHash}, &stdout, &stderr); err != nil {
		t.Fatalf("revert preview failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	for _, expected := range []string{commitHash, "分支：main", "目标更新", "story.txt", "diff --git", "-after", "+before"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("preview omitted %q: %s", expected, stdout.String())
		}
	}
	if got := cliRevertGit(t, repo, "rev-parse", "HEAD"); got != headBefore {
		t.Errorf("preview changed HEAD: before %q, after %q", headBefore, got)
	}
	if got := cliRevertGit(t, repo, "status", "--porcelain"); got != statusBefore {
		t.Errorf("preview changed worktree status: before %q, after %q", statusBefore, got)
	}
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexAfter, indexBefore) {
		t.Error("preview changed the Git index")
	}
	fileAfter, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fileAfter, fileBefore) {
		t.Errorf("preview changed file contents: before %q, after %q", fileBefore, fileAfter)
	}
}

func TestRevertApplyRequiresExplicitConfirmation(t *testing.T) {
	repo, commitHash := newCLIRevertRepo(t)
	headBefore := cliRevertGit(t, repo, "rev-parse", "HEAD")

	var stdout, stderr bytes.Buffer
	err := revertApplyWithInput([]string{"--root", repo, "--commit", commitHash}, &stdout, &stderr, strings.NewReader("y\n"))
	if err == nil || !strings.Contains(err.Error(), "请显式使用 --yes") {
		t.Fatalf("non-interactive apply error = %v, want explicit --yes requirement", err)
	}
	if !strings.Contains(stdout.String(), "撤销补丁：") {
		t.Errorf("apply did not show the preview before requiring confirmation: %s", stdout.String())
	}
	if got := cliRevertGit(t, repo, "rev-parse", "HEAD"); got != headBefore {
		t.Errorf("unconfirmed apply changed HEAD: before %q, after %q", headBefore, got)
	}
	if got, err := os.ReadFile(filepath.Join(repo, "story.txt")); err != nil || string(got) != "after\n" {
		t.Errorf("unconfirmed apply changed worktree: contents=%q error=%v", got, err)
	}
}

func TestRevertApplyYesRevertsCommit(t *testing.T) {
	repo, commitHash := newCLIRevertRepo(t)
	var stdout, stderr bytes.Buffer
	if err := run([]string{"revert", "apply", "--root", repo, "--commit", commitHash, "--yes"}, &stdout, &stderr); err != nil {
		t.Fatalf("revert apply --yes failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "已成功撤销提交") {
		t.Fatalf("apply output omitted success: %s", stdout.String())
	}
	if got, err := os.ReadFile(filepath.Join(repo, "story.txt")); err != nil || string(got) != "before\n" {
		t.Errorf("apply did not revert file: contents=%q error=%v", got, err)
	}
	if got := cliRevertGit(t, repo, "log", "-1", "--format=%s"); got != "撤销提交："+commitHash[:12] {
		t.Errorf("apply created unexpected commit: %q", got)
	}
}

func TestRevertConflictCanBeContinuedOrAbortedByCLI(t *testing.T) {
	t.Run("continue", func(t *testing.T) {
		repo, commitHash := newCLIRevertConflictRepo(t)
		var stdout, stderr bytes.Buffer
		if err := run([]string{"revert", "apply", "--root", repo, "--commit", commitHash, "--yes"}, &stdout, &stderr); err == nil {
			t.Fatalf("conflicting apply unexpectedly succeeded; stdout=%s stderr=%s", stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "冲突文件：") || !strings.Contains(stdout.String(), `"story.txt"`) {
			t.Fatalf("apply did not report conflicting file: %s", stdout.String())
		}

		stdout.Reset()
		if err := run([]string{"revert", "status", "--root", repo}, &stdout, &stderr); err != nil {
			t.Fatalf("revert status failed: %v", err)
		}
		if !strings.Contains(stdout.String(), "未完成操作：revert") || !strings.Contains(stdout.String(), `"story.txt"`) {
			t.Fatalf("status did not report conflict state: %s", stdout.String())
		}

		if err := os.WriteFile(filepath.Join(repo, "story.txt"), []byte("resolved\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cliRevertGit(t, repo, "add", "story.txt")
		stdout.Reset()
		if err := run([]string{"revert", "continue", "--root", repo}, &stdout, &stderr); err != nil {
			t.Fatalf("revert continue failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "已继续并完成撤销提交") {
			t.Fatalf("continue output omitted success: %s", stdout.String())
		}
		if got := cliRevertGit(t, repo, "status", "--porcelain"); got != "" {
			t.Errorf("worktree not clean after continue: %s", got)
		}
		if got, err := os.ReadFile(filepath.Join(repo, "story.txt")); err != nil || string(got) != "resolved\n" {
			t.Errorf("continue lost conflict resolution: contents=%q error=%v", got, err)
		}
	})

	t.Run("abort", func(t *testing.T) {
		repo, commitHash := newCLIRevertConflictRepo(t)
		var stdout, stderr bytes.Buffer
		if err := run([]string{"revert", "apply", "--root", repo, "--commit", commitHash, "--yes"}, &stdout, &stderr); err == nil {
			t.Fatalf("conflicting apply unexpectedly succeeded; stdout=%s stderr=%s", stdout.String(), stderr.String())
		}
		stdout.Reset()
		if err := run([]string{"revert", "abort", "--root", repo}, &stdout, &stderr); err != nil {
			t.Fatalf("revert abort failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "已放弃本次 revert") {
			t.Fatalf("abort output omitted success: %s", stdout.String())
		}
		if got := cliRevertGit(t, repo, "status", "--porcelain"); got != "" {
			t.Errorf("worktree not clean after abort: %s", got)
		}
		if got, err := os.ReadFile(filepath.Join(repo, "story.txt")); err != nil || string(got) != "later\n" {
			t.Errorf("abort did not restore pre-operation contents: contents=%q error=%v", got, err)
		}
	})
}

func newCLIRevertRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	cliRevertGit(t, repo, "init", "--quiet", "--initial-branch=main")
	cliRevertGit(t, repo, "config", "user.name", "Branchdock Test")
	cliRevertGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "story.txt"), []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliRevertGit(t, repo, "add", "story.txt")
	cliRevertGit(t, repo, "commit", "--quiet", "-m", "基础提交")
	if err := os.WriteFile(filepath.Join(repo, "story.txt"), []byte("after\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliRevertGit(t, repo, "add", "story.txt")
	cliRevertGit(t, repo, "commit", "--quiet", "-m", "目标更新")
	commitHash := cliRevertGit(t, repo, "rev-parse", "HEAD")
	return repo, commitHash
}

func newCLIRevertConflictRepo(t *testing.T) (string, string) {
	t.Helper()
	repo, commitHash := newCLIRevertRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "story.txt"), []byte("later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliRevertGit(t, repo, "add", "story.txt")
	cliRevertGit(t, repo, "commit", "--quiet", "-m", "后续更新")
	return repo, commitHash
}

func cliRevertGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = repo
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}
