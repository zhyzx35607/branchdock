package stash_files

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchReadAndSaveIndividualStashVersions(t *testing.T) {
	repo := newStashFilesTestRepo(t)
	writeStashFilesTestFile(t, repo, "资料夹/会议 记录.txt", "基线\n")
	stashFilesGit(t, repo, "add", "资料夹/会议 记录.txt")
	stashFilesGit(t, repo, "commit", "-m", "基线")

	writeStashFilesTestFile(t, repo, "资料夹/会议 记录.txt", "暂存区版本\n")
	stashFilesGit(t, repo, "add", "资料夹/会议 记录.txt")
	writeStashFilesTestFile(t, repo, "资料夹/会议 记录.txt", "工作区版本\n")
	binary := []byte{0, 0xff, 1, 's', 't', 'a', 's', 'h', 0xfe}
	writeStashFilesTestBytes(t, repo, "资料夹/未跟踪.bin", binary)
	stashFilesGit(t, repo, "stash", "push", "--include-untracked", "-m", "文件版本测试")
	ref := strings.TrimSpace(stashFilesGit(t, repo, "rev-parse", "stash@{0}"))

	matches, err := Search(repo, "会议 记录")
	if err != nil {
		t.Fatal(err)
	}
	versions := make(map[string]bool)
	for _, match := range matches {
		if match.OID == ref && match.Path == "资料夹/会议 记录.txt" {
			versions[match.Version] = true
		}
	}
	if !versions["index"] || !versions["worktree"] {
		t.Fatalf("搜索结果应同时包含 index 与 worktree：%+v", matches)
	}

	for version, expected := range map[string][]byte{
		"index":    []byte("暂存区版本\n"),
		"worktree": []byte("工作区版本\n"),
	} {
		actual, err := Read(repo, ref, "资料夹/会议 记录.txt", version)
		if err != nil || !bytes.Equal(actual, expected) {
			t.Fatalf("读取 %s 版本不匹配：actual=%q err=%v", version, actual, err)
		}
	}
	actual, err := Read(repo, ref, "资料夹/未跟踪.bin", "untracked")
	if err != nil || !bytes.Equal(actual, binary) {
		t.Fatalf("读取未跟踪二进制版本不匹配：actual=%v err=%v", actual, err)
	}

	out := filepath.Join(t.TempDir(), "恢复.txt")
	if err := Save(repo, ref, "资料夹/会议 记录.txt", "index", out); err != nil {
		t.Fatal(err)
	}
	actual, err = os.ReadFile(out)
	if err != nil || !bytes.Equal(actual, []byte("暂存区版本\n")) {
		t.Fatalf("另存 index 版本不匹配：actual=%q err=%v", actual, err)
	}
	if err := Save(repo, ref, "资料夹/会议 记录.txt", "index", out); err == nil {
		t.Fatal("另存不得覆盖已存在文件")
	}
	actual, err = os.ReadFile(out)
	if err != nil || !bytes.Equal(actual, []byte("暂存区版本\n")) {
		t.Fatalf("拒绝覆盖后内容被更改：actual=%q err=%v", actual, err)
	}
}

func TestReadRejectsInvalidExpiredAndDeletedStashVersions(t *testing.T) {
	repo := newStashFilesTestRepo(t)
	writeStashFilesTestFile(t, repo, "removed.txt", "基线\n")
	stashFilesGit(t, repo, "add", "removed.txt")
	stashFilesGit(t, repo, "commit", "-m", "基线")
	if err := os.Remove(filepath.Join(repo, "removed.txt")); err != nil {
		t.Fatal(err)
	}
	stashFilesGit(t, repo, "stash", "push", "-m", "删除文件")
	ref := strings.TrimSpace(stashFilesGit(t, repo, "rev-parse", "stash@{0}"))

	matches, err := Search(repo, "removed.txt")
	if err != nil || len(matches) == 0 || !matches[0].Deleted {
		t.Fatalf("删除版本应能搜索但标记为已删除：matches=%+v err=%v", matches, err)
	}
	if _, err := Read(repo, ref, "removed.txt", "worktree"); err == nil {
		t.Fatal("读取已删除版本应返回错误")
	}
	for _, invalid := range []string{"../outside", "/etc/passwd", "a\\b"} {
		if _, err := Read(repo, ref, invalid, "worktree"); err == nil {
			t.Errorf("应拒绝无效仓库路径 %q", invalid)
		}
	}
	if _, err := Read(repo, "stash@{99}", "removed.txt", "worktree"); err == nil {
		t.Fatal("应拒绝不在当前暂存栈中的引用")
	}
}

func TestPreviewComparesStashAndCurrentFileWithoutLeakingTempPaths(t *testing.T) {
	repo := newStashFilesTestRepo(t)
	writeStashFilesTestFile(t, repo, "notes.txt", "基线\n")
	stashFilesGit(t, repo, "add", "notes.txt")
	stashFilesGit(t, repo, "commit", "-m", "基线")
	writeStashFilesTestFile(t, repo, "notes.txt", "暂存版本\n")
	stashFilesGit(t, repo, "stash", "push", "-m", "预览测试")
	ref := strings.TrimSpace(stashFilesGit(t, repo, "rev-parse", "stash@{0}"))
	writeStashFilesTestFile(t, repo, "notes.txt", "当前工作区版本\n")

	preview, err := Preview(repo, ref, "notes.txt", "worktree", repo)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview.Diff, "-暂存版本") || !strings.Contains(preview.Diff, "+当前工作区版本") {
		t.Fatalf("差异应包含暂存与当前工作区内容：%q", preview.Diff)
	}
	if strings.Contains(preview.Diff, "branchdock-stash-") || strings.Contains(preview.Diff, repo) {
		t.Fatalf("差异不应暴露临时文件或仓库绝对路径：%q", preview.Diff)
	}
}

func newStashFilesTestRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	stashFilesGit(t, repo, "init", "-b", "main")
	stashFilesGit(t, repo, "config", "user.name", "Branchdock Test")
	stashFilesGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	return repo
}

func writeStashFilesTestFile(t *testing.T, root, name, content string) {
	t.Helper()
	writeStashFilesTestBytes(t, root, name, []byte(content))
}

func writeStashFilesTestBytes(t *testing.T, root, name string, content []byte) {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func stashFilesGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = root
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s 失败：%v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}
