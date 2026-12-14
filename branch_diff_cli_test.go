package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBranchDiffCLIPrintsSummaryAndExportsPatch(t *testing.T) {
	repo := newBranchDiffCLIRepo(t)
	branchDiffCLIGit(t, repo, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("feature base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("first\nsecond\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchDiffCLIGit(t, repo, "add", "base.txt", "feature.txt")
	branchDiffCLIGit(t, repo, "commit", "--quiet", "-m", "功能分支改动")
	branchDiffCLIGit(t, repo, "checkout", "main")
	branchDiffCLIGit(t, repo, "commit", "--quiet", "--allow-empty", "-m", "基准分支独有提交")
	stateBefore := branchDiffCLIState(t, repo)

	status, stdout, stderr := runBranchDiffCLIForTest(t, "branch-diff", "--root", repo, "--base", "main", "--target", "feature")
	if status != 0 {
		t.Fatalf("branch-diff summary failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"比较范围：main...feature", "合并基点：", "提交数：1", "基准侧独有提交：1，目标侧独有提交：1", "基准分支独有提交", "功能分支改动", "文件变化：2 个，+3 / -1", "base.txt", "feature.txt", "冲突状态：无冲突", "未导出完整补丁", "--patch"} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("summary omitted %q: %s", expected, stdout)
		}
	}
	if strings.Contains(stdout, "diff --git") {
		t.Fatalf("summary unexpectedly printed the full patch: %s", stdout)
	}

	patchPath := filepath.Join(t.TempDir(), "nested", "exports", "feature.patch")
	status, stdout, stderr = runBranchDiffCLIForTest(t, "branch-diff", "--root", repo, "--base", "main", "--target", "feature", "--patch", patchPath)
	if status != 0 {
		t.Fatalf("branch-diff patch export failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	patch, err := os.ReadFile(patchPath)
	if err != nil {
		t.Fatalf("read exported patch: %v", err)
	}
	if !strings.Contains(string(patch), "diff --git a/base.txt b/base.txt") || !strings.Contains(string(patch), "diff --git a/feature.txt b/feature.txt") {
		t.Errorf("exported patch omitted changed files: %s", patch)
	}
	if !strings.Contains(stdout, "补丁已导出："+patchPath) {
		t.Errorf("patch export was not reported: %s", stdout)
	}
	if got := branchDiffCLIState(t, repo); got != stateBefore {
		t.Errorf("branch-diff changed repository state:\nbefore: %q\nafter:  %q", stateBefore, got)
	}
}

func TestBranchDiffCLISelectsLiteralFilePatchesAndExportsMarkdown(t *testing.T) {
	repo := newBranchDiffCLIRepo(t)
	branchDiffCLIGit(t, repo, "checkout", "-b", "feature")
	files := map[string]string{
		"with spaces.txt":     "space sentinel\n",
		":(glob)feature*.txt": "literal sentinel\n",
		"feature-match.txt":   "glob sentinel\n",
	}
	for path, content := range files {
		if err := os.WriteFile(filepath.Join(repo, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	branchDiffCLIGit(t, repo, "add", "--all")
	branchDiffCLIGit(t, repo, "commit", "--quiet", "-m", "feature patch commit")
	branchDiffCLIGit(t, repo, "checkout", "main")
	stateBefore := branchDiffCLIState(t, repo)
	reportPath := filepath.Join(t.TempDir(), "nested", "branch-diff.md")

	status, stdout, stderr := runBranchDiffCLIForTest(t,
		"branch-diff", "--root", repo, "--base", "main", "--target", "feature",
		"--file", "with spaces.txt", "--file", ":(glob)feature*.txt", "--report", reportPath,
	)
	if status != 0 {
		t.Fatalf("branch-diff file/report export failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"文件补丁：with spaces.txt", "文件补丁：:(glob)feature*.txt", "space sentinel", "literal sentinel", "Markdown 报告已导出：" + reportPath} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("file/report output omitted %q: %s", expected, stdout)
		}
	}
	if strings.Contains(stdout, "glob sentinel") {
		t.Errorf("literal pathspec selected another path: %s", stdout)
	}
	if count := strings.Count(stdout, "diff --git"); count != 2 {
		t.Errorf("selected file patches should contain two diffs, got %d: %s", count, stdout)
	}
	report, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("read Markdown report: %v", err)
	}
	for _, expected := range []string{"# 分支差异报告", "feature patch commit", "with spaces.txt", "literal sentinel", "glob sentinel"} {
		if !strings.Contains(string(report), expected) {
			t.Errorf("Markdown report omitted %q: %s", expected, report)
		}
	}
	if got := branchDiffCLIState(t, repo); got != stateBefore {
		t.Errorf("branch-diff changed repository state:\nbefore: %q\nafter:  %q", stateBefore, got)
	}

	status, stdout, stderr = runBranchDiffCLIForTest(t,
		"branch-diff", "--root", repo, "--base", "main", "--target", "feature", "--file", "not-changed.txt",
	)
	if status == 0 || !strings.Contains(stderr, "不属于此次分支差异") {
		t.Errorf("unknown --file was not rejected: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
}

func TestBranchDiffCLIReportsEmptyAndConflictedComparisons(t *testing.T) {
	repo := newBranchDiffCLIRepo(t)
	status, stdout, stderr := runBranchDiffCLIForTest(t, "branch-diff", "--root", repo, "--base", "main", "--target", "main")
	if status != 0 || !strings.Contains(stdout, "两个分支之间没有差异") {
		t.Fatalf("empty comparison was not reported: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}

	branchDiffCLIGit(t, repo, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("feature version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchDiffCLIGit(t, repo, "add", "base.txt")
	branchDiffCLIGit(t, repo, "commit", "--quiet", "-m", "功能分支修改")
	branchDiffCLIGit(t, repo, "checkout", "main")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("main version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchDiffCLIGit(t, repo, "add", "base.txt")
	branchDiffCLIGit(t, repo, "commit", "--quiet", "-m", "基准分支修改")

	status, stdout, stderr = runBranchDiffCLIForTest(t, "branch-diff", "--root", repo, "--base", "main", "--target", "feature")
	if status != 0 {
		t.Fatalf("conflicted comparison failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	if !strings.Contains(stdout, "冲突状态：存在冲突") || !strings.Contains(stdout, "base.txt") {
		t.Errorf("conflict summary omitted the conflict path: %s", stdout)
	}
}

func TestBranchDiffCLIValidatesFlagsAndHelp(t *testing.T) {
	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--root", ".", "--target", "main"}, expected: "请通过 --base 指定基准分支"},
		{args: []string{"--root", ".", "--base", "main"}, expected: "请通过 --target 指定目标分支"},
		{args: []string{"--root", ".", "--base", "main", "--target", "main", "extra"}, expected: "branch-diff 不接受位置参数"},
	} {
		status, _, stderr := runBranchDiffCLIForTest(t, append([]string{"branch-diff"}, testCase.args...)...)
		if status == 0 || !strings.Contains(stderr, testCase.expected) {
			t.Errorf("invalid options did not produce %q: status=%d stderr=%s", testCase.expected, status, stderr)
		}
	}

	status, stdout, stderr := runBranchDiffCLIForTest(t, "branch-diff", "--help")
	if status != 0 {
		t.Fatalf("branch-diff help failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"--root", "--base", "--target", "--file", "--report", "--patch", "默认显示摘要"} {
		if !strings.Contains(stdout+stderr, expected) {
			t.Errorf("help omitted %q: stdout=%s stderr=%s", expected, stdout, stderr)
		}
	}
}

func branchDiffCLIState(t *testing.T, repo string) string {
	t.Helper()
	return strings.Join([]string{
		branchDiffCLIGit(t, repo, "status", "--porcelain=v2", "--branch"),
		branchDiffCLIGit(t, repo, "show-ref", "--heads"),
		branchDiffCLIGit(t, repo, "diff", "--cached", "--binary"),
	}, "\n")
}

func newBranchDiffCLIRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	branchDiffCLIGit(t, repo, "init", "--quiet", "--initial-branch=main")
	branchDiffCLIGit(t, repo, "config", "user.name", "Branchdock Test")
	branchDiffCLIGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchDiffCLIGit(t, repo, "add", "base.txt")
	branchDiffCLIGit(t, repo, "commit", "--quiet", "-m", "初始提交")
	return repo
}

func branchDiffCLIGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

func runBranchDiffCLIForTest(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	originalStdout, originalStderr := os.Stdout, os.Stderr
	stdoutFile, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	stderrFile, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = stdoutFile, stderrFile
	status := run(args)
	os.Stdout, os.Stderr = originalStdout, originalStderr
	stdout, err := readBranchDiffCLIOutput(stdoutFile)
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := readBranchDiffCLIOutput(stderrFile)
	if err != nil {
		t.Fatal(err)
	}
	return status, stdout, stderr
}

func readBranchDiffCLIOutput(file *os.File) (string, error) {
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
