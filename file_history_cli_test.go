package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type fileHistoryCLIEntry struct {
	Hash         string `json:"hash"`
	Subject      string `json:"subject"`
	Author       string `json:"author"`
	Date         string `json:"date"`
	Status       string `json:"status"`
	Path         string `json:"path"`
	PreviousPath string `json:"previous_path"`
}

type fileHistoryCLIDiff struct {
	Commit string `json:"commit"`
	Diff   struct {
		Path   string `json:"path"`
		Binary bool   `json:"binary"`
		Text   string `json:"text"`
	} `json:"diff"`
}

func TestFileHistoryCLIListsHistoryAndShowsSpecifiedCommitDiff(t *testing.T) {
	repo, path, commit := newFileHistoryCLIRepo(t)

	status, stdout, stderr := runFileHistoryCLIForTest(t, "file-history", "--repo", repo, "--file", path, "--json")
	if status != 0 {
		t.Fatalf("file history JSON failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	var entries []fileHistoryCLIEntry
	if err := json.Unmarshal([]byte(stdout), &entries); err != nil {
		t.Fatalf("decode file history JSON: %v; output=%s", err, stdout)
	}
	if len(entries) != 2 {
		t.Fatalf("history entry count = %d, want 2: %+v", len(entries), entries)
	}
	if entries[0].Hash != commit || entries[0].Subject != "修改目标文件" || entries[0].Path != path {
		t.Errorf("latest history entry = %+v, want the file modification commit", entries[0])
	}
	if entries[1].Subject != "添加目标文件" || entries[1].Path != path {
		t.Errorf("oldest history entry = %+v, want the file creation commit", entries[1])
	}

	status, stdout, stderr = runFileHistoryCLIForTest(t, "file-history", "--repo", repo, "--file", path)
	if status != 0 {
		t.Fatalf("human-readable file history failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"文件：" + path, "提交历史：2 条", "修改目标文件", "添加目标文件", "修改"} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("human-readable history omitted %q: %s", expected, stdout)
		}
	}

	status, stdout, stderr = runFileHistoryCLIForTest(t, "file-history", "--repo", repo, "--file", path, "--commit", commit, "--json")
	if status != 0 {
		t.Fatalf("specified commit diff JSON failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	var result fileHistoryCLIDiff
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode file diff JSON: %v; output=%s", err, stdout)
	}
	if result.Commit != commit || result.Diff.Path != path || !strings.Contains(result.Diff.Text, "diff --git") || !strings.Contains(result.Diff.Text, "+修改后的内容") {
		t.Errorf("specified commit diff = %+v, want patch for %q in %s", result, path, commit)
	}

	status, stdout, stderr = runFileHistoryCLIForTest(t, "file-history", "--repo", repo, "--file", path, "--commit", commit)
	if status != 0 {
		t.Fatalf("human-readable file diff failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	if !strings.Contains(stdout, "提交："+commit) || !strings.Contains(stdout, "diff --git") || !strings.Contains(stdout, "+修改后的内容") {
		t.Errorf("human-readable diff omitted commit patch: %s", stdout)
	}
	if got := strings.TrimSpace(fileHistoryCLIGit(t, repo, "status", "--porcelain")); got != "" {
		t.Errorf("file history changed the repository worktree: %q", got)
	}
}

func TestFileHistoryCLIHelpAndValidation(t *testing.T) {
	status, stdout, stderr := runFileHistoryCLIForTest(t, "file-history", "--help")
	if status != 0 {
		t.Fatalf("file-history help failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"--repo", "--file", "--commit", "--json", "--out", "文件提交历史", "指定 --commit", "原始文件", "不覆盖已有文件"} {
		if !strings.Contains(stdout+stderr, expected) {
			t.Errorf("help omitted %q: stdout=%s stderr=%s", expected, stdout, stderr)
		}
	}

	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: []string{"--repo", "."}, expected: "请通过 --file 指定仓库内文件路径"},
		{args: []string{"--repo", "", "--file", "test.txt"}, expected: "Git 仓库目录不能为空"},
		{args: []string{"--repo", ".", "--file", "test.txt", "--out", "saved.txt"}, expected: "必须同时通过 --commit 指定提交"},
		{args: []string{"--repo", ".", "--file", "test.txt", "extra"}, expected: "file-history 不接受位置参数"},
		{args: []string{"--repo", ".", "--file", "test.txt", "--unknown"}, expected: "解析 file-history 选项失败"},
	} {
		args := append([]string{"file-history"}, testCase.args...)
		status, stdout, stderr := runFileHistoryCLIForTest(t, args...)
		if status == 0 || !strings.Contains(stderr, testCase.expected) {
			t.Errorf("invalid arguments did not produce %q: status=%d stdout=%s stderr=%s", testCase.expected, status, stdout, stderr)
		}
	}
}

func TestFileHistoryCLIExportsRawHistoricalBytesWithoutOverwritingOrChangingWorktree(t *testing.T) {
	repo, _, _ := newFileHistoryCLIRepo(t)
	binaryPath := filepath.ToSlash(filepath.Join("nested dir", "binary file.bin"))
	binaryBytes := []byte{0x00, 0xff, 0x80, 'h', 'i', 0xfe, '\n'}
	binaryFile := filepath.Join(repo, filepath.FromSlash(binaryPath))
	if err := os.WriteFile(binaryFile, binaryBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	fileHistoryCLIGit(t, repo, "add", binaryPath)
	fileHistoryCLIGit(t, repo, "commit", "--quiet", "-m", "添加二进制文件")
	commit := strings.TrimSpace(fileHistoryCLIGit(t, repo, "rev-parse", "HEAD"))
	worktreeBytes := []byte("工作区中的未提交内容\x00")
	if err := os.WriteFile(binaryFile, worktreeBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(repo, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	statusBefore := fileHistoryCLIGit(t, repo, "--no-optional-locks", "status", "--porcelain")
	target := filepath.Join(t.TempDir(), "historical binary.bin")

	status, stdout, stderr := runFileHistoryCLIForTest(t, "file-history", "--repo", repo, "--file", binaryPath, "--commit", commit, "--out", target)
	if status != 0 {
		t.Fatalf("historical file export failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	exportedBytes, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(exportedBytes) != string(binaryBytes) {
		t.Errorf("exported bytes = %v, want historical bytes %v", exportedBytes, binaryBytes)
	}
	if !strings.Contains(stdout, "另存为 "+target) {
		t.Errorf("export confirmation omitted target path: %s", stdout)
	}

	if err := os.WriteFile(target, []byte("保留原内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, stdout, stderr = runFileHistoryCLIForTest(t, "file-history", "--repo", repo, "--file", binaryPath, "--commit", commit, "--out", target)
	if status == 0 || !strings.Contains(stderr, "目标文件已存在，未覆盖") {
		t.Errorf("existing export destination was not refused: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	existingBytes, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(existingBytes) != "保留原内容" {
		t.Errorf("existing export target was modified: %q", existingBytes)
	}
	worktreeAfter, err := os.ReadFile(binaryFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(worktreeAfter) != string(worktreeBytes) {
		t.Errorf("worktree file was modified: %v, want %v", worktreeAfter, worktreeBytes)
	}
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(indexAfter) != string(indexBefore) {
		t.Error("historical file export changed the Git index")
	}
	if statusAfter := fileHistoryCLIGit(t, repo, "--no-optional-locks", "status", "--porcelain"); statusAfter != statusBefore {
		t.Errorf("historical file export changed repository status: before=%q after=%q", statusBefore, statusAfter)
	}
}

func newFileHistoryCLIRepo(t *testing.T) (string, string, string) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "file history repository")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	fileHistoryCLIGit(t, repo, "init", "--quiet", "--initial-branch=main")
	fileHistoryCLIGit(t, repo, "config", "user.name", "Branchdock Test")
	fileHistoryCLIGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	path := filepath.ToSlash(filepath.Join("nested dir", "file with spaces.txt"))
	fullPath := filepath.Join(repo, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte("初始内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileHistoryCLIGit(t, repo, "add", path)
	fileHistoryCLIGit(t, repo, "commit", "--quiet", "-m", "添加目标文件")
	if err := os.WriteFile(fullPath, []byte("修改后的内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileHistoryCLIGit(t, repo, "add", path)
	fileHistoryCLIGit(t, repo, "commit", "--quiet", "-m", "修改目标文件")
	commit := strings.TrimSpace(fileHistoryCLIGit(t, repo, "rev-parse", "HEAD"))
	return repo, path, commit
}

func fileHistoryCLIGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

func runFileHistoryCLIForTest(t *testing.T, args ...string) (int, string, string) {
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
	stdout, err := readFileHistoryCLIOutput(stdoutFile)
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := readFileHistoryCLIOutput(stderrFile)
	if err != nil {
		t.Fatal(err)
	}
	return status, stdout, stderr
}

func readFileHistoryCLIOutput(file *os.File) (string, error) {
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
