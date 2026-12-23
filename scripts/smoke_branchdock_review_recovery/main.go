package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	reviewFile    = "docs/中文 评审 文件.md"
	reviewContext = "需要保留空格与中文路径。"
	reviewText    = "已确认批注使用完整文件路径保存。"
)

type comparisonFile struct {
	Path string `json:"path"`
}

type branchComparison struct {
	Base     string           `json:"base"`
	Target   string           `json:"target"`
	Files    []comparisonFile `json:"files"`
	Patch    string           `json:"patch"`
	ReadOnly bool             `json:"read_only"`
}

type reviewNote struct {
	Base    string `json:"base"`
	Target  string `json:"target"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Context string `json:"context"`
	Text    string `json:"text"`
}

type serverInstance struct {
	command *exec.Cmd
	done    chan struct{}
	waitErr error
	output  <-chan string
	stderr  *bytes.Buffer
	url     string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Branchdock 中文空格路径审阅恢复冒烟测试失败：", err)
		os.Exit(1)
	}
	fmt.Println("Branchdock 中文空格路径审阅恢复冒烟测试通过：已验证分支比较、批注保存、Markdown 导出及仓库内容只读。")
}

func run() error {
	temporaryRoot, err := os.MkdirTemp("", "branchdock-review-recovery-")
	if err != nil {
		return fmt.Errorf("创建临时目录：%w", err)
	}
	defer os.RemoveAll(temporaryRoot)

	globalConfig := filepath.Join(temporaryRoot, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return fmt.Errorf("创建隔离 Git 配置：%w", err)
	}
	for key, value := range map[string]string{
		"GIT_CONFIG_GLOBAL":   globalConfig,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0",
		"LC_ALL":              "C",
	} {
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("设置隔离 Git 环境 %s：%w", key, err)
		}
	}

	repository := filepath.Join(temporaryRoot, "repository")
	if err := createFixture(repository); err != nil {
		return err
	}
	initialContents, err := os.ReadFile(filepath.Join(repository, filepath.FromSlash(reviewFile)))
	if err != nil {
		return fmt.Errorf("读取提交后的审阅文件：%w", err)
	}
	initialStatus, err := gitOutput(repository, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return fmt.Errorf("记录比较前的 Git 状态：%w", err)
	}

	server, err := startServer(repository)
	if err != nil {
		return err
	}
	defer stopServer(server)

	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	if err := verifyUI(client, server.url); err != nil {
		return err
	}
	if err := verifyComparison(client, server.url); err != nil {
		return err
	}
	if err := saveReviewNote(client, server.url); err != nil {
		return err
	}
	if err := verifySavedReviewNote(client, server.url); err != nil {
		return err
	}
	if err := verifyMarkdownExport(client, server.url); err != nil {
		return err
	}
	if err := verifyRepositoryUnchanged(repository, initialContents, initialStatus); err != nil {
		return err
	}
	return nil
}

func createFixture(repository string) error {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return fmt.Errorf("创建临时 Git 仓库：%w", err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"config", "user.name", "Branchdock Review Recovery Smoke"},
		{"config", "user.email", "branchdock-review-recovery@example.invalid"},
		{"config", "commit.gpgsign", "false"},
	} {
		if _, err := gitOutput(repository, args...); err != nil {
			return fmt.Errorf("初始化临时 Git 仓库：%w", err)
		}
	}
	if err := writeFixtureFile(repository, "base.txt", "分支审阅路径恢复基线\n"); err != nil {
		return err
	}
	if _, err := gitOutput(repository, "add", "base.txt"); err != nil {
		return fmt.Errorf("暂存基线文件：%w", err)
	}
	if _, err := gitOutput(repository, "commit", "--quiet", "-m", "Create review recovery baseline"); err != nil {
		return fmt.Errorf("创建基线提交：%w", err)
	}
	if _, err := gitOutput(repository, "switch", "--quiet", "--create", "feature"); err != nil {
		return fmt.Errorf("创建 feature 分支：%w", err)
	}
	contents := "# 中文审阅文件\n" + reviewContext + "\n本行用于验证文件行级批注。\n"
	if err := writeFixtureFile(repository, reviewFile, contents); err != nil {
		return err
	}
	if _, err := gitOutput(repository, "add", "--", reviewFile); err != nil {
		return fmt.Errorf("暂存中文空格路径文件：%w", err)
	}
	if _, err := gitOutput(repository, "commit", "--quiet", "-m", "Add Chinese review path"); err != nil {
		return fmt.Errorf("创建 feature 分支提交：%w", err)
	}
	return nil
}

func writeFixtureFile(repository, name, contents string) error {
	path := filepath.Join(repository, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建临时文件目录 %s：%w", name, err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		return fmt.Errorf("写入临时文件 %s：%w", name, err)
	}
	return nil
}

func verifyUI(client *http.Client, baseURL string) error {
	status, body, err := request(client, http.MethodGet, baseURL+"/", nil)
	if err != nil {
		return fmt.Errorf("读取正式管理界面：%w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("正式管理界面返回 HTTP %d：%s", status, body)
	}
	for _, expected := range []string{"<title>Branchdock", "/api/worktrees/branch-diff", "/api/worktrees/branch-diff/review-notes", "/api/worktrees/branch-diff/review-notes/markdown"} {
		if !bytes.Contains(body, []byte(expected)) {
			return fmt.Errorf("正式管理界面缺少路径审阅 UI 标记 %q", expected)
		}
	}
	return nil
}

func verifyComparison(client *http.Client, baseURL string) error {
	query := url.Values{"base": {"main"}, "target": {"feature"}}
	status, body, err := request(client, http.MethodGet, baseURL+"/api/worktrees/branch-diff?"+query.Encode(), nil)
	if err != nil {
		return fmt.Errorf("比较 main 与 feature：%w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("分支比较返回 HTTP %d：%s", status, body)
	}
	var comparison branchComparison
	if err := json.Unmarshal(body, &comparison); err != nil {
		return fmt.Errorf("解析分支比较 JSON：%w\n%s", err, body)
	}
	if comparison.Base != "main" || comparison.Target != "feature" || !comparison.ReadOnly {
		return fmt.Errorf("分支比较返回 base=%q target=%q read_only=%t", comparison.Base, comparison.Target, comparison.ReadOnly)
	}
	for _, file := range comparison.Files {
		if file.Path == reviewFile {
			if !strings.Contains(comparison.Patch, reviewFile) || !strings.Contains(comparison.Patch, reviewContext) {
				return fmt.Errorf("分支比较补丁未保留文件路径或内容：%s", comparison.Patch)
			}
			return nil
		}
	}
	return fmt.Errorf("分支比较未返回完整文件路径 %q：%s", reviewFile, body)
}

func saveReviewNote(client *http.Client, baseURL string) error {
	note := reviewNote{
		Base:   "main",
		Target: "feature",
		File:   reviewFile,
		Line:   2,
		Text:   reviewText,
	}
	body, err := json.Marshal(note)
	if err != nil {
		return fmt.Errorf("编码路径审阅批注：%w", err)
	}
	status, responseBody, err := request(client, http.MethodPost, baseURL+"/api/worktrees/branch-diff/review-notes", body)
	if err != nil {
		return fmt.Errorf("保存中文空格路径审阅批注：%w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("保存路径审阅批注返回 HTTP %d：%s", status, responseBody)
	}
	var saved reviewNote
	if err := json.Unmarshal(responseBody, &saved); err != nil {
		return fmt.Errorf("解析已保存路径审阅批注：%w\n%s", err, responseBody)
	}
	if saved.File != reviewFile || saved.Line != note.Line || saved.Text != note.Text || saved.Context != reviewContext {
		return fmt.Errorf("已保存路径审阅批注 = %+v，预期文件 %q、第 %d 行及原始上下文", saved, reviewFile, note.Line)
	}
	return nil
}

func verifySavedReviewNote(client *http.Client, baseURL string) error {
	query := url.Values{"base": {"main"}, "target": {"feature"}}
	status, body, err := request(client, http.MethodGet, baseURL+"/api/worktrees/branch-diff/review-notes?"+query.Encode(), nil)
	if err != nil {
		return fmt.Errorf("读取已保存路径审阅批注：%w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("读取路径审阅批注返回 HTTP %d：%s", status, body)
	}
	var notes []reviewNote
	if err := json.Unmarshal(body, &notes); err != nil {
		return fmt.Errorf("解析路径审阅批注列表：%w\n%s", err, body)
	}
	if len(notes) != 1 || notes[0].File != reviewFile || notes[0].Line != 2 || notes[0].Text != reviewText || notes[0].Context != reviewContext {
		return fmt.Errorf("读取到的路径审阅批注 = %+v，未完整保留 Unicode 与空格路径", notes)
	}
	return nil
}

func verifyMarkdownExport(client *http.Client, baseURL string) error {
	query := url.Values{"base": {"main"}, "target": {"feature"}, "file_type": {"docs"}}
	status, body, err := request(client, http.MethodGet, baseURL+"/api/worktrees/branch-diff/review-notes/markdown?"+query.Encode(), nil)
	if err != nil {
		return fmt.Errorf("导出路径审阅 Markdown：%w", err)
	}
	markdown := string(body)
	if status != http.StatusOK {
		return fmt.Errorf("导出路径审阅 Markdown 返回 HTTP %d：%s", status, markdown)
	}
	for _, expected := range []string{reviewFile + ":2", reviewContext, reviewText, "main", "feature"} {
		if !strings.Contains(markdown, expected) {
			return fmt.Errorf("路径审阅 Markdown 缺少 %q：\n%s", expected, markdown)
		}
	}
	return nil
}

func verifyRepositoryUnchanged(repository string, initialContents []byte, initialStatus string) error {
	currentContents, err := os.ReadFile(filepath.Join(repository, filepath.FromSlash(reviewFile)))
	if err != nil {
		return fmt.Errorf("批注操作后读取审阅文件：%w", err)
	}
	if !bytes.Equal(currentContents, initialContents) {
		return fmt.Errorf("批注操作改写了源文件 %q", reviewFile)
	}
	currentStatus, err := gitOutput(repository, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return fmt.Errorf("读取批注操作后的 Git 状态：%w", err)
	}
	if currentStatus != initialStatus {
		return fmt.Errorf("批注操作改变了 Git 状态：比较前 %q，比较后 %q", initialStatus, currentStatus)
	}
	return nil
}

func request(client *http.Client, method, requestURL string, body []byte) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, requestURL, reader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	return response.StatusCode, responseBody, err
}

func gitOutput(repository string, args ...string) (string, error) {
	command := exec.Command("git", args...)
	command.Dir = repository
	output, err := command.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("git %s 失败：%w\n%s", strings.Join(args, " "), err, output)
	}
	return string(output), nil
}

func startServer(repository string) (*serverInstance, error) {
	moduleRoot, err := findModuleRoot()
	if err != nil {
		return nil, err
	}
	command := exec.Command("go", "run", ".", "web", "--root", repository, "--addr", "127.0.0.1:0")
	command.Dir = moduleRoot
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("读取正式 Web 服务启动输出：%w", err)
	}
	stderr := &bytes.Buffer{}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("启动正式 Web 服务：%w", err)
	}
	lines := make(chan string, 16)
	scanDone := make(chan error, 1)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		scanDone <- scanner.Err()
	}()
	instance := &serverInstance{command: command, done: make(chan struct{}), output: lines, stderr: stderr}
	go func() {
		scanErr := <-scanDone
		waitErr := command.Wait()
		if scanErr != nil {
			instance.waitErr = fmt.Errorf("读取正式 Web 服务启动输出：%w", scanErr)
		} else {
			instance.waitErr = waitErr
		}
		close(instance.done)
	}()
	if err := waitForStartup(instance); err != nil {
		_ = stopServer(instance)
		return nil, err
	}
	return instance, nil
}

func waitForStartup(instance *serverInstance) error {
	const startupPrefix = "工作区搜索网页已启动："
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case line, open := <-instance.output:
			if !open {
				return fmt.Errorf("正式 Web 服务未输出监听地址：%s", stderrText(instance.stderr))
			}
			if !strings.HasPrefix(line, startupPrefix) {
				continue
			}
			instance.url = strings.TrimSpace(strings.TrimPrefix(line, startupPrefix))
			if instance.url == "" {
				return errors.New("正式 Web 服务输出了空监听地址")
			}
			client := &http.Client{Timeout: time.Second}
			defer client.CloseIdleConnections()
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				response, err := client.Get(instance.url + "/")
				if err == nil {
					response.Body.Close()
					if response.StatusCode == http.StatusOK {
						return nil
					}
				}
				time.Sleep(20 * time.Millisecond)
			}
			return fmt.Errorf("正式 Web 服务无法接受请求：%s%s", instance.url, stderrText(instance.stderr))
		case <-instance.done:
			return fmt.Errorf("正式 Web 服务提前退出：%v%s", instance.waitErr, stderrText(instance.stderr))
		case <-timer.C:
			return fmt.Errorf("等待正式 Web 服务启动超时：%s", stderrText(instance.stderr))
		}
	}
}

func stopServer(instance *serverInstance) error {
	if instance == nil || instance.command == nil || instance.command.Process == nil {
		return nil
	}
	processGroup := -instance.command.Process.Pid
	if err := syscall.Kill(processGroup, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("停止正式 Web 服务：%w", err)
	}
	select {
	case <-instance.done:
	case <-time.After(5 * time.Second):
		if err := syscall.Kill(processGroup, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("强制停止正式 Web 服务：%w", err)
		}
		<-instance.done
	}
	return nil
}

func findModuleRoot() (string, error) {
	directory, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("读取当前目录：%w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return directory, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("检查 Go 模块目录：%w", err)
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return "", errors.New("找不到 Branchdock Go 模块根目录")
		}
		directory = parent
	}
}

func stderrText(stderr *bytes.Buffer) string {
	if stderr == nil || stderr.Len() == 0 {
		return ""
	}
	return "\n" + stderr.String()
}
