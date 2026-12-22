package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhyzx35607/branchdock/internal/webui"
)

type reviewCase struct {
	branch  string
	file    string
	message string
	content string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "CI 恢复后的分支审阅冒烟测试失败：", err)
		os.Exit(1)
	}
	fmt.Println("CI 恢复后的分支审阅验证通过：真实 CLI 和 Web Markdown 下载对多个目标分支返回独立结果且不改动仓库状态。")
}

func run() error {
	workspace, err := os.MkdirTemp("", "branchdock-ci-recovery-review-")
	if err != nil {
		return fmt.Errorf("创建临时目录：%w", err)
	}
	defer os.RemoveAll(workspace)

	repository := filepath.Join(workspace, "repository")
	if err := os.Mkdir(repository, 0o755); err != nil {
		return fmt.Errorf("创建临时仓库：%w", err)
	}
	git := func(args ...string) (string, error) {
		return runCommand(repository, "git", args...)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"config", "user.name", "Branchdock CI Recovery Smoke"},
		{"config", "user.email", "branchdock-ci-recovery@example.invalid"},
		{"config", "commit.gpgsign", "false"},
	} {
		if _, err := git(args...); err != nil {
			return fmt.Errorf("初始化临时仓库：%w", err)
		}
	}
	if err := writeCommit(repository, git, "shared.txt", "共同基线\n", "建立共同基线"); err != nil {
		return err
	}

	reviews := []reviewCase{
		{branch: "feature/alpha", file: "alpha.txt", message: "功能：新增甲分支说明", content: "甲分支改动\n"},
		{branch: "feature/beta", file: "beta.txt", message: "功能：新增乙分支说明", content: "乙分支改动\n"},
	}
	for _, review := range reviews {
		if _, err := git("switch", "--quiet", "--create", review.branch, "main"); err != nil {
			return fmt.Errorf("创建目标分支 %s：%w", review.branch, err)
		}
		if err := writeCommit(repository, git, review.file, review.content, review.message); err != nil {
			return err
		}
	}
	if _, err := git("switch", "--quiet", "main"); err != nil {
		return fmt.Errorf("切回共同基线分支：%w", err)
	}

	cliPath := filepath.Join(workspace, "branchdock")
	if _, err := runCommand(".", "go", "build", "-o", cliPath, "./cmd/branchdock"); err != nil {
		return fmt.Errorf("构建正式 CLI：%w", err)
	}
	server, err := webui.New(repository)
	if err != nil {
		return fmt.Errorf("创建真实临时仓库的 Web 服务：%w", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("监听临时 Web 端口：%w", err)
	}
	defer listener.Close()
	go server.Serve(listener)
	webURL := "http://" + listener.Addr().String()
	if err := verifyMarkdownDownload(webURL, reviews); err != nil {
		return err
	}

	initialState, err := repositoryState(git)
	if err != nil {
		return err
	}
	for _, review := range []reviewCase{reviews[0], reviews[1], reviews[0]} {
		args := []string{"branch-diff", "--repo", repository, "--base", "main", "--target", review.branch}
		output, err := runCommand(".", cliPath, args...)
		if err != nil {
			return fmt.Errorf("审阅目标分支 %s：%w", review.branch, err)
		}
		for _, expected := range []string{review.message, "[新增] " + review.file, "提交数：1"} {
			if !strings.Contains(output, expected) {
				return fmt.Errorf("审阅 %s 时缺少 %q：\n%s", review.branch, expected, output)
			}
		}
		for _, other := range reviews {
			if other.branch != review.branch && (strings.Contains(output, other.message) || strings.Contains(output, other.file)) {
				return fmt.Errorf("审阅 %s 时混入另一分支 %s 的结果：\n%s", review.branch, other.branch, output)
			}
		}
		currentState, err := repositoryState(git)
		if err != nil {
			return err
		}
		if currentState != initialState {
			return fmt.Errorf("审阅 %s 改变了仓库状态：\n审阅前：%s\n审阅后：%s", review.branch, initialState, currentState)
		}
		displayArgs := []string{"branch-diff", "--repo", "<临时仓库>", "--base", "main", "--target", review.branch}
		fmt.Printf("真实 CLI 命令：branchdock %s\n%s", strings.Join(displayArgs, " "), output)
		if err := verifyMarkdownReport(webURL, review, reviews); err != nil {
			return err
		}
	}
	return nil
}

func verifyMarkdownDownload(webURL string, reviews []reviewCase) error {
	client := &http.Client{Timeout: 5 * time.Second}
	pageResponse, err := client.Get(webURL + "/")
	if err != nil {
		return fmt.Errorf("读取真实分支审阅页面：%w", err)
	}
	page, readErr := io.ReadAll(pageResponse.Body)
	pageResponse.Body.Close()
	if readErr != nil {
		return fmt.Errorf("读取真实分支审阅页面内容：%w", readErr)
	}
	if pageResponse.StatusCode != http.StatusOK {
		return fmt.Errorf("真实分支审阅页面返回 HTTP %d", pageResponse.StatusCode)
	}
	if !strings.Contains(string(page), "/api/worktrees/branch-diff/markdown?' + query") {
		return fmt.Errorf("真实分支审阅页面未将 Markdown 下载链接绑定到当前比较查询")
	}
	fmt.Println("真实 Web 页面 GET /：200，Markdown 下载链接绑定当前比较查询。")
	for _, review := range reviews {
		if err := verifyMarkdownReport(webURL, review, reviews); err != nil {
			return err
		}
	}
	return nil
}

func verifyMarkdownReport(webURL string, review reviewCase, reviews []reviewCase) error {
	query := url.Values{"base": {"main"}, "target": {review.branch}}
	requestURL := webURL + "/api/worktrees/branch-diff/markdown?" + query.Encode()
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Get(requestURL)
	if err != nil {
		return fmt.Errorf("下载 %s 分支 Markdown 报告：%w", review.branch, err)
	}
	report, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil {
		return fmt.Errorf("读取 %s 分支 Markdown 报告：%w", review.branch, readErr)
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 %s 分支 Markdown 报告返回 HTTP %d：%s", review.branch, response.StatusCode, report)
	}
	if got := response.Header.Get("Content-Type"); got != "text/markdown; charset=utf-8" {
		return fmt.Errorf("%s 分支 Markdown 类型为 %q", review.branch, got)
	}
	if got := response.Header.Get("Content-Disposition"); got != `attachment; filename="branch-diff.md"` {
		return fmt.Errorf("%s 分支 Markdown 下载文件名为 %q", review.branch, got)
	}
	for _, expected := range []string{review.branch, review.file, review.message} {
		if !strings.Contains(string(report), expected) {
			return fmt.Errorf("%s 分支 Markdown 报告缺少 %q：\n%s", review.branch, expected, report)
		}
	}
	for _, other := range reviews {
		if other.branch != review.branch && (strings.Contains(string(report), other.message) || strings.Contains(string(report), other.file)) {
			return fmt.Errorf("%s 分支 Markdown 报告混入另一分支 %s 的内容", review.branch, other.branch)
		}
	}
	displayPath := "/api/worktrees/branch-diff/markdown?" + query.Encode()
	fmt.Printf("真实 Web 下载：GET <loopback>%s => HTTP %d，含 %s 与 %s，未混入其他分支。\n", displayPath, response.StatusCode, review.branch, review.file)
	return nil
}

func writeCommit(repository string, git func(...string) (string, error), name, content, message string) error {
	if err := os.WriteFile(filepath.Join(repository, name), []byte(content), 0o644); err != nil {
		return fmt.Errorf("写入临时文件 %s：%w", name, err)
	}
	if _, err := git("add", name); err != nil {
		return fmt.Errorf("暂存临时文件 %s：%w", name, err)
	}
	if _, err := git("commit", "--quiet", "-m", message); err != nil {
		return fmt.Errorf("创建临时提交 %q：%w", message, err)
	}
	return nil
}

func repositoryState(git func(...string) (string, error)) (string, error) {
	status, err := git("status", "--porcelain=v2", "--branch")
	if err != nil {
		return "", fmt.Errorf("读取仓库状态：%w", err)
	}
	refs, err := git("show-ref", "--heads")
	if err != nil {
		return "", fmt.Errorf("读取本地分支引用：%w", err)
	}
	return status + refs, nil
}

func runCommand(directory, name string, args ...string) (string, error) {
	command := exec.Command(name, args...)
	command.Dir = directory
	command.Env = isolatedEnvironment()
	output, err := command.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("%s %s 失败：%w\n%s", name, strings.Join(args, " "), err, output)
	}
	return string(output), nil
}

func isolatedEnvironment() []string {
	settings := map[string]string{
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0",
		"LC_ALL":              "C",
	}
	environment := make([]string, 0, len(os.Environ())+len(settings))
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if _, replaced := settings[key]; ok && replaced {
			continue
		}
		environment = append(environment, entry)
	}
	for key, value := range settings {
		environment = append(environment, key+"="+value)
	}
	return environment
}
