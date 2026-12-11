package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestE2EWorktreeLifecycle(t *testing.T) {
	temp := t.TempDir()
	repoPath := filepath.Join(temp, "repository with spaces")
	worktreePath := filepath.Join(temp, "feature workspace with spaces")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repoPath, "init", "-b", "main")
	git(t, repoPath, "config", "user.name", "Branchdock Test")
	git(t, repoPath, "config", "user.email", "branchdock-test")
	if err := os.WriteFile(filepath.Join(repoPath, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repoPath, "add", "base.txt")
	git(t, repoPath, "commit", "-m", "初始化仓库")

	cli := filepath.Join(temp, "branchdock")
	build := exec.Command("go", "build", "-o", cli, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建 CLI 失败：%v\n%s", err, output)
	}
	create := exec.Command(cli, "create", "--repo", repoPath, "--branch", "feature/e2e", "--base", "main", "--path", worktreePath)
	if output, err := create.CombinedOutput(); err != nil {
		t.Fatalf("CLI 创建工作区失败：%v\n%s", err, output)
	} else if !strings.Contains(string(output), worktreePath) || !strings.Contains(string(output), "cd ") {
		t.Fatalf("CLI 未输出目录及切换命令：%s", output)
	}
	listCommand := exec.Command(cli, "list", "--repo", repoPath)
	listOutput, err := listCommand.CombinedOutput()
	if err != nil {
		t.Fatalf("CLI 列出工作区失败：%v\n%s", err, listOutput)
	}
	if !strings.Contains(string(listOutput), "主工作区") || !strings.Contains(string(listOutput), "feature/e2e") || !strings.Contains(string(listOutput), "比较目标") {
		t.Fatalf("CLI 列表缺少工作区或比较目标信息：%s", listOutput)
	}

	server := newWorktreeAPI(t, repoPath)
	defer server.Close()
	list := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees", nil)
	if !strings.Contains(string(list), worktreePath) || !strings.Contains(string(list), "feature/e2e") {
		t.Fatalf("工作区列表未包含新工作区：%s", list)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, "notes.txt"), []byte("本地修改\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	query := url.Values{"path": {worktreePath}}
	status := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/status?"+query.Encode(), nil)
	if !strings.Contains(string(status), "notes.txt") {
		t.Fatalf("状态接口未显示未跟踪文件：%s", status)
	}
	diffQuery := url.Values{"path": {worktreePath}, "file": {"notes.txt"}}
	textDiff := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/diff?"+diffQuery.Encode(), nil)
	if !strings.Contains(string(textDiff), "本地修改") {
		t.Fatalf("文本差异接口未显示文件内容：%s", textDiff)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, "blob.bin"), []byte{0, 1, 0xff, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	diffQuery.Set("file", "blob.bin")
	binaryDiff := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/diff?"+diffQuery.Encode(), nil)
	var diff struct {
		Binary bool `json:"binary"`
	}
	if err := json.Unmarshal(binaryDiff, &diff); err != nil || !diff.Binary {
		t.Fatalf("二进制差异未标记为 binary：%s (解析错误：%v)", binaryDiff, err)
	}
	removeBody, _ := json.Marshal(map[string]any{"path": worktreePath, "confirmed": true})
	removeResponse, err := server.Client().Post(server.URL+"/api/worktrees/remove", "application/json", bytes.NewReader(removeBody))
	if err != nil {
		t.Fatal(err)
	}
	removeResponse.Body.Close()
	if removeResponse.StatusCode < 400 {
		t.Fatalf("脏工作区移除应被拒绝，状态码为 %d", removeResponse.StatusCode)
	}
	if err := os.Remove(filepath.Join(worktreePath, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(worktreePath, "blob.bin")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, worktreePath, "add", "feature.txt")
	git(t, worktreePath, "commit", "-m", "新增功能文件")
	comparisonQuery := url.Values{"path": {worktreePath}, "target": {"main"}}
	comparison := apiRequest(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/compare?"+comparisonQuery.Encode(), nil)
	if !strings.Contains(string(comparison), "新增功能文件") || !strings.Contains(string(comparison), "feature.txt") {
		t.Fatalf("分支比较未显示提交及文件差异：%s", comparison)
	}
	removeResponse, err = server.Client().Post(server.URL+"/api/worktrees/remove", "application/json", bytes.NewReader(removeBody))
	if err != nil {
		t.Fatal(err)
	}
	removeResponse.Body.Close()
	if removeResponse.StatusCode >= 400 {
		t.Fatalf("确认后移除干净工作区失败，状态码为 %d", removeResponse.StatusCode)
	}
	if got := git(t, repoPath, "worktree", "list", "--porcelain"); !strings.Contains(got, "worktree "+repoPath) || strings.Contains(got, "worktree "+worktreePath) {
		t.Fatalf("移除后工作区目录状态不正确：%s", got)
	}
	if got := git(t, repoPath, "branch", "--list", "feature/e2e"); strings.TrimSpace(got) != "feature/e2e" {
		t.Fatalf("移除目录时不应删除分支，实际分支列表：%s", got)
	}

	git(t, repoPath, "branch", "existing", "main")
	existingPath := filepath.Join(temp, "existing branch workspace")
	existing := exec.Command(cli, "create", "--repo", repoPath, "--branch", "existing", "--base", "main", "--existing", "--path", existingPath)
	if output, err := existing.CombinedOutput(); err != nil {
		t.Fatalf("CLI 使用已有分支创建工作区失败：%v\n%s", err, output)
	}
	if !strings.Contains(git(t, repoPath, "worktree", "list", "--porcelain"), existingPath) {
		t.Fatal("已有分支工作区未创建在包含空格的目录中")
	}
	git(t, repoPath, "worktree", "remove", existingPath)
	if !strings.Contains(git(t, repoPath, "worktree", "list", "--porcelain"), "worktree "+repoPath) {
		t.Fatal("移除关联工作区后主工作区应仍然保留")
	}
}

func newWorktreeAPI(t *testing.T, repoPath string) *httptest.Server {
	t.Helper()
	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(web.New(repo))
}

func apiRequest(t *testing.T, client *http.Client, method, endpoint string, body []byte) []byte {
	t.Helper()
	var requestBody *bytes.Reader
	if body != nil {
		requestBody = bytes.NewReader(body)
	} else {
		requestBody = bytes.NewReader(nil)
	}
	request, err := http.NewRequest(method, endpoint, requestBody)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var result bytes.Buffer
	if _, err := result.ReadFrom(response.Body); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode >= 400 {
		t.Fatalf("%s %s 返回 %s：%s", method, endpoint, response.Status, result.String())
	}
	return result.Bytes()
}

func git(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s 失败：%v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}
