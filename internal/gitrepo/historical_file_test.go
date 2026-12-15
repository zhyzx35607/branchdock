package gitrepo

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadFileAtCommitReadsExactHistoricalBlob(test *testing.T) {
	repoPath := test.TempDir()
	runHistoricalFileGit(test, repoPath, "init", "--quiet", "--initial-branch=main", repoPath)
	runHistoricalFileGit(test, repoPath, "config", "user.name", "Historical file test")
	runHistoricalFileGit(test, repoPath, "config", "user.email", "historical-file-test@example.invalid")

	oldPath := "目录/文件 [v1] * ? #$;\t旧\n名.bin"
	oldFile := filepath.Join(repoPath, filepath.FromSlash(oldPath))
	if err := os.MkdirAll(filepath.Dir(oldFile), 0o755); err != nil {
		test.Fatalf("create old file directory: %v", err)
	}
	oldData := []byte{0x00, 0xff, 'o', 'l', 'd', '\n'}
	if err := os.WriteFile(oldFile, oldData, 0o644); err != nil {
		test.Fatalf("write old file: %v", err)
	}
	runHistoricalFileGit(test, repoPath, "add", "--all")
	runHistoricalFileGit(test, repoPath, "commit", "--quiet", "-m", "create historical file")
	oldCommit := strings.TrimSpace(runHistoricalFileGit(test, repoPath, "rev-parse", "HEAD"))

	newPath := "存档/最终 [v2] * ? #$;\t新\n名.bin"
	newFile := filepath.Join(repoPath, filepath.FromSlash(newPath))
	if err := os.MkdirAll(filepath.Dir(newFile), 0o755); err != nil {
		test.Fatalf("create new file directory: %v", err)
	}
	if err := os.Rename(oldFile, newFile); err != nil {
		test.Fatalf("rename historical file: %v", err)
	}
	newData := []byte{0x80, 0x00, 'n', 'e', 'w', 0xfe}
	if err := os.WriteFile(newFile, newData, 0o644); err != nil {
		test.Fatalf("write renamed file: %v", err)
	}
	runHistoricalFileGit(test, repoPath, "add", "--all")
	runHistoricalFileGit(test, repoPath, "commit", "--quiet", "-m", "rename and update historical file")
	newCommit := strings.TrimSpace(runHistoricalFileGit(test, repoPath, "rev-parse", "HEAD"))

	dirtyWorktreeData := []byte("uncommitted worktree bytes\x00")
	if err := os.WriteFile(newFile, dirtyWorktreeData, 0o644); err != nil {
		test.Fatalf("write dirty worktree file: %v", err)
	}
	indexPath := filepath.Join(repoPath, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		test.Fatalf("read index before historical reads: %v", err)
	}

	repo, err := Open(repoPath)
	if err != nil {
		test.Fatalf("Open(): %v", err)
	}
	oldFileResult, err := repo.ReadFileAtCommit(repoPath, oldCommit, oldPath)
	if err != nil {
		test.Fatalf("ReadFileAtCommit(old path): %v", err)
	}
	if oldFileResult.Commit != oldCommit || oldFileResult.Path != oldPath || !bytes.Equal(oldFileResult.Data, oldData) {
		test.Errorf("ReadFileAtCommit(old path) = {commit:%q path:%q data:%v}, want {commit:%q path:%q data:%v}", oldFileResult.Commit, oldFileResult.Path, oldFileResult.Data, oldCommit, oldPath, oldData)
	}

	newFileResult, err := repo.ReadFileAtCommit(repoPath, newCommit, newPath)
	if err != nil {
		test.Fatalf("ReadFileAtCommit(new path): %v", err)
	}
	if newFileResult.Commit != newCommit || newFileResult.Path != newPath || !bytes.Equal(newFileResult.Data, newData) {
		test.Errorf("ReadFileAtCommit(new path) = {commit:%q path:%q data:%v}, want {commit:%q path:%q data:%v}", newFileResult.Commit, newFileResult.Path, newFileResult.Data, newCommit, newPath, newData)
	}

	if _, err := repo.ReadFileAtCommit(repoPath, newCommit, oldPath); err == nil || !strings.Contains(err.Error(), "不存在") {
		test.Errorf("ReadFileAtCommit(renamed-away path) error = %v, want a clear not-present error", err)
	}

	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		test.Fatalf("read index after historical reads: %v", err)
	}
	if !bytes.Equal(indexAfter, indexBefore) {
		test.Error("ReadFileAtCommit changed the Git index")
	}
	if head := strings.TrimSpace(runHistoricalFileGit(test, repoPath, "rev-parse", "HEAD")); head != newCommit {
		test.Errorf("ReadFileAtCommit changed HEAD to %s, want %s", head, newCommit)
	}
	worktreeDataAfter, err := os.ReadFile(newFile)
	if err != nil {
		test.Fatalf("read dirty worktree file after historical reads: %v", err)
	}
	if !bytes.Equal(worktreeDataAfter, dirtyWorktreeData) {
		test.Error("ReadFileAtCommit changed worktree file contents")
	}
}

func runHistoricalFileGit(test *testing.T, directory string, args ...string) string {
	test.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		test.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}
