package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkingTreePatchListShowsStagedUnstagedAndUntrackedSections(t *testing.T) {
	repo := newWorkingTreePatchRepo(t)

	var stdout, stderr bytes.Buffer
	if err := run([]string{"working-tree-patch", "list", "--root", repo}, &stdout, &stderr); err != nil {
		t.Fatalf("working-tree-patch list failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	output := stdout.String()
	for _, expected := range []string{
		"已暂存（staged）",
		"未暂存（unstaged）",
		"未跟踪（untracked）",
		"staged only.txt",
		"unstaged only.txt",
		"both.txt",
		"new untracked.txt",
	} {
		if !strings.Contains(output, expected) {
			t.Errorf("working-tree-patch list omitted %q: %s", expected, output)
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("working-tree-patch list unexpectedly wrote to stderr: %s", stderr.String())
	}
	if strings.Index(output, "已暂存（staged）") > strings.Index(output, "未暂存（unstaged）") || strings.Index(output, "未暂存（unstaged）") > strings.Index(output, "未跟踪（untracked）") {
		t.Errorf("status sections are not presented in staged/unstaged/untracked order: %s", output)
	}
}

func TestWorkingTreePatchExportKeepsStdoutPureAndReportsExcludedUntrackedFiles(t *testing.T) {
	repo := newWorkingTreePatchRepo(t)
	before := snapshotWorkingTreePatchRepo(t, repo)

	var stdout, stderr bytes.Buffer
	err := run([]string{
		"working-tree-patch", "export", "--root", repo,
		"--source", "unstaged",
		"--file", "unstaged only.txt",
		"--file", "new untracked.txt",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("working-tree-patch export failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	patch := stdout.String()
	if !strings.HasPrefix(patch, "diff --git a/unstaged only.txt b/unstaged only.txt") || !strings.Contains(patch, "+unstaged change") {
		t.Errorf("stdout did not contain the selected unstaged patch: %s", patch)
	}
	if strings.Contains(patch, "导出文件清单") || strings.Contains(patch, "未跟踪文件不会包含") || strings.Contains(patch, "new untracked.txt") {
		t.Errorf("stdout patch was contaminated by CLI metadata: %s", patch)
	}
	for _, expected := range []string{"导出文件清单（1 个）", "unstaged only.txt", "未跟踪文件不会包含在补丁中", "new untracked.txt"} {
		if !strings.Contains(stderr.String(), expected) {
			t.Errorf("stderr omitted export metadata %q: %s", expected, stderr.String())
		}
	}
	assertWorkingTreePatchRepoUnchanged(t, repo, before)
}

func TestWorkingTreePatchExportWritesOutputAndSupportsDirectFlagForm(t *testing.T) {
	repo := newWorkingTreePatchRepo(t)
	outputPath := filepath.Join(t.TempDir(), "nested", "selected.patch")

	var stdout, stderr bytes.Buffer
	err := run([]string{
		"working-tree-patch", "--root", repo,
		"--source", "staged",
		"--file", "staged only.txt",
		"--output", outputPath,
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("working-tree-patch output export failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	patch, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read exported patch: %v", err)
	}
	if !strings.Contains(string(patch), "diff --git a/staged only.txt b/staged only.txt") || !strings.Contains(string(patch), "+staged change") {
		t.Errorf("output patch omitted selected staged change: %s", patch)
	}
	if strings.Contains(string(patch), "unstaged only.txt") {
		t.Errorf("output patch included an unselected file: %s", patch)
	}
	if !strings.Contains(stdout.String(), "导出文件清单（1 个）") || !strings.Contains(stdout.String(), "补丁已导出："+outputPath) {
		t.Errorf("stdout omitted export confirmation: %s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("file export unexpectedly wrote to stderr: %s", stderr.String())
	}
}

func TestWorkingTreePatchExportRejectsOutputInsideRepository(t *testing.T) {
	repo := newWorkingTreePatchRepo(t)
	outputPath := filepath.Join(repo, "selected.patch")

	var stdout, stderr bytes.Buffer
	err := run([]string{
		"working-tree-patch", "export", "--root", repo,
		"--source", "unstaged",
		"--file", "unstaged only.txt",
		"--output", outputPath,
	}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "工作区之外") {
		t.Fatalf("expected output inside repository to be rejected, got %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if _, err := os.Lstat(outputPath); !os.IsNotExist(err) {
		t.Fatalf("rejected output path was created: %v", err)
	}
}

func TestWorkingTreePatchExportRejectsOutputSymlinkIntoRepository(t *testing.T) {
	repo := newWorkingTreePatchRepo(t)
	shortcut := filepath.Join(t.TempDir(), "repository-shortcut")
	if err := os.Symlink(repo, shortcut); err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(shortcut, "selected.patch")

	var stdout, stderr bytes.Buffer
	err := run([]string{
		"working-tree-patch", "export", "--root", repo,
		"--source", "unstaged",
		"--file", "unstaged only.txt",
		"--output", outputPath,
	}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "工作区之外") {
		t.Fatalf("expected symlinked output inside repository to be rejected, got %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if _, err := os.Lstat(filepath.Join(repo, "selected.patch")); !os.IsNotExist(err) {
		t.Fatalf("rejected symlinked output path was created in repository: %v", err)
	}
}

func TestWorkingTreePatchExportDoesNotOverwriteExistingOutput(t *testing.T) {
	repo := newWorkingTreePatchRepo(t)
	outputPath := filepath.Join(t.TempDir(), "selected.patch")
	original := []byte("do not overwrite\n")
	if err := os.WriteFile(outputPath, original, 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err := run([]string{
		"working-tree-patch", "export", "--root", repo,
		"--source", "unstaged",
		"--file", "unstaged only.txt",
		"--output", outputPath,
	}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("expected existing output file to be rejected, got %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	actual, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, original) {
		t.Fatalf("existing output was changed: got %q, want %q", actual, original)
	}
}

func TestWorkingTreePatchExportRequiresSourceAndAtLeastOneFile(t *testing.T) {
	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"export", "--file", "staged only.txt"}, expected: "请通过 --source"},
		{args: []string{"export", "--source", "staged"}, expected: "至少通过一个 --file"},
		{args: []string{"export", "--source", "staged", "--file", ""}, expected: "文件路径不能为空"},
	} {
		args := append([]string{"working-tree-patch"}, testCase.args...)
		var stdout, stderr bytes.Buffer
		err := run(args, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), testCase.expected) {
			t.Errorf("args %v error = %v, want %q", args, err, testCase.expected)
		}
	}

	var stdout, stderr bytes.Buffer
	if err := run([]string{"working-tree-patch", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("working-tree-patch help failed: %v", err)
	}
	for _, expected := range []string{"list", "export", "--source staged|unstaged", "--file", "--output"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("working-tree-patch help omitted %q: %s", expected, stdout.String())
		}
	}
}

type workingTreePatchRepoSnapshot struct {
	status     []byte
	stagedDiff []byte
	workDiff   []byte
	index      []byte
}

func snapshotWorkingTreePatchRepo(t *testing.T, repo string) workingTreePatchRepoSnapshot {
	t.Helper()
	index, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	return workingTreePatchRepoSnapshot{
		status:     []byte(gitForWorkingTreePatchTest(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")),
		stagedDiff: []byte(gitForWorkingTreePatchTest(t, repo, "diff", "--cached", "--binary")),
		workDiff:   []byte(gitForWorkingTreePatchTest(t, repo, "diff", "--binary")),
		index:      index,
	}
}

func assertWorkingTreePatchRepoUnchanged(t *testing.T, repo string, before workingTreePatchRepoSnapshot) {
	t.Helper()
	after := snapshotWorkingTreePatchRepo(t, repo)
	if !bytes.Equal(after.status, before.status) || !bytes.Equal(after.stagedDiff, before.stagedDiff) || !bytes.Equal(after.workDiff, before.workDiff) || !bytes.Equal(after.index, before.index) {
		t.Fatal("working-tree-patch export changed repository status, diffs, or index")
	}
}

func newWorkingTreePatchRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForWorkingTreePatchTest(t, repo, "init", "--quiet", "--initial-branch=main")
	gitForWorkingTreePatchTest(t, repo, "config", "user.name", "Branchdock Test")
	gitForWorkingTreePatchTest(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	for _, name := range []string{"staged only.txt", "unstaged only.txt", "both.txt"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("base\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitForWorkingTreePatchTest(t, repo, "add", ".")
	gitForWorkingTreePatchTest(t, repo, "commit", "--quiet", "-m", "base")
	if err := os.WriteFile(filepath.Join(repo, "staged only.txt"), []byte("staged change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitForWorkingTreePatchTest(t, repo, "add", "staged only.txt")
	if err := os.WriteFile(filepath.Join(repo, "unstaged only.txt"), []byte("unstaged change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "both.txt"), []byte("staged version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitForWorkingTreePatchTest(t, repo, "add", "both.txt")
	if err := os.WriteFile(filepath.Join(repo, "both.txt"), []byte("unstaged version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "new untracked.txt"), []byte("local file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

func gitForWorkingTreePatchTest(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
