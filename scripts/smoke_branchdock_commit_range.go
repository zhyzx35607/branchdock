//go:build smoke_branchdock_commit_range

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
	"github.com/zhyzx35607/branchdock/internal/webui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "提交范围评审冒烟测试失败：", err)
		os.Exit(1)
	}
	fmt.Println("提交范围评审 HTTP 冒烟测试通过。")
}

func run() error {
	temporaryRoot, err := os.MkdirTemp("", "branchdock-commit-range-")
	if err != nil {
		return fmt.Errorf("创建临时目录：%w", err)
	}
	defer os.RemoveAll(temporaryRoot)

	globalConfig := filepath.Join(temporaryRoot, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return fmt.Errorf("创建隔离 Git 配置：%w", err)
	}
	gitEnv := isolatedGitEnvironment(globalConfig)
	repository := filepath.Join(temporaryRoot, "repository")
	commits, err := createFixture(repository, gitEnv)
	if err != nil {
		return err
	}

	server, err := webui.New(repository)
	if err != nil {
		return fmt.Errorf("创建 WebUI 服务：%w", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("监听临时 loopback 地址：%w", err)
	}
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- server.Serve(listener)
	}()
	defer func() {
		_ = listener.Close()
		<-serveDone
	}()

	baseURL := "http://" + listener.Addr().String()
	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	if err := waitForServer(client, baseURL, 10*time.Second); err != nil {
		return err
	}
	if err := verifyPage(client, baseURL); err != nil {
		return err
	}
	if err := verifyCommitList(client, baseURL, commits); err != nil {
		return err
	}
	if err := verifyCommitRange(client, baseURL, commits); err != nil {
		return err
	}
	return nil
}

type fixtureCommits struct {
	root     string
	first    string
	second   string
	excluded string
}

func createFixture(repository string, environment []string) (fixtureCommits, error) {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return fixtureCommits{}, fmt.Errorf("创建临时 Git 仓库：%w", err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"config", "user.name", "Branchdock Smoke Test"},
		{"config", "user.email", "branchdock-smoke@example.invalid"},
		{"config", "commit.gpgsign", "false"},
	} {
		if _, err := gitOutput(repository, environment, args...); err != nil {
			return fixtureCommits{}, fmt.Errorf("初始化临时 Git 仓库：%w", err)
		}
	}

	fixture := fixtureCommits{}
	steps := []struct {
		path    string
		content string
		message string
		hash    *string
	}{
		{path: "base.txt", content: "提交范围冒烟测试基线\n", message: "基线：建立提交范围评审起点", hash: &fixture.root},
		{path: "first.txt", content: "第一项选中提交内容\n", message: "提交范围：新增甲文件", hash: &fixture.first},
		{path: "second.txt", content: "第二项选中提交内容\n", message: "提交范围：新增乙文件", hash: &fixture.second},
		{path: "excluded.txt", content: "范围之外的提交内容\n", message: "提交范围：新增范围外文件", hash: &fixture.excluded},
	}
	for _, step := range steps {
		if err := os.WriteFile(filepath.Join(repository, step.path), []byte(step.content), 0o644); err != nil {
			return fixtureCommits{}, fmt.Errorf("写入临时提交文件 %s：%w", step.path, err)
		}
		for _, args := range [][]string{{"add", step.path}, {"commit", "--quiet", "-m", step.message}, {"rev-parse", "HEAD"}} {
			output, err := gitOutput(repository, environment, args...)
			if err != nil {
				return fixtureCommits{}, fmt.Errorf("创建临时提交 %q：%w", step.message, err)
			}
			if args[0] == "rev-parse" {
				*step.hash = strings.TrimSpace(string(output))
			}
		}
	}
	return fixture, nil
}

func verifyPage(client *http.Client, baseURL string) error {
	page, status, err := getURL(client, baseURL+"/")
	if err != nil {
		return fmt.Errorf("读取 WebUI 页面：%w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("WebUI 页面返回 HTTP %d", status)
	}
	for _, expected := range []string{"提交范围评审", `id="commit-range-form"`} {
		if !strings.Contains(string(page), expected) {
			return fmt.Errorf("WebUI 页面缺少 %q", expected)
		}
	}
	return nil
}

func verifyCommitList(client *http.Client, baseURL string, fixture fixtureCommits) error {
	query := url.Values{"ref": {"main"}}
	body, status, err := getURL(client, baseURL+"/api/worktrees/commit-range/commits?"+query.Encode())
	if err != nil {
		return fmt.Errorf("读取提交列表 API：%w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("提交列表 API 返回 HTTP %d：%s", status, body)
	}
	var commits []branch_diff.Commit
	if err := json.Unmarshal(body, &commits); err != nil {
		return fmt.Errorf("解析提交列表 API：%w", err)
	}
	expectedHashes := []string{fixture.excluded, fixture.second, fixture.first, fixture.root}
	if len(commits) != len(expectedHashes) {
		return fmt.Errorf("提交列表包含 %d 条记录，预期 %d 条", len(commits), len(expectedHashes))
	}
	for index, expectedHash := range expectedHashes {
		if commits[index].Hash != expectedHash {
			return fmt.Errorf("提交列表第 %d 条记录为 %s，预期 %s", index+1, commits[index].Hash, expectedHash)
		}
	}
	return nil
}

func verifyCommitRange(client *http.Client, baseURL string, fixture fixtureCommits) error {
	query := url.Values{"start": {fixture.first}, "end": {fixture.second}}
	body, status, err := getURL(client, baseURL+"/api/worktrees/commit-range?"+query.Encode())
	if err != nil {
		return fmt.Errorf("读取提交范围 API：%w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("提交范围 API 返回 HTTP %d：%s", status, body)
	}
	var result branch_diff.CommitRangeResult
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("解析提交范围 API：%w", err)
	}
	if len(result.Commits) != 2 || result.Commits[0].Hash != fixture.first || result.Commits[1].Hash != fixture.second {
		return fmt.Errorf("提交范围未按时序仅返回甲、乙两个选中提交：%+v", result.Commits)
	}
	if result.Start.Hash != fixture.first || result.End.Hash != fixture.second {
		return fmt.Errorf("提交范围端点不匹配：start=%s end=%s", result.Start.Hash, result.End.Hash)
	}
	wantFiles := []string{"first.txt", "second.txt"}
	gotFiles := make([]string, 0, len(result.Files))
	for _, file := range result.Files {
		gotFiles = append(gotFiles, file.Path)
		if file.Additions == 0 {
			return fmt.Errorf("文件 %s 缺少新增行统计", file.Path)
		}
	}
	if !reflect.DeepEqual(gotFiles, wantFiles) {
		return fmt.Errorf("提交范围文件为 %v，预期 %v", gotFiles, wantFiles)
	}
	for _, expected := range []string{"first.txt", "second.txt", "第一项选中提交内容", "第二项选中提交内容"} {
		if !strings.Contains(result.Patch, expected) {
			return fmt.Errorf("提交范围补丁缺少 %q", expected)
		}
	}
	if strings.Contains(result.Patch, "excluded.txt") || strings.Contains(result.Patch, "范围之外的提交内容") {
		return errors.New("提交范围补丁包含结束提交之后的范围外文件")
	}
	return nil
}

func waitForServer(client *http.Client, baseURL string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		response, err := client.Get(baseURL + "/")
		if err == nil {
			_, _ = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return nil
			}
			lastErr = fmt.Errorf("HTTP %d", response.StatusCode)
		} else {
			lastErr = err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("等待 WebUI 服务启动超时：%w", lastErr)
}

func getURL(client *http.Client, target string) ([]byte, int, error) {
	response, err := client.Get(target)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, response.StatusCode, err
	}
	return body, response.StatusCode, nil
}

func isolatedGitEnvironment(globalConfig string) []string {
	keys := map[string]string{
		"GIT_CONFIG_GLOBAL":   globalConfig,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0",
		"LC_ALL":              "C",
	}
	environment := make([]string, 0, len(os.Environ())+len(keys))
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if _, overridden := keys[key]; ok && overridden {
			continue
		}
		environment = append(environment, entry)
	}
	for key, value := range keys {
		environment = append(environment, key+"="+value)
	}
	return environment
}

func gitOutput(repository string, environment []string, args ...string) ([]byte, error) {
	commandArgs := append([]string{"-C", repository}, args...)
	command := exec.Command("git", commandArgs...)
	command.Env = environment
	output, err := command.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("git %s：%w\n%s", strings.Join(args, " "), err, output)
	}
	return output, nil
}
