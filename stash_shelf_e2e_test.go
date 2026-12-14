package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestE2EStashShelf(t *testing.T) {
	temp, err := os.MkdirTemp(".", ".stash-shelf-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	temp, err = filepath.Abs(temp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(temp) })
	repoPath := filepath.Join(temp, "stash repository")
	sourcePath := filepath.Join(temp, "source workspace")
	targetPath := filepath.Join(temp, "target workspace")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repoPath, "init", "-b", "main")
	git(t, repoPath, "config", "user.name", "Branchdock Test")
	git(t, repoPath, "config", "user.email", "branchdock-test")
	if err := os.WriteFile(filepath.Join(repoPath, "tracked.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repoPath, "add", "tracked.txt")
	git(t, repoPath, "commit", "-m", "初始化暂存测试仓库")
	git(t, repoPath, "worktree", "add", "-b", "feature/source", sourcePath, "main")
	git(t, repoPath, "worktree", "add", "-b", "feature/target", targetPath, "main")

	cli := filepath.Join(temp, "branchdock")
	build := exec.Command("go", "build", "-o", cli, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建 CLI 失败：%v\n%s", err, output)
	}
	serverURL := startStashShelfServer(t, cli, repoPath)
	client := &http.Client{Timeout: 5 * time.Second}
	page := apiRequest(t, client, http.MethodGet, serverURL+"/", nil)
	for _, want := range []string{"Git 暂存架", "保存到暂存架"} {
		if !strings.Contains(string(page), want) {
			t.Fatalf("管理页面缺少暂存架入口 %q", want)
		}
	}

	trackedPath := filepath.Join(sourcePath, "tracked.txt")
	if err := os.WriteFile(trackedPath, []byte("base\n已暂存\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, sourcePath, "add", "tracked.txt")
	if err := os.WriteFile(trackedPath, []byte("base\n已暂存\n未暂存\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourcePath, "新增文件.txt"), []byte("新文件内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	query := url.Values{"path": {sourcePath}}
	preview := apiRequest(t, client, http.MethodGet, serverURL+"/api/stashes/preview?"+query.Encode(), nil)
	var previewResult struct {
		Files []struct {
			Path      string `json:"path"`
			Staged    bool   `json:"staged"`
			Unstaged  bool   `json:"unstaged"`
			Untracked bool   `json:"untracked"`
		} `json:"files"`
	}
	if err := json.Unmarshal(preview, &previewResult); err != nil {
		t.Fatalf("解析改动预览失败：%v\n%s", err, preview)
	}
	files := make(map[string]struct{ staged, unstaged, untracked bool }, len(previewResult.Files))
	for _, file := range previewResult.Files {
		files[file.Path] = struct{ staged, unstaged, untracked bool }{file.Staged, file.Unstaged, file.Untracked}
	}
	trackedPreview, ok := files["tracked.txt"]
	if !ok || !trackedPreview.staged || !trackedPreview.unstaged {
		t.Fatalf("预览未将跟踪文件识别为同时有暂存和未暂存改动：%s", preview)
	}
	newFilePreview, ok := files["新增文件.txt"]
	if !ok || !newFilePreview.untracked {
		t.Fatalf("预览未将新增文件识别为未跟踪文件：%s", preview)
	}

	createBody, _ := json.Marshal(map[string]any{
		"path": sourcePath, "message": "临时切换：搜索功能", "include_untracked": true,
	})
	saved := apiRequest(t, client, http.MethodPost, serverURL+"/api/stashes", createBody)
	ref := strings.TrimSpace(git(t, repoPath, "stash", "list", "--format=%gd", "-1"))
	if ref == "" {
		t.Fatal("网页保存后真实 Git stash 列表为空")
	}
	list := apiRequest(t, client, http.MethodGet, serverURL+"/api/stashes", nil)
	for _, want := range []string{"临时切换：搜索功能", "feature/source", "tracked.txt", "新增文件.txt"} {
		if !strings.Contains(string(list), want) {
			t.Fatalf("暂存架列表缺少 %q：%s\n保存响应：%s", want, list, saved)
		}
	}

	applyBody, _ := json.Marshal(map[string]any{"ref": ref, "path": targetPath})
	apiRequest(t, client, http.MethodPost, serverURL+"/api/stashes/apply", applyBody)
	assertStashShelfContent(t, targetPath)
	assertStashShelfPresent(t, repoPath, "临时切换：搜索功能")

	cliList := exec.Command(cli, "stash", "list", "--repo", repoPath)
	cliOutput, err := cliList.CombinedOutput()
	if err != nil {
		t.Fatalf("CLI 列出真实 stash 失败：%v\n%s", err, cliOutput)
	}
	if !strings.Contains(string(cliOutput), "临时切换：搜索功能") || !strings.Contains(string(cliOutput), "feature/source") {
		t.Fatalf("CLI stash 列表缺少备注或来源分支：%s", cliOutput)
	}
	resetStashShelfTarget(t, targetPath)
	cliApplyWithoutConfirmation := exec.Command(cli, "stash", "apply", "--repo", repoPath, "--ref", ref, "--path", targetPath)
	cliApplyWithoutConfirmation.Stdin = strings.NewReader("")
	refusalOutput, err := cliApplyWithoutConfirmation.CombinedOutput()
	if err == nil {
		t.Fatalf("非交互 CLI 未经确认不应应用 stash：%s", refusalOutput)
	}
	if !strings.Contains(string(refusalOutput), "非交互环境请显式使用 --yes") {
		t.Fatalf("缺少确认标志时未说明如何显式授权：%s", refusalOutput)
	}
	if status := git(t, targetPath, "status", "--porcelain"); status != "" {
		t.Fatalf("拒绝未经确认的应用后目标工作区被更改：%s", status)
	}
	if _, err := os.Stat(filepath.Join(targetPath, "新增文件.txt")); !os.IsNotExist(err) {
		t.Fatalf("拒绝未经确认的应用后新增文件仍被恢复 (err=%v)", err)
	}
	cliApply := exec.Command(cli, "stash", "apply", "--repo", repoPath, "--ref", ref, "--path", targetPath, "--yes")
	if output, err := cliApply.CombinedOutput(); err != nil {
		t.Fatalf("CLI 成功应用 stash 失败：%v\n%s", err, output)
	}
	assertStashShelfContent(t, targetPath)
	assertStashShelfPresent(t, repoPath, "临时切换：搜索功能")

	resetStashShelfTarget(t, targetPath)
	if err := os.WriteFile(trackedPath, []byte("stash-side\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	conflictSave := exec.Command(cli, "stash", "save", "--path", sourcePath, "--message", "冲突保留现场")
	if output, err := conflictSave.CombinedOutput(); err != nil {
		t.Fatalf("CLI 创建冲突场景 stash 失败：%v\n%s", err, output)
	}
	conflictRef := strings.TrimSpace(git(t, repoPath, "stash", "list", "--format=%gd", "-1"))
	if err := os.WriteFile(filepath.Join(targetPath, "tracked.txt"), []byte("target-side\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, targetPath, "add", "tracked.txt")
	git(t, targetPath, "commit", "-m", "加入冲突目标修改")
	conflictBody, _ := json.Marshal(map[string]any{"ref": conflictRef, "path": targetPath})
	request, err := http.NewRequest(http.MethodPost, serverURL+"/api/stashes/apply", strings.NewReader(string(conflictBody)))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	conflictJSON, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("HTTP 冲突应用应返回 409，得到 %s：%s", response.Status, conflictJSON)
	}
	var conflictResult struct {
		Conflict      bool     `json:"conflict"`
		ConflictFiles []string `json:"conflict_files"`
	}
	if err := json.Unmarshal(conflictJSON, &conflictResult); err != nil {
		t.Fatalf("无法解析 HTTP 冲突响应：%v\n%s", err, conflictJSON)
	}
	if !conflictResult.Conflict || !strings.Contains(strings.Join(conflictResult.ConflictFiles, " "), "tracked.txt") {
		t.Fatalf("HTTP 冲突响应未列出真实冲突文件：%s", conflictJSON)
	}
	assertStashShelfPresent(t, repoPath, "冲突保留现场")
	resetStashShelfTarget(t, targetPath)

	conflictApply := exec.Command(cli, "stash", "apply", "--repo", repoPath, "--ref", conflictRef, "--path", targetPath, "--yes")
	conflictOutput, err := conflictApply.CombinedOutput()
	if err == nil {
		t.Fatalf("CLI 对真实冲突应返回非零状态：%s", conflictOutput)
	}
	if !strings.Contains(string(conflictOutput), "tracked.txt") {
		t.Fatalf("冲突响应未展示真实冲突文件：%s", conflictOutput)
	}
	if status := git(t, targetPath, "status", "--porcelain"); !strings.Contains(status, "UU tracked.txt") {
		t.Fatalf("Git 未留下真实 tracked.txt 冲突状态：%s\nCLI 输出：%s", status, conflictOutput)
	}
	assertStashShelfPresent(t, repoPath, "冲突保留现场")

	drop := exec.Command(cli, "stash", "drop", "--repo", repoPath, "--ref", conflictRef)
	if output, err := drop.CombinedOutput(); err != nil {
		t.Fatalf("CLI 单独删除 stash 失败：%v\n%s", err, output)
	}
}

func assertStashShelfContent(t *testing.T, worktree string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(worktree, "tracked.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"已暂存", "未暂存"} {
		if !strings.Contains(string(content), want) {
			t.Fatalf("恢复后的跟踪文件缺少 %q：%s", want, content)
		}
	}
	newFile, err := os.ReadFile(filepath.Join(worktree, "新增文件.txt"))
	if err != nil || string(newFile) != "新文件内容\n" {
		t.Fatalf("恢复后的未跟踪文件内容错误：%q (err=%v)", newFile, err)
	}
}

func assertStashShelfPresent(t *testing.T, repoPath, message string) {
	t.Helper()
	list := git(t, repoPath, "stash", "list")
	if !strings.Contains(list, message) {
		t.Fatalf("apply 后 stash 被删除或备注缺失：%s", list)
	}
}

func resetStashShelfTarget(t *testing.T, worktree string) {
	t.Helper()
	git(t, worktree, "reset", "--hard", "HEAD")
	if err := os.Remove(filepath.Join(worktree, "新增文件.txt")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func startStashShelfServer(t *testing.T, cli, repoPath string) string {
	t.Helper()
	command := exec.Command(cli, "serve", "--repo", repoPath, "--addr", "127.0.0.1:0")
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		t.Fatalf("启动 branchdock serve 失败：%v", err)
	}
	t.Cleanup(func() {
		if command.Process != nil {
			_ = command.Process.Kill()
		}
		_ = command.Wait()
	})

	lines := make(chan string, 8)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		if err := scanner.Err(); err != nil {
			lines <- "读取服务输出失败：" + err.Error()
		}
	}()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	const startupPrefix = "网页管理台已启动："
	var serverURL string
	for serverURL == "" {
		select {
		case line, open := <-lines:
			if !open {
				t.Fatalf("branchdock serve 提前退出：%s", stderr.String())
			}
			if strings.HasPrefix(line, startupPrefix) {
				serverURL = strings.TrimPrefix(line, startupPrefix)
			}
		case <-timer.C:
			t.Fatalf("等待 branchdock serve 启动超时：%s", stderr.String())
		}
	}
	client := &http.Client{Timeout: time.Second}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		response, err := client.Get(serverURL + "/")
		if err == nil {
			if response.StatusCode == http.StatusOK {
				response.Body.Close()
				return serverURL
			}
			response.Body.Close()
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("branchdock serve 未能接受 HTTP 请求：%s", serverURL)
	return ""
}
