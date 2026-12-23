package branch_review_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_review"
)

func TestReviewCommittedAndUncommittedScopes(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q", "--initial-branch=main")
	git(t, repo, "config", "user.name", "测试")
	git(t, repo, "config", "user.email", "test@example.invalid")
	write(t, repo, "shared.txt", "基准行\n")
	write(t, repo, "deleted.txt", "待删除\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "基准版本")
	git(t, repo, "switch", "-q", "-c", "feature")
	write(t, repo, "shared.txt", "基准行\n分支新增\n")
	write(t, repo, "added.txt", "分支文件\n")
	if err := os.Remove(filepath.Join(repo, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "分支提交")
	write(t, repo, "shared.txt", "基准行\n分支新增\n本地未提交\n")
	write(t, repo, "local.txt", "本地文件\n")

	branches, err := branch_review.ListBranches(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(branches, "main") || !contains(branches, "feature") {
		t.Fatalf("本地分支列表缺少 main 或 feature：%v", branches)
	}

	committed, err := branch_review.Review(repo, "main", branch_review.ScopeCommitted)
	if err != nil {
		t.Fatal(err)
	}
	if committed.Base != "main" || committed.Scope != branch_review.ScopeCommitted {
		t.Fatalf("提交范围元数据错误：%+v", committed)
	}
	if committed.TotalFiles != 3 {
		t.Fatalf("committed total_files = %d, want 3", committed.TotalFiles)
	}
	committedFiles := fileMap(committed.Files)
	assertFile(t, committedFiles, "shared.txt", "修改", 1, 0, "分支新增")
	assertFile(t, committedFiles, "added.txt", "新增", 1, 0, "分支文件")
	assertFile(t, committedFiles, "deleted.txt", "删除", 0, 1, "待删除")
	if _, exists := committedFiles["local.txt"]; exists {
		t.Fatal("提交范围不应包含未跟踪文件 local.txt")
	}
	if committedFiles["shared.txt"].Type != branch_review.FileTypeDocs {
		t.Fatalf("Review file type = %q, want %q", committedFiles["shared.txt"].Type, branch_review.FileTypeDocs)
	}
	if strings.Contains(committedFiles["shared.txt"].Diff, "本地未提交") {
		t.Fatal("提交范围差异不应包含工作区未提交内容")
	}

	uncommitted, err := branch_review.Review(repo, "main", branch_review.ScopeUncommitted)
	if err != nil {
		t.Fatal(err)
	}
	if uncommitted.Base != "main" || uncommitted.Scope != branch_review.ScopeUncommitted {
		t.Fatalf("未提交范围元数据错误：%+v", uncommitted)
	}
	if uncommitted.TotalFiles != 2 {
		t.Fatalf("uncommitted total_files = %d, want 2", uncommitted.TotalFiles)
	}
	uncommittedFiles := fileMap(uncommitted.Files)
	assertFile(t, uncommittedFiles, "shared.txt", "修改", 1, 0, "本地未提交")
	assertFile(t, uncommittedFiles, "local.txt", "新增", 1, 0, "本地文件")
	if _, exists := uncommittedFiles["added.txt"]; exists {
		t.Fatal("未提交范围不应包含已提交的 added.txt")
	}
	if _, exists := uncommittedFiles["deleted.txt"]; exists {
		t.Fatal("未提交范围不应包含已提交的 deleted.txt")
	}
	if got := strings.TrimSpace(git(t, repo, "status", "--porcelain")); got == "" {
		t.Fatal("审阅不应修改工作区；测试中的本地改动应仍存在")
	}
	if got := strings.TrimSpace(git(t, repo, "branch", "--show-current")); got != "feature" {
		t.Fatalf("审阅不应切换分支，当前分支为 %q", got)
	}
}

func TestReviewUntrackedFileNamedDash(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q", "--initial-branch=main")
	git(t, repo, "config", "user.name", "测试")
	git(t, repo, "config", "user.email", "test@example.invalid")
	write(t, repo, "tracked.txt", "基准内容\n")
	git(t, repo, "add", "tracked.txt")
	git(t, repo, "commit", "-q", "-m", "基准版本")
	write(t, repo, "-", "未跟踪短横线文件\n")

	summary, err := branch_review.Review(repo, "main", branch_review.ScopeUncommitted)
	if err != nil {
		t.Fatal(err)
	}
	if summary.TotalFiles != 1 || summary.Additions != 1 || summary.Deletions != 0 {
		t.Fatalf("短横线文件摘要错误：文件=%d 增=%d 删=%d", summary.TotalFiles, summary.Additions, summary.Deletions)
	}
	assertFile(t, fileMap(summary.Files), "-", "新增", 1, 0, "未跟踪短横线文件")
	if got := strings.TrimSpace(git(t, repo, "status", "--porcelain")); got != "?? -" {
		t.Fatalf("审阅不应改变短横线文件状态，git status = %q", got)
	}
}

func TestClassifyFileType(t *testing.T) {
	tests := []struct {
		path string
		want branch_review.FileType
	}{
		{path: "src/main.go", want: branch_review.FileTypeCode},
		{path: "configs/app.JSON", want: branch_review.FileTypeConfig},
		{path: ".github/workflows/ci.yml", want: branch_review.FileTypeConfig},
		{path: ".env.development.local", want: branch_review.FileTypeConfig},
		{path: "docs/guide/intro.MD", want: branch_review.FileTypeDocs},
		{path: "README", want: branch_review.FileTypeDocs},
		{path: "assets/logo.svg", want: branch_review.FileTypeOther},
		{path: `src\main.go`, want: branch_review.FileTypeCode},
	}

	for _, test := range tests {
		t.Run(test.path, func(t *testing.T) {
			if got := branch_review.ClassifyFileType(test.path); got != test.want {
				t.Fatalf("ClassifyFileType(%q) = %q, want %q", test.path, got, test.want)
			}
		})
	}
}

func fileMap(files []branch_review.File) map[string]branch_review.File {
	result := make(map[string]branch_review.File, len(files))
	for _, file := range files {
		result[file.Path] = file
	}
	return result
}

func assertFile(t *testing.T, files map[string]branch_review.File, path, status string, additions, deletions int, diffText string) {
	t.Helper()
	file, ok := files[path]
	if !ok {
		t.Fatalf("差异缺少文件 %q：%v", path, files)
	}
	if file.Status != status || file.Additions != additions || file.Deletions != deletions {
		t.Fatalf("文件 %q 摘要错误：状态=%q 增=%d 删=%d，期望状态=%q 增=%d 删=%d", path, file.Status, file.Additions, file.Deletions, status, additions, deletions)
	}
	if !strings.Contains(file.Diff, diffText) {
		t.Fatalf("文件 %q 差异未包含 %q：%s", path, diffText, file.Diff)
	}
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func git(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v 失败：%v\n%s", args, err, output)
	}
	return string(output)
}

func write(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
