package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhyzx35607/branchdock/internal/webui"
)

type fixtureCommits struct {
	first    string
	second   string
	excluded string
}

const (
	firstSubject    = `离线报告：新增 <script>提交</script> & 文件`
	secondSubject   = "离线报告：新增审阅说明"
	excludedSubject = "范围外提交，不应导出"
	firstFile       = "unsafe.html"
	secondFile      = "review.md"
	firstContent    = `<script>alert("文件")</script> & unsafe` + "\n"
	secondContent   = "第二项差异 & <tag>\n"
	excludedContent = "范围外内容\n"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "离线 HTML 审阅报告浏览器冒烟测试失败：", err)
		os.Exit(1)
	}
	fmt.Println("离线 HTML 审阅报告浏览器冒烟测试通过：已用真实 Chrome 导出并在 WebUI 停止后通过 file:// 离线打开验证。")
}

func run() error {
	temporaryRoot, err := os.MkdirTemp("", "branchdock-offline-review-")
	if err != nil {
		return fmt.Errorf("创建临时目录：%w", err)
	}
	defer os.RemoveAll(temporaryRoot)

	globalConfig := filepath.Join(temporaryRoot, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return fmt.Errorf("创建隔离 Git 配置：%w", err)
	}
	gitEnvironment := isolatedGitEnvironment(globalConfig)
	repository := filepath.Join(temporaryRoot, "repository")
	commits, err := createFixture(repository, gitEnvironment)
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
	serverStopped := false
	defer func() {
		if !serverStopped {
			_ = listener.Close()
			<-serveDone
		}
	}()

	baseURL := "http://" + listener.Addr().String()
	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	if err := waitForServer(client, baseURL, 10*time.Second); err != nil {
		return err
	}

	reportPath := filepath.Join(temporaryRoot, "提交范围审阅报告.html")
	if err := runBrowser("online", baseURL, reportPath, commits); err != nil {
		return err
	}
	stopErr := stopServer(listener, serveDone)
	serverStopped = true
	if stopErr != nil {
		return stopErr
	}
	if err := runBrowser("offline", "", reportPath, commits); err != nil {
		return err
	}
	return nil
}

func createFixture(repository string, environment []string) (fixtureCommits, error) {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return fixtureCommits{}, fmt.Errorf("创建临时 Git 仓库：%w", err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"config", "user.name", "Branchdock Offline Review Smoke"},
		{"config", "user.email", "branchdock-offline-review@example.invalid"},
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
		{path: "base.txt", content: "离线报告冒烟测试基线\n", message: "离线报告：建立基线", hash: nil},
		{path: firstFile, content: firstContent, message: firstSubject, hash: &fixture.first},
		{path: secondFile, content: secondContent, message: secondSubject, hash: &fixture.second},
		{path: "excluded.txt", content: excludedContent, message: excludedSubject, hash: &fixture.excluded},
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
			if args[0] == "rev-parse" && step.hash != nil {
				*step.hash = strings.TrimSpace(string(output))
			}
		}
	}
	return fixture, nil
}

func runBrowser(mode, baseURL, reportPath string, fixture fixtureCommits) error {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("获取当前工作目录：%w", err)
	}
	script := filepath.Join(workingDirectory, "scripts", "smoke_branchdock_offline_review", "browser_smoke.py")
	arguments := []string{
		script,
		"--mode", mode,
		"--report-path", reportPath,
		"--start", fixture.first,
		"--end", fixture.second,
		"--expected-subject", firstSubject,
		"--expected-file", firstFile,
		"--expected-content", strings.TrimSuffix(firstContent, "\n"),
		"--expected-second-file", secondFile,
		"--expected-second-content", strings.TrimSuffix(secondContent, "\n"),
		"--excluded-file", "excluded.txt",
		"--excluded-subject", excludedSubject,
	}
	if baseURL != "" {
		arguments = append(arguments, "--base-url", baseURL)
	}
	if mode == "offline" {
		if screenshotPath := os.Getenv("BRANCHDOCK_OFFLINE_REVIEW_SCREENSHOT"); screenshotPath != "" {
			absoluteScreenshotPath, err := filepath.Abs(screenshotPath)
			if err != nil {
				return fmt.Errorf("resolve offline report screenshot path: %w", err)
			}
			arguments = append(arguments, "--screenshot-path", absoluteScreenshotPath)
		}
	}
	command := exec.Command("python3", arguments...)
	command.Dir = filepath.Dir(reportPath)
	command.Env = make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if ok && key == "TMPDIR" {
			continue
		}
		command.Env = append(command.Env, entry)
	}
	command.Env = append(command.Env, "TMPDIR=.")
	output, err := command.CombinedOutput()
	if len(output) > 0 {
		fmt.Print(string(output))
	}
	if err != nil {
		return fmt.Errorf("运行真实浏览器 %s 阶段：%w", mode, err)
	}
	return nil
}

func stopServer(listener net.Listener, serveDone <-chan error) error {
	fmt.Println("正在停止 WebUI 监听器")
	closeErr := listener.Close()
	fmt.Println("WebUI 监听器已关闭，等待服务协程")
	serveErr := <-serveDone
	fmt.Println("WebUI 服务协程已退出")
	if closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
		return fmt.Errorf("停止 WebUI 监听器：%w", closeErr)
	}
	if serveErr != nil && !errors.Is(serveErr, net.ErrClosed) && !errors.Is(serveErr, http.ErrServerClosed) {
		return fmt.Errorf("停止 WebUI 服务：%w", serveErr)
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
