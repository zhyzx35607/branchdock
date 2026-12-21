package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkingTreePatchExportNetWritesFinalTrackedDiffAndReportsScope(t *testing.T) {
	repo := newWorkingTreePatchRepo(t)
	before := snapshotWorkingTreePatchRepo(t, repo)
	canonicalRoot, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(gitForWorkingTreePatchTest(t, repo, "rev-parse", "HEAD"))

	var stdout, stderr bytes.Buffer
	err = run([]string{"working-tree-patch", "export-net", "--root", repo}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("working-tree-patch export-net failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	patch := stdout.String()
	for _, expected := range []string{
		"diff --git a/staged only.txt b/staged only.txt",
		"+staged change",
		"diff --git a/unstaged only.txt b/unstaged only.txt",
		"+unstaged change",
		"diff --git a/both.txt b/both.txt",
		"+unstaged version",
	} {
		if !strings.Contains(patch, expected) {
			t.Errorf("net patch omitted %q: %s", expected, patch)
		}
	}
	if strings.Contains(patch, "+staged version") || strings.Contains(patch, "new untracked.txt") {
		t.Errorf("net patch included intermediate or untracked content: %s", patch)
	}
	if strings.Contains(patch, "工作区：") || strings.Contains(patch, "HEAD：") {
		t.Errorf("stdout patch was contaminated by metadata: %s", patch)
	}
	for _, expected := range []string{
		"工作区：" + canonicalRoot,
		"HEAD：" + head,
		"仅包含相对 HEAD 的已跟踪文件净改动",
		"未跟踪文件不包含在补丁中",
		"不区分暂存区与工作区层级",
		"new untracked.txt",
	} {
		if !strings.Contains(stderr.String(), expected) {
			t.Errorf("stderr omitted net patch metadata %q: %s", expected, stderr.String())
		}
	}
	assertWorkingTreePatchRepoUnchanged(t, repo, before)
}

func TestWorkingTreePatchExportNetWritesExternalFile(t *testing.T) {
	repo := newWorkingTreePatchRepo(t)
	outputPath := filepath.Join(t.TempDir(), "nested", "net.patch")

	var stdout, stderr bytes.Buffer
	err := run([]string{"working-tree-patch", "export-net", "--root", repo, "--output", outputPath}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("working-tree-patch export-net failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	patch, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read exported net patch: %v", err)
	}
	if len(patch) == 0 || !strings.Contains(string(patch), "+unstaged version") {
		t.Errorf("output omitted final tracked worktree contents: %s", patch)
	}
	if strings.Contains(string(patch), "new untracked.txt") {
		t.Errorf("output included an untracked file: %s", patch)
	}
	if !strings.Contains(stdout.String(), "净补丁已导出："+outputPath) || strings.Contains(stdout.String(), "diff --git") {
		t.Errorf("stdout omitted confirmation or included patch contents: %s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("file export unexpectedly wrote to stderr: %s", stderr.String())
	}
}

func TestWorkingTreePatchExportNetEmptyDoesNotCreateOutput(t *testing.T) {
	repo := newWorkingTreePatchRepo(t)
	gitForWorkingTreePatchTest(t, repo, "restore", "--source=HEAD", "--staged", "--worktree", "--", ".")
	if err := os.Remove(filepath.Join(repo, "new untracked.txt")); err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(t.TempDir(), "empty.patch")

	var stdout, stderr bytes.Buffer
	err := run([]string{"working-tree-patch", "export-net", "--root", repo, "--output", outputPath}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("empty working-tree-patch export-net failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "相对 HEAD 没有已跟踪文件净差异，无需导出补丁") || !strings.Contains(stdout.String(), "未创建补丁文件") {
		t.Errorf("stdout omitted empty-patch guidance: %s", stdout.String())
	}
	if _, err := os.Lstat(outputPath); !os.IsNotExist(err) {
		t.Errorf("empty patch output was created: stat error = %v", err)
	}
}

func TestWorkingTreePatchExportNetRejectsUnsafeAndExistingOutput(t *testing.T) {
	repo := newWorkingTreePatchRepo(t)
	insidePath := filepath.Join(repo, "net.patch")
	existingPath := filepath.Join(t.TempDir(), "existing.patch")
	original := []byte("不要覆盖\n")
	if err := os.WriteFile(existingPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	shortcut := filepath.Join(t.TempDir(), "repository-shortcut")
	if err := os.Symlink(repo, shortcut); err != nil {
		t.Fatal(err)
	}

	for _, testCase := range []struct {
		name        string
		outputPath  string
		expectedErr string
	}{
		{name: "inside repository", outputPath: insidePath, expectedErr: "Git 工作区之外"},
		{name: "symlink into repository", outputPath: filepath.Join(shortcut, "net.patch"), expectedErr: "Git 工作区之外"},
		{name: "existing file", outputPath: existingPath, expectedErr: "已存在"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run([]string{"working-tree-patch", "export-net", "--root", repo, "--output", testCase.outputPath}, &stdout, &stderr)
			if err == nil || !strings.Contains(err.Error(), testCase.expectedErr) {
				t.Fatalf("error = %v, want error containing %q; stdout=%s stderr=%s", err, testCase.expectedErr, stdout.String(), stderr.String())
			}
		})
	}
	if _, err := os.Lstat(insidePath); !os.IsNotExist(err) {
		t.Errorf("rejected output inside repository was created: stat error = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(repo, "net.patch")); !os.IsNotExist(err) {
		t.Errorf("rejected symlinked output was created: stat error = %v", err)
	}
	actual, err := os.ReadFile(existingPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, original) {
		t.Errorf("existing output changed: got %q, want %q", actual, original)
	}
}

func TestWorkingTreePatchExportNetHelpAndArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("top-level help failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "working-tree-patch <list|export|export-net>") {
		t.Errorf("top-level help omitted export-net: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"working-tree-patch", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("working-tree-patch help failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "export-net") {
		t.Errorf("working-tree-patch help omitted export-net: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"working-tree-patch", "export-net", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("export-net help failed: %v", err)
	}
	if !strings.Contains(stdout.String()+stderr.String(), "相对 HEAD") || !strings.Contains(stdout.String()+stderr.String(), "--output") {
		t.Errorf("export-net help omitted command semantics: stdout=%s stderr=%s", stdout.String(), stderr.String())
	}

	for _, args := range [][]string{{"--root", ".", "extra"}, {"--root", " "}} {
		stdout.Reset()
		stderr.Reset()
		err := run(append([]string{"working-tree-patch", "export-net"}, args...), &stdout, &stderr)
		if err == nil {
			t.Errorf("arguments %v unexpectedly succeeded", args)
		}
	}
}
