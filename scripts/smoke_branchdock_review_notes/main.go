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
	documentationFile = "docs/review.md"
	codeFile          = "src/review.go"
	featureCommit     = "Add feature review files"
	lineContext       = "line-level context anchor"
	fileNoteText      = "included file-level note"
	initialLineNote   = "initial line-level note"
	lineNoteText      = "edited line-level note"
	excludedNoteText  = "excluded code-file note"
)

type reviewNote struct {
	Base    string `json:"base"`
	Target  string `json:"target"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Context string `json:"context,omitempty"`
	Text    string `json:"text"`
}

type serverInstance struct {
	command *exec.Cmd
	done    chan error
	output  <-chan string
	stderr  *bytes.Buffer
	url     string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Branchdock 分支审阅批注冒烟测试失败：", err)
		os.Exit(1)
	}
	fmt.Println("Branchdock 分支审阅批注冒烟测试通过：已验证正式 CLI 服务、批注新增编辑及持久化、按文件筛选的 Markdown 导出。")
}

func run() error {
	temporaryRoot, err := os.MkdirTemp("", "branchdock-review-notes-")
	if err != nil {
		return fmt.Errorf("创建临时目录：%w", err)
	}
	defer os.RemoveAll(temporaryRoot)

	globalConfig := filepath.Join(temporaryRoot, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return fmt.Errorf("创建隔离 Git 配置：%w", err)
	}
	if err := setGitEnvironment(temporaryRoot, globalConfig); err != nil {
		return err
	}

	repository := filepath.Join(temporaryRoot, "repository")
	commitHash, err := createFixture(repository)
	if err != nil {
		return err
	}

	activeServer, err := startServer(repository)
	if err != nil {
		return err
	}
	defer func() {
		if activeServer != nil {
			_ = stopServer(activeServer)
		}
	}()

	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	if err := verifyFormalUI(client, activeServer.url); err != nil {
		return err
	}

	query := url.Values{
		"base":   {"main"},
		"target": {"feature"},
	}
	notesURL := activeServer.url + "/api/worktrees/branch-diff/review-notes"
	for _, note := range []reviewNote{
		{Base: "main", Target: "feature", File: documentationFile, Text: fileNoteText},
		{Base: "main", Target: "feature", File: documentationFile, Line: 2, Text: initialLineNote},
		{Base: "main", Target: "feature", File: codeFile, Line: 1, Text: excludedNoteText},
	} {
		if err := postNote(client, notesURL, note); err != nil {
			return err
		}
	}
	if err := postNote(client, notesURL, reviewNote{Base: "main", Target: "feature", File: documentationFile, Line: 2, Text: lineNoteText}); err != nil {
		return fmt.Errorf("编辑行级审阅批注：%w", err)
	}

	if err := stopServer(activeServer); err != nil {
		activeServer = nil
		return err
	}
	activeServer = nil

	activeServer, err = startServer(repository)
	if err != nil {
		return err
	}
	notesURL = activeServer.url + "/api/worktrees/branch-diff/review-notes"

	status, body, err := request(client, http.MethodGet, notesURL+"?"+query.Encode(), nil)
	if err != nil {
		return fmt.Errorf("重新加载 handler 后读取审阅批注：%w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("重新加载 handler 后读取审阅批注返回 %d：%s", status, body)
	}
	if err := verifyPersistedNotes(body); err != nil {
		return err
	}

	query.Set("file_type", "docs")
	markdownURL := activeServer.url + "/api/worktrees/branch-diff/review-notes/markdown?" + query.Encode()
	status, body, err = request(client, http.MethodGet, markdownURL, nil)
	if err != nil {
		return fmt.Errorf("导出按文件筛选的 Markdown：%w", err)
	}
	markdown := string(body)
	if status != http.StatusOK {
		return fmt.Errorf("导出按文件筛选的 Markdown 返回 %d：%s", status, markdown)
	}
	if err := verifyMarkdown(markdown, commitHash); err != nil {
		return err
	}
	return nil
}

func setGitEnvironment(temporaryRoot, globalConfig string) error {
	for key, value := range map[string]string{
		"GIT_CONFIG_GLOBAL":   globalConfig,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0",
		"LC_ALL":              "C",
		"HOME":                temporaryRoot,
		"XDG_CONFIG_HOME":     temporaryRoot,
	} {
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("设置隔离 Git 环境 %s：%w", key, err)
		}
	}
	return nil
}

func createFixture(repository string) (string, error) {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return "", fmt.Errorf("创建临时 Git 仓库：%w", err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"config", "user.name", "Branchdock Review Notes Smoke"},
		{"config", "user.email", "branchdock-review-notes@example.invalid"},
		{"config", "commit.gpgsign", "false"},
	} {
		if _, err := gitOutput(repository, args...); err != nil {
			return "", fmt.Errorf("初始化临时 Git 仓库：%w", err)
		}
	}
	if err := writeFixtureFile(repository, "base.txt", "review notes smoke baseline\n"); err != nil {
		return "", err
	}
	if _, err := gitOutput(repository, "add", "base.txt"); err != nil {
		return "", fmt.Errorf("暂存基线文件：%w", err)
	}
	if _, err := gitOutput(repository, "commit", "--quiet", "-m", "Create review notes baseline"); err != nil {
		return "", fmt.Errorf("创建基线提交：%w", err)
	}
	if _, err := gitOutput(repository, "switch", "--quiet", "--create", "feature"); err != nil {
		return "", fmt.Errorf("创建 feature 分支：%w", err)
	}
	if err := writeFixtureFile(repository, documentationFile, "# Review notes\n"+lineContext+"\nDocumentation body.\n"); err != nil {
		return "", err
	}
	if err := writeFixtureFile(repository, codeFile, "package review\n\nfunc Check() bool { return true }\n"); err != nil {
		return "", err
	}
	if _, err := gitOutput(repository, "add", documentationFile, codeFile); err != nil {
		return "", fmt.Errorf("暂存 feature 分支文件：%w", err)
	}
	if _, err := gitOutput(repository, "commit", "--quiet", "-m", featureCommit); err != nil {
		return "", fmt.Errorf("创建 feature 分支提交：%w", err)
	}
	commitHash, err := gitOutput(repository, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("读取 feature 提交 ID：%w", err)
	}
	return strings.TrimSpace(commitHash), nil
}

func writeFixtureFile(repository, name, contents string) error {
	path := filepath.Join(repository, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建临时文件目录 %s：%w", name, err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		return fmt.Errorf("写入临时文件 %s：%w", name, err)
	}
	return nil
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
		return nil, fmt.Errorf("读取 branchdock web 启动日志：%w", err)
	}
	stderr := &bytes.Buffer{}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("启动 branchdock web：%w", err)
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
	instance := &serverInstance{command: command, done: make(chan error, 1), output: lines, stderr: stderr}
	go func() {
		scanErr := <-scanDone
		waitErr := command.Wait()
		if scanErr != nil {
			instance.done <- fmt.Errorf("读取 branchdock web 启动日志：%w", scanErr)
			return
		}
		instance.done <- waitErr
	}()
	if err := waitForStartup(instance); err != nil {
		return nil, err
	}
	return instance, nil
}

func stopServer(instance *serverInstance) error {
	if instance == nil {
		return nil
	}
	if instance.command == nil || instance.command.Process == nil {
		return nil
	}
	processGroup := -instance.command.Process.Pid
	if err := syscall.Kill(processGroup, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("停止 branchdock web：%w", err)
	}
	select {
	case <-instance.done:
	case <-time.After(5 * time.Second):
		if err := syscall.Kill(processGroup, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("强制停止 branchdock web：%w", err)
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

func waitForStartup(instance *serverInstance) error {
	const startupPrefix = "工作区搜索网页已启动："
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case line, open := <-instance.output:
			if !open {
				select {
				case err := <-instance.done:
					return fmt.Errorf("branchdock web 提前退出：%s%s", err, stderrSuffix(instance.stderr))
				case <-timer.C:
					return fmt.Errorf("branchdock web 未输出监听地址：%s", instance.stderr.String())
				}
			}
			if strings.HasPrefix(line, startupPrefix) {
				instance.url = strings.TrimSpace(strings.TrimPrefix(line, startupPrefix))
				if instance.url == "" {
					_ = stopServer(instance)
					return errors.New("branchdock web 输出了空监听地址")
				}
				if err := waitUntilReady(instance); err != nil {
					return err
				}
				return nil
			}
		case err := <-instance.done:
			return fmt.Errorf("branchdock web 提前退出：%s%s", err, stderrSuffix(instance.stderr))
		case <-timer.C:
			_ = stopServer(instance)
			return fmt.Errorf("等待 branchdock web 启动超时：%s", instance.stderr.String())
		}
	}
}

func waitUntilReady(instance *serverInstance) error {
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
	_ = stopServer(instance)
	return fmt.Errorf("branchdock web 未能接受 HTTP 请求：%s%s", instance.url, stderrSuffix(instance.stderr))
}

func stderrSuffix(stderr *bytes.Buffer) string {
	if stderr == nil || stderr.Len() == 0 {
		return ""
	}
	return "\n" + stderr.String()
}

func verifyFormalUI(client *http.Client, baseURL string) error {
	status, body, err := request(client, http.MethodGet, baseURL+"/", nil)
	if err != nil {
		return fmt.Errorf("GET 正式管理界面：%w", err)
	}
	if status != http.StatusOK || !bytes.Contains(body, []byte("<title>Branchdock")) {
		return fmt.Errorf("正式管理界面返回 %d 或缺少 Branchdock 页面标识", status)
	}
	for _, expected := range []string{"/api/worktrees/branch-diff/review-notes", "/api/worktrees/branch-diff/review-notes/markdown", "review-note"} {
		if !bytes.Contains(body, []byte(expected)) {
			return fmt.Errorf("正式管理界面缺少审阅批注 UI 标记 %q", expected)
		}
	}
	return nil
}

func postNote(client *http.Client, notesURL string, note reviewNote) error {
	body, err := json.Marshal(note)
	if err != nil {
		return fmt.Errorf("编码审阅批注 %q：%w", note.Text, err)
	}
	status, responseBody, err := request(client, http.MethodPost, notesURL, body)
	if err != nil {
		return fmt.Errorf("提交审阅批注 %q：%w", note.Text, err)
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return fmt.Errorf("提交审阅批注 %q 返回 %d：%s", note.Text, status, responseBody)
	}
	return nil
}

func request(client *http.Client, method, requestURL string, body []byte) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequest(method, requestURL, reader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return response.StatusCode, nil, err
	}
	return response.StatusCode, responseBody, nil
}

func verifyPersistedNotes(body []byte) error {
	var notes []reviewNote
	if err := json.Unmarshal(body, &notes); err != nil {
		return fmt.Errorf("重新加载 handler 后的审阅批注响应不是有效 JSON：%w\n%s", err, body)
	}
	if len(notes) != 3 {
		return fmt.Errorf("重新加载 handler 后读取到 %d 条审阅批注，预期 3 条：%s", len(notes), body)
	}
	byLocation := make(map[string]reviewNote, len(notes))
	for _, note := range notes {
		byLocation[fmt.Sprintf("%s:%d", note.File, note.Line)] = note
	}
	for _, expected := range []reviewNote{
		{Base: "main", Target: "feature", File: documentationFile, Text: fileNoteText},
		{Base: "main", Target: "feature", File: documentationFile, Line: 2, Context: lineContext, Text: lineNoteText},
		{Base: "main", Target: "feature", File: codeFile, Line: 1, Text: excludedNoteText},
	} {
		actual, ok := byLocation[fmt.Sprintf("%s:%d", expected.File, expected.Line)]
		if !ok || actual.Base != expected.Base || actual.Target != expected.Target || actual.Text != expected.Text || (expected.Context != "" && actual.Context != expected.Context) {
			return fmt.Errorf("重新加载 handler 后批注 %s:%d = %+v，预期 %+v", expected.File, expected.Line, actual, expected)
		}
	}
	return nil
}

func verifyMarkdown(markdown string, commitHash string) error {
	for _, expected := range []string{
		"main",
		"feature",
		featureCommit,
		documentationFile,
		documentationFile + ":2",
		lineContext,
		fileNoteText,
		lineNoteText,
	} {
		if !strings.Contains(markdown, expected) {
			return fmt.Errorf("按文件筛选的 Markdown 缺少 %q：\n%s", expected, markdown)
		}
	}
	if !strings.Contains(markdown, commitHash) && !strings.Contains(markdown, commitHash[:12]) {
		return fmt.Errorf("按文件筛选的 Markdown 缺少 feature 提交 %s：\n%s", commitHash, markdown)
	}
	if !containsLineTwo(markdown) {
		return fmt.Errorf("按文件筛选的 Markdown 缺少第 2 行批注位置：\n%s", markdown)
	}
	if strings.Contains(markdown, excludedNoteText) {
		return fmt.Errorf("按文件类型筛选的 Markdown 混入未选代码文件批注：\n%s", markdown)
	}
	if strings.Contains(markdown, codeFile) {
		return fmt.Errorf("按文件类型筛选的 Markdown 混入未选代码文件：\n%s", markdown)
	}
	return nil
}

func containsLineTwo(markdown string) bool {
	for _, marker := range []string{"第 2 行", "line 2", "Line 2", documentationFile + ":2", documentationFile + "#L2", "L2", "| 2 |"} {
		if strings.Contains(markdown, marker) {
			return true
		}
	}
	return false
}
