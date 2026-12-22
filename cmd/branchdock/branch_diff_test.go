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
	gitForBranchDiffTest(t, repo, "remote", "add", "origin", "https://github.com/example/project.git")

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
	if strings.Contains(stdout.String(), "Compare 链接") {
		t.Errorf("Compare status contaminated Markdown stdout: %s", stdout.String())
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

func TestBranchDiffCompareLink(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		remote   string
		flags    []string
		expected string
		wantURL  bool
	}{
		{
			name:     "normalized branches",
			remote:   "git@github.com:example/project.git",
			flags:    []string{"--base", "refs/heads/main", "--target", "refs/heads/feature/compare"},
			expected: "GitHub Compare 链接：https://github.com/example/project/compare/main...feature%2Fcompare",
			wantURL:  true,
		},
		{
			name:     "no remote",
			flags:    []string{"--base", "main", "--target", "feature/compare"},
			expected: "仓库未配置远程仓库，无法生成 GitHub Compare 链接",
		},
		{
			name:     "non GitHub remote",
			remote:   "https://gitlab.com/example/project.git",
			flags:    []string{"--base", "main", "--target", "feature/compare"},
			expected: "当前远程仓库不是 GitHub，无法生成 Compare 链接",
		},
		{
			name:     "exact endpoints",
			remote:   "https://github.com/example/project.git",
			flags:    []string{"--base-ref", "HEAD", "--target-ref", "feature/compare"},
			expected: "精确端点比较暂不支持 GitHub Compare 链接。",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			repo := newBranchDiffRepo(t)
			gitForBranchDiffTest(t, repo, "checkout", "-b", "feature/compare")
			if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("feature line\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitForBranchDiffTest(t, repo, "add", "feature.txt")
			gitForBranchDiffTest(t, repo, "commit", "--quiet", "-m", "功能分支改动")
			gitForBranchDiffTest(t, repo, "checkout", "main")
			if testCase.remote != "" {
				gitForBranchDiffTest(t, repo, "remote", "add", "origin", testCase.remote)
			}

			args := append([]string{"--repo", repo}, testCase.flags...)
			var stdout, stderr bytes.Buffer
			if err := branchDiff(args, &stdout, &stderr); err != nil || stderr.Len() != 0 {
				t.Fatalf("branch-diff failed: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
			}
			if !strings.Contains(stdout.String(), testCase.expected) || !strings.Contains(stdout.String(), "feature.txt") {
				t.Errorf("branch-diff omitted the Compare result or local diff: %s", stdout.String())
			}
			if strings.Contains(stdout.String(), "https://github.com/") != testCase.wantURL {
				t.Errorf("Compare URL presence = %t, want %t: %s", strings.Contains(stdout.String(), "https://github.com/"), testCase.wantURL, stdout.String())
			}
		})
	}
}

func TestBranchDiffTypeFilterFiltersRowsAndPatch(t *testing.T) {
	repo := newBranchDiffRepo(t)
	gitForBranchDiffTest(t, repo, "checkout", "-b", "feature")
	changedFiles := map[string]string{
		"feature.go":    "package feature\n",
		"settings.yaml": "enabled: true\n",
		"guide.md":      "Feature guide\n",
		"asset.blob":    "opaque content\n",
	}
	for path, content := range changedFiles {
		if err := os.WriteFile(filepath.Join(repo, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		gitForBranchDiffTest(t, repo, "add", path)
	}
	gitForBranchDiffTest(t, repo, "commit", "--quiet", "-m", "增加不同类型文件")
	gitForBranchDiffTest(t, repo, "checkout", "main")

	var stdout, stderr bytes.Buffer
	if err := branchDiff([]string{"--repo", repo, "--base", "main", "--target", "feature", "--type", "code"}, &stdout, &stderr); err != nil {
		t.Fatalf("filtered terminal branch diff failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	terminal := stdout.String()
	if !strings.Contains(terminal, "文件变化：4 个，+4 / -0") || !strings.Contains(terminal, "feature.go") {
		t.Errorf("filtered terminal output lost summary totals or matching file: %s", terminal)
	}
	for _, path := range []string{"settings.yaml", "guide.md", "asset.blob"} {
		if strings.Contains(terminal, path) {
			t.Errorf("filtered terminal output unexpectedly included %q: %s", path, terminal)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if err := branchDiff([]string{"--repo", repo, "--base", "main", "--target", "feature", "--type", "代码", "--format", "markdown"}, &stdout, &stderr); err != nil {
		t.Fatalf("filtered Markdown branch diff failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	markdown := stdout.String()
	fileSectionStart := strings.Index(markdown, "## 文件状态与行数")
	patchSectionStart := strings.Index(markdown, "## 文件级差异")
	if fileSectionStart < 0 || patchSectionStart < fileSectionStart {
		t.Fatalf("Markdown report omitted file sections: %s", markdown)
	}
	fileSection := markdown[fileSectionStart:patchSectionStart]
	if !strings.Contains(fileSection, "feature.go") || strings.Contains(fileSection, "settings.yaml") || strings.Contains(fileSection, "guide.md") || strings.Contains(fileSection, "asset.blob") {
		t.Errorf("Markdown file table did not filter only nonmatching rows: %s", fileSection)
	}
	patchSection := markdown[patchSectionStart:]
	if !strings.Contains(markdown, "- 文件数：4；新增 4 行，删除 0 行") || !strings.Contains(patchSection, "diff --git a/feature.go b/feature.go") {
		t.Errorf("Markdown filter changed summary totals or omitted the matching patch: %s", markdown)
	}
	for _, path := range []string{"settings.yaml", "guide.md", "asset.blob"} {
		if strings.Contains(patchSection, path) {
			t.Errorf("filtered Markdown patch unexpectedly included %q: %s", path, patchSection)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if err := branchDiff([]string{"--repo", repo, "--base", "main", "--target", "feature", "--type", "all"}, &stdout, &stderr); err != nil {
		t.Fatalf("explicitly clearing type filter failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	for path := range changedFiles {
		if !strings.Contains(stdout.String(), path) {
			t.Errorf("--type all omitted %q: %s", path, stdout.String())
		}
	}

	err := branchDiff([]string{"--repo", repo, "--base", "main", "--target", "feature", "--type", "unknown"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "不支持的文件类型") {
		t.Errorf("unsupported type did not produce a Chinese validation error: %v", err)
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
	for _, expected := range []string{"--root", "--repo", "--base", "--target", "--compare", "--type", "--file", "--format", "--output", "--report", "--patch", "摘要"} {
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
