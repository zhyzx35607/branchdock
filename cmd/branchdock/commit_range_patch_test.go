package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitRangePatchCommandWritesNestedOutput(t *testing.T) {
	repo := newBranchCommitRangeRepo(t)
	outputPath := filepath.Join(t.TempDir(), "nested", "range.patch")

	var stdout, stderr bytes.Buffer
	err := run([]string{
		"commit-range-patch", "--repo", repo,
		"--range", "base..target",
		"--output", outputPath,
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("commit-range-patch failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	patch, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read exported patch: %v", err)
	}
	if len(patch) == 0 {
		t.Fatal("exported patch is empty")
	}
	if !strings.Contains(string(patch), "target-one.txt") || !strings.Contains(string(patch), "target-two.txt") {
		t.Errorf("patch omitted target branch changes: %s", patch)
	}
	if !strings.Contains(stdout.String(), "提交范围补丁已导出："+outputPath) {
		t.Errorf("stdout omitted output path confirmation: %s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("command unexpectedly wrote to stderr: %s", stderr.String())
	}
}

func TestCommitRangePatchCommandRejectsUnsafeOutputPaths(t *testing.T) {
	repo := newBranchCommitRangeRepo(t)

	t.Run("inside repository", func(t *testing.T) {
		outputPath := filepath.Join(repo, "range.patch")
		var stdout, stderr bytes.Buffer
		err := run([]string{
			"commit-range-patch", "--repo", repo,
			"--range", "base..target",
			"--output", outputPath,
		}, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "Git 工作区之外") {
			t.Fatalf("workspace output error = %v, want rejection", err)
		}
		if _, err := os.Lstat(outputPath); !os.IsNotExist(err) {
			t.Errorf("workspace output exists after rejection: stat error = %v", err)
		}
	})

	t.Run("symlink into repository", func(t *testing.T) {
		linkPath := filepath.Join(t.TempDir(), "repository-link")
		if err := os.Symlink(repo, linkPath); err != nil {
			t.Fatal(err)
		}
		outputPath := filepath.Join(linkPath, "range.patch")
		var stdout, stderr bytes.Buffer
		err := run([]string{
			"commit-range-patch", "--repo", repo,
			"--range", "base..target",
			"--output", outputPath,
		}, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "Git 工作区之外") {
			t.Fatalf("symlinked workspace output error = %v, want rejection", err)
		}
		if _, err := os.Lstat(filepath.Join(repo, "range.patch")); !os.IsNotExist(err) {
			t.Errorf("symlinked workspace output exists after rejection: stat error = %v", err)
		}
	})

	t.Run("existing file", func(t *testing.T) {
		outputPath := filepath.Join(t.TempDir(), "range.patch")
		original := []byte("do not replace this file\n")
		if err := os.WriteFile(outputPath, original, 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		err := run([]string{
			"commit-range-patch", "--repo", repo,
			"--range", "base..target",
			"--output", outputPath,
		}, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "已存在") {
			t.Fatalf("existing output error = %v, want rejection", err)
		}
		contents, err := os.ReadFile(outputPath)
		if err != nil {
			t.Fatalf("read existing output after rejection: %v", err)
		}
		if string(contents) != string(original) {
			t.Errorf("existing output changed after rejection: got %q, want %q", contents, original)
		}
	})
}

func TestCommitRangePatchCommandHelpAndRequiredArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run([]string{"--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "commit-range-patch --repo DIR --range BASE..TARGET --output FILE") {
		t.Fatalf("top-level help omits commit-range-patch: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"commit-range-patch", "--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String()+stderr.String(), "BASE..TARGET") {
		t.Fatalf("command help omits range format: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--range", "base..target", "--output", "patch"}, expected: "请通过 --repo"},
		{args: []string{"--repo", ".", "--output", "patch"}, expected: "请通过 --range"},
		{args: []string{"--repo", ".", "--range", "base..target"}, expected: "请通过 --output"},
		{args: []string{"--repo", ".", "--range", "base...target", "--output", "patch"}, expected: "--range 格式无效"},
		{args: []string{"--repo", ".", "--range", "..target", "--output", "patch"}, expected: "--range 格式无效"},
		{args: []string{"--repo", ".", "--range", "base..", "--output", "patch"}, expected: "--range 格式无效"},
		{args: []string{"--repo", ".", "--range", "base..target", "--output", "patch", "extra"}, expected: "不接受位置参数"},
	} {
		stdout.Reset()
		stderr.Reset()
		err := run(append([]string{"commit-range-patch"}, testCase.args...), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), testCase.expected) {
			t.Errorf("arguments %v error = %v, want error containing %q", testCase.args, err, testCase.expected)
		}
	}
}
