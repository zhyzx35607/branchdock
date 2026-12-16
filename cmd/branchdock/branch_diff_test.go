package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBranchDiffMarkdownFormatAliasesAndOutputValidation(t *testing.T) {
	repo := newBranchDiffRepo(t)
	gitForBranchDiffTest(t, repo, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("feature line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitForBranchDiffTest(t, repo, "add", "feature.txt")
	gitForBranchDiffTest(t, repo, "commit", "--quiet", "-m", "功能：新增测试文件")
	gitForBranchDiffTest(t, repo, "checkout", "main")

	var stdout, stderr bytes.Buffer
	err := branchDiff([]string{"--repo", repo, "--base", "main", "--compare", "feature", "--format", "markdown"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("Markdown stdout failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.HasPrefix(stdout.String(), "# 分支差异报告") || !strings.Contains(stdout.String(), "功能：新增测试文件") || !strings.Contains(stdout.String(), "- 比较范围：") {
		t.Errorf("Markdown format did not produce a Markdown document: %s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("Markdown stdout unexpectedly wrote to stderr: %s", stderr.String())
	}

	patchPath := filepath.Join(t.TempDir(), "nested", "feature.patch")
	stdout.Reset()
	stderr.Reset()
	err = branchDiff([]string{"--repo", repo, "--base", "main", "--compare", "feature", "--format", "markdown", "--patch", patchPath}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("Markdown stdout with patch export failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.HasPrefix(stdout.String(), "# 分支差异报告") || strings.Contains(stdout.String(), "补丁已导出：") || !strings.Contains(stderr.String(), "补丁已导出："+patchPath) {
		t.Errorf("patch export contaminated Markdown stdout: stdout=%s stderr=%s", stdout.String(), stderr.String())
	}
	patch, err := os.ReadFile(patchPath)
	if err != nil {
		t.Fatalf("read patch export: %v", err)
	}
	if !strings.Contains(string(patch), "diff --git a/feature.txt b/feature.txt") {
		t.Errorf("patch export omitted the changed file: %s", patch)
	}

	for _, formatArgs := range [][]string{nil, {"--format", "markdown"}} {
		outputPath := filepath.Join(t.TempDir(), "nested", "report.md")
		args := append([]string{"--repo", repo, "--base", "main", "--compare", "feature", "--output", outputPath}, formatArgs...)
		stdout.Reset()
		stderr.Reset()
		err = branchDiff(args, &stdout, &stderr)
		if err != nil {
			t.Fatalf("Markdown file output failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "Markdown 报告已导出："+outputPath) || strings.Contains(stdout.String(), "# 分支差异报告") || strings.Contains(stdout.String(), "比较范围：") {
			t.Errorf("Markdown file output included unexpected terminal content: %s", stdout.String())
		}
		output, err := os.ReadFile(outputPath)
		if err != nil {
			t.Fatalf("read Markdown output: %v", err)
		}
		if !strings.HasPrefix(string(output), "# 分支差异报告") {
			t.Errorf("Markdown output file has unexpected content: %s", output)
		}
	}

	reportPath := filepath.Join(t.TempDir(), "legacy", "report.md")
	stdout.Reset()
	stderr.Reset()
	err = branchDiff([]string{"--root", repo, "--base", "main", "--target", "feature", "--report", reportPath}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("legacy report export failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "比较范围：main...feature") || !strings.Contains(stdout.String(), "Markdown 报告已导出："+reportPath) {
		t.Errorf("legacy report export omitted the terminal summary: %s", stdout.String())
	}
	report, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("read legacy Markdown report: %v", err)
	}
	if !strings.HasPrefix(string(report), "# 分支差异报告") || !strings.Contains(string(report), "功能：新增测试文件") {
		t.Errorf("legacy Markdown report has unexpected content: %s", report)
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--format", "json"}, expected: "不支持的输出格式"},
		{args: []string{"--output", "report.md", "--report", "legacy.md"}, expected: "不能同时使用 --output 和 --report"},
		{args: []string{"--output", "same.md", "--patch", "same.md"}, expected: "不能导出到同一路径"},
	} {
		args := append([]string{"--repo", repo, "--base", "main", "--compare", "feature"}, testCase.args...)
		stdout.Reset()
		stderr.Reset()
		err := branchDiff(args, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), testCase.expected) {
			t.Errorf("invalid output options did not produce %q: err=%v stdout=%s stderr=%s", testCase.expected, err, stdout.String(), stderr.String())
		}
	}
}

func TestBranchDiffCLIValidatesRequiredFlagsAndHelp(t *testing.T) {
	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--repo", ".", "--compare", "main"}, expected: "请通过 --base 指定基准分支"},
		{args: []string{"--repo", ".", "--base", "main"}, expected: "请通过 --target 或 --compare 指定目标分支"},
		{args: []string{"--repo", ".", "--base", "main", "--compare", "main", "extra"}, expected: "branch-diff 不接受位置参数"},
	} {
		var stdout, stderr bytes.Buffer
		err := run(append([]string{"branch-diff"}, testCase.args...), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), testCase.expected) {
			t.Errorf("invalid options did not produce %q: err=%v stdout=%s stderr=%s", testCase.expected, err, stdout.String(), stderr.String())
		}
	}

	var stdout, stderr bytes.Buffer
	if err := run([]string{"branch-diff", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("branch-diff help failed: %v", err)
	}
	for _, expected := range []string{"--root", "--repo", "--base", "--target", "--compare", "--file", "--format", "--output", "--report", "--patch", "摘要"} {
		if !strings.Contains(stdout.String()+stderr.String(), expected) {
			t.Errorf("help omitted %q: stdout=%s stderr=%s", expected, stdout.String(), stderr.String())
		}
	}
}

func newBranchDiffRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForBranchDiffTest(t, repo, "init", "--quiet", "--initial-branch=main")
	gitForBranchDiffTest(t, repo, "config", "user.name", "Branchdock Test")
	gitForBranchDiffTest(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitForBranchDiffTest(t, repo, "add", "base.txt")
	gitForBranchDiffTest(t, repo, "commit", "--quiet", "-m", "初始化测试仓库")
	return repo
}

func gitForBranchDiffTest(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
