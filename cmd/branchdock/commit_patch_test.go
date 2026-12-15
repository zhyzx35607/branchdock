package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/git"
)

func TestCommitPatchCommandExportsExactPatchWithoutChangingRepository(t *testing.T) {
	repo, commit := newCommitPatchRepo(t)
	patchResult, err := git.ExportCommitPatch(repo, commit)
	if err != nil {
		t.Fatalf("ExportCommitPatch failed: %v", err)
	}

	statusBefore := commitPatchGit(t, repo, "status", "--porcelain")
	indexBefore := commitPatchGit(t, repo, "write-tree")
	headBefore := commitPatchGit(t, repo, "rev-parse", "HEAD")
	outputPath := filepath.Join(filepath.Dir(repo), "nested output", "change.patch")
	var stdout, stderr bytes.Buffer
	err = run([]string{"commit-patch", "--root", repo, "--commit", commit, "--output", outputPath}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("commit-patch failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	patch, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read exported patch: %v", err)
	}
	if !bytes.Equal(patch, patchResult.Patch) {
		t.Errorf("exported patch differs from API patch\nexported: %q\nexpected: %q", patch, patchResult.Patch)
	}
	if !strings.Contains(string(patch), "diff --git a/source file.txt b/source file.txt") || !strings.Contains(string(patch), "+第二版") {
		t.Errorf("exported patch omitted expected change: %s", patch)
	}
	if !strings.Contains(stdout.String(), "提交补丁已导出："+outputPath) || !strings.Contains(stdout.String(), patchResult.Hash) || !strings.Contains(stdout.String(), patchResult.Subject) {
		t.Errorf("success output omitted commit details: %s", stdout.String())
	}
	if strings.Contains(stdout.String(), "diff --git") {
		t.Errorf("patch content unexpectedly printed to stdout: %s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("successful export wrote to stderr: %s", stderr.String())
	}
	if statusAfter := commitPatchGit(t, repo, "status", "--porcelain"); statusAfter != statusBefore {
		t.Errorf("repository status changed: before=%q after=%q", statusBefore, statusAfter)
	}
	if indexAfter := commitPatchGit(t, repo, "write-tree"); indexAfter != indexBefore {
		t.Errorf("repository index changed: before=%q after=%q", indexBefore, indexAfter)
	}
	if headAfter := commitPatchGit(t, repo, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Errorf("repository HEAD changed: before=%q after=%q", headBefore, headAfter)
	}
}

func TestCommitPatchCommandHelpAndValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"commit-patch", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("commit-patch help failed: %v", err)
	}
	for _, expected := range []string{"--root", "--commit", "--output", "必填", "不会切换分支"} {
		if !strings.Contains(stdout.String()+stderr.String(), expected) {
			t.Errorf("commit-patch help omitted %q: stdout=%s stderr=%s", expected, stdout.String(), stderr.String())
		}
	}
	stdout.Reset()
	if err := run([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("top-level help failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "branchdock commit-patch --root DIR --commit HASH --output FILE") {
		t.Errorf("top-level help omitted commit-patch command: %s", stdout.String())
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--root", ".", "--commit", "abc123"}, expected: "请通过 --output 指定补丁文件"},
		{args: []string{"--root", ".", "--output", "out.patch"}, expected: "请通过 --commit 指定提交哈希"},
		{args: []string{"--root", ".", "--commit", "abc123", "--output", "out.patch", "extra"}, expected: "commit-patch 不接受位置参数"},
		{args: []string{"--root", ".", "--commit", "abc123", "--output", "  "}, expected: "请通过 --output 指定补丁文件"},
	} {
		stdout.Reset()
		stderr.Reset()
		err := run(append([]string{"commit-patch"}, testCase.args...), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), testCase.expected) {
			t.Errorf("invalid options did not produce %q: err=%v stdout=%s stderr=%s", testCase.expected, err, stdout.String(), stderr.String())
		}
	}
}

func TestCommitPatchCommandRejectsMergeCommit(t *testing.T) {
	repo := newCommitPatchBaseRepo(t)
	commitPatchGit(t, repo, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitPatchGit(t, repo, "add", "feature.txt")
	commitPatchGit(t, repo, "commit", "--quiet", "-m", "功能提交")
	commitPatchGit(t, repo, "checkout", "main")
	if err := os.WriteFile(filepath.Join(repo, "main.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitPatchGit(t, repo, "add", "main.txt")
	commitPatchGit(t, repo, "commit", "--quiet", "-m", "主线提交")
	commitPatchGit(t, repo, "merge", "--quiet", "--no-ff", "feature", "-m", "合并提交")
	mergeCommit := strings.TrimSpace(commitPatchGit(t, repo, "rev-parse", "HEAD"))
	outputPath := filepath.Join(t.TempDir(), "merge.patch")

	var stdout, stderr bytes.Buffer
	err := run([]string{"commit-patch", "--root", repo, "--commit", mergeCommit, "--output", outputPath}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "导出提交补丁失败") {
		t.Fatalf("merge commit was not rejected: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(outputPath); !os.IsNotExist(err) {
		t.Errorf("merge rejection unexpectedly created output file: stat err=%v", err)
	}
}

func newCommitPatchRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := newCommitPatchBaseRepo(t)
	path := filepath.Join(repo, "source file.txt")
	if err := os.WriteFile(path, []byte("第二版\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitPatchGit(t, repo, "add", "source file.txt")
	commitPatchGit(t, repo, "commit", "--quiet", "-m", "第二次修改")
	commit := strings.TrimSpace(commitPatchGit(t, repo, "rev-parse", "HEAD"))
	return repo, commit
}

func newCommitPatchBaseRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	commitPatchGit(t, repo, "init", "--quiet", "--initial-branch=main")
	commitPatchGit(t, repo, "config", "user.name", "Branchdock Test")
	commitPatchGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "source file.txt"), []byte("第一版\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitPatchGit(t, repo, "add", "source file.txt")
	commitPatchGit(t, repo, "commit", "--quiet", "-m", "初始提交")
	return repo
}

func commitPatchGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
