package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoverCLIListsPreviewsAndCreatesUnreferencedCommit(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	recoveryTestGit(t, repo, "init", "--quiet", "--initial-branch=main")
	recoveryTestGit(t, repo, "config", "user.name", "Branchdock Test")
	recoveryTestGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	recoveryTestGit(t, repo, "add", "base.txt")
	recoveryTestGit(t, repo, "commit", "--quiet", "-m", "初始提交")
	if err := os.WriteFile(filepath.Join(repo, "recovered.txt"), []byte("recover me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	recoveryTestGit(t, repo, "add", "recovered.txt")
	recoveryTestGit(t, repo, "commit", "--quiet", "-m", "待找回的重要改动")
	hash := strings.TrimSpace(recoveryTestGit(t, repo, "rev-parse", "HEAD"))
	recoveryTestGit(t, repo, "reset", "--hard", "HEAD^")
	recoveryTestGit(t, repo, "gc", "--prune=never")

	status, stdout, stderr := runRecoveryCLIForTest(t, "recover", "list", "--path", repo)
	if status != 0 {
		t.Fatalf("recover list failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{hash[:12], "待找回的重要改动", "reflog 来源", "记录选择器，不保证是已删除分支的原名"} {
		if !strings.Contains(stdout, expected) {
			t.Fatalf("recover list omitted %q: %s", expected, stdout)
		}
	}
	status, stdout, stderr = runRecoveryCLIForTest(t, "recover", "preview", "--path", repo, "--commit", hash)
	if status != 0 {
		t.Fatalf("recover preview failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"待找回的重要改动", "recovered.txt", "recover me", "来源限制：此处按提交编号读取，不能据此确认该提交原属哪个分支。"} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("recover preview omitted %q: %s", expected, stdout)
		}
	}

	status, stdout, stderr = runRecoveryCLIForTest(t, "recover", "create", "--path", repo, "--commit", hash, "--branch", "recover/lost")
	if status == 0 {
		t.Fatalf("non-interactive recovery without --yes unexpectedly succeeded: %s", stdout)
	}
	if !strings.Contains(stderr, "非交互环境请显式使用 --yes") {
		t.Errorf("missing safe non-interactive confirmation error: %s", stderr)
	}
	for _, expected := range []string{"目标分支（新建）：recover/lost", "不会恢复或确认原分支名称"} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("recover create omitted %q: %s", expected, stdout)
		}
	}
	if exists := recoveryBranchExists(t, repo, "recover/lost"); exists {
		t.Fatal("recovery branch was created without confirmation")
	}

	status, stdout, stderr = runRecoveryCLIForTest(t, "recover", "create", "--path", repo, "--commit", hash, "--branch", "recover/lost", "--yes")
	if status != 0 {
		t.Fatalf("confirmed recovery failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	if !strings.Contains(stdout, "已创建找回分支 recover/lost") {
		t.Fatalf("recovery success output missing branch: %s", stdout)
	}
	if got := strings.TrimSpace(recoveryTestGit(t, repo, "rev-parse", "refs/heads/recover/lost")); got != hash {
		t.Fatalf("recovery branch points to %q, want %q", got, hash)
	}

	status, stdout, stderr = runRecoveryCLIForTest(t, "recover", "create", "--path", repo, "--commit", hash, "--branch", "recover/lost", "--yes")
	if status == 0 {
		t.Fatalf("duplicate branch recovery unexpectedly succeeded: %s", stdout)
	}
	if !strings.Contains(stderr, "不会覆盖已有分支") {
		t.Fatalf("duplicate branch error did not say it will not be overwritten: %s", stderr)
	}
	if got := strings.TrimSpace(recoveryTestGit(t, repo, "rev-parse", "refs/heads/recover/lost")); got != hash {
		t.Fatalf("duplicate recovery changed existing branch to %q, want %q", got, hash)
	}
}

func TestRecoverCLIExplainsWhyNoCommitCanBeRecovered(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "empty repository")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	recoveryTestGit(t, repo, "init", "--quiet", "--initial-branch=main")

	status, stdout, stderr := runRecoveryCLIForTest(t, "recover", "list", "--path", repo)
	if status != 0 {
		t.Fatalf("recover list failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"没有可找回的提交", "当前仍保留的本地 reflog 记录", "对象已被 Git 清理后无法恢复"} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("empty recover list omitted %q: %s", expected, stdout)
		}
	}
}

func runRecoveryCLIForTest(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	originalStdin, originalStdout, originalStderr := os.Stdin, os.Stdout, os.Stderr
	stdoutFile, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	stderrFile, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	stdin, stdinWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := stdinWriter.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stdin, os.Stdout, os.Stderr = stdin, stdoutFile, stderrFile
	status := run(args)
	os.Stdin, os.Stdout, os.Stderr = originalStdin, originalStdout, originalStderr
	_ = stdin.Close()

	stdout, err := readRecoveryCLIOutput(stdoutFile)
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := readRecoveryCLIOutput(stderrFile)
	if err != nil {
		t.Fatal(err)
	}
	return status, stdout, stderr
}

func readRecoveryCLIOutput(file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return string(content), nil
}

func recoveryTestGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

func recoveryBranchExists(t *testing.T, repo, branch string) bool {
	t.Helper()
	command := exec.Command("git", "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	command.Dir = repo
	if err := command.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return false
		}
		t.Fatalf("checking recovery branch failed: %v", err)
	}
	return true
}
