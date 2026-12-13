package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBranchRenameCLIRequiresConfirmationAndRenamesWithYes(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	branchRenameTestGit(t, repo, "init", "--quiet", "--initial-branch=feature/old")
	branchRenameTestGit(t, repo, "config", "user.name", "Branchdock Test")
	branchRenameTestGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchRenameTestGit(t, repo, "add", "base.txt")
	branchRenameTestGit(t, repo, "commit", "--quiet", "-m", "initial")

	status, stdout, stderr := runBranchRenameForTest(t, "branch-rename", "--path", repo, "--branch", "feature/new")
	if status == 0 {
		t.Fatal("branch rename without --yes unexpectedly succeeded in a non-interactive test")
	}
	for _, expected := range []string{repo, "feature/old", "feature/new", "提交和文件不会更改"} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("rename preview does not contain %q: %s", expected, stdout)
		}
	}
	if !strings.Contains(stderr, "非交互环境请显式使用 --yes") {
		t.Errorf("missing safe non-interactive confirmation error: %s", stderr)
	}
	if got := strings.TrimSpace(branchRenameTestGit(t, repo, "branch", "--show-current")); got != "feature/old" {
		t.Fatalf("branch changed without confirmation: %q", got)
	}

	status, stdout, stderr = runBranchRenameForTest(t, "branch-rename", "--path", repo, "--branch", "feature/new", "--yes")
	if status != 0 {
		t.Fatalf("confirmed rename failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	if got := strings.TrimSpace(branchRenameTestGit(t, repo, "branch", "--show-current")); got != "feature/new" {
		t.Fatalf("current branch after confirmed rename = %q", got)
	}
}

func runBranchRenameForTest(t *testing.T, args ...string) (int, string, string) {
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
	stdin.Close()

	stdout, err := readBranchRenameOutput(stdoutFile)
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := readBranchRenameOutput(stderrFile)
	if err != nil {
		t.Fatal(err)
	}
	return status, stdout, stderr
}

func readBranchRenameOutput(file *os.File) (string, error) {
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

func branchRenameTestGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
