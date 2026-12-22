package main

import (
	"encoding/csv"
	"encoding/json"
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

type branchStatus struct {
	Branch   string `json:"branch"`
	Merged   bool   `json:"merged"`
	Upstream string `json:"upstream"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "分支状态筛选与 CSV 导出冒烟测试失败：%v\n", err)
		os.Exit(1)
	}
	fmt.Println("分支状态筛选与 CSV 导出冒烟测试通过：已验证真实 Git 分支、跟踪状态、HTTP 筛选和 CSV 内容。")
}

func run() error {
	temporaryRoot, err := os.MkdirTemp("", "branchdock-branch-status-")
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
	remote := filepath.Join(temporaryRoot, "origin.git")
	if err := createFixture(repository, remote, gitEnvironment); err != nil {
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

	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	baseURL := "http://" + listener.Addr().String()

	if err := assertJSONStatuses(client, baseURL, "merged", "all", []string{"main", "merged-branch"}); err != nil {
		return err
	}
	if err := assertJSONStatuses(client, baseURL, "unmerged", "all", []string{"unmerged-local", "unmerged-tracked"}); err != nil {
		return err
	}
	if err := assertJSONStatuses(client, baseURL, "all", "tracked", []string{"main", "unmerged-tracked"}); err != nil {
		return err
	}
	if err := assertJSONStatuses(client, baseURL, "all", "untracked", []string{"merged-branch", "unmerged-local"}); err != nil {
		return err
	}
	if err := assertCSVExport(client, baseURL); err != nil {
		return err
	}
	return nil
}

func createFixture(repository, remote string, environment []string) error {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return fmt.Errorf("创建临时 Git 仓库：%w", err)
	}
	if _, err := gitOutput(repository, environment, "init", "--quiet", "--initial-branch=main"); err != nil {
		return fmt.Errorf("初始化临时 Git 仓库：%w", err)
	}
	for _, args := range [][]string{
		{"config", "user.name", "Branchdock Branch Status Smoke"},
		{"config", "user.email", "branchdock-branch-status@example.invalid"},
		{"config", "commit.gpgsign", "false"},
	} {
		if _, err := gitOutput(repository, environment, args...); err != nil {
			return fmt.Errorf("配置临时 Git 仓库：%w", err)
		}
	}

	if err := writeCommit(repository, environment, "base.txt", "基线\n", "建立分支状态基线"); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(remote), 0o755); err != nil {
		return fmt.Errorf("创建临时远端目录：%w", err)
	}
	if _, err := gitOutput(filepath.Dir(remote), environment, "init", "--bare", "--quiet", remote); err != nil {
		return fmt.Errorf("创建本地 bare 远端：%w", err)
	}
	if _, err := gitOutput(repository, environment, "remote", "add", "origin", remote); err != nil {
		return fmt.Errorf("配置本地远端：%w", err)
	}
	if _, err := gitOutput(repository, environment, "push", "--quiet", "--set-upstream", "origin", "main"); err != nil {
		return fmt.Errorf("推送基准分支并建立跟踪关系：%w", err)
	}

	if _, err := gitOutput(repository, environment, "switch", "--quiet", "--create", "merged-branch"); err != nil {
		return fmt.Errorf("创建已合并分支：%w", err)
	}
	if err := writeCommit(repository, environment, "merged.txt", "已合并的提交\n", "添加将被合并的提交"); err != nil {
		return err
	}
	if _, err := gitOutput(repository, environment, "switch", "--quiet", "main"); err != nil {
		return fmt.Errorf("切回基准分支：%w", err)
	}
	if _, err := gitOutput(repository, environment, "merge", "--quiet", "--no-ff", "--no-edit", "merged-branch"); err != nil {
		return fmt.Errorf("将已合并分支合入基准分支：%w", err)
	}
	if _, err := gitOutput(repository, environment, "push", "--quiet", "origin", "main"); err != nil {
		return fmt.Errorf("更新远端基准分支：%w", err)
	}

	if _, err := gitOutput(repository, environment, "switch", "--quiet", "--create", "unmerged-tracked"); err != nil {
		return fmt.Errorf("创建已跟踪的未合并分支：%w", err)
	}
	if err := writeCommit(repository, environment, "tracked.txt", "远端跟踪分支的提交\n", "添加已跟踪分支提交"); err != nil {
		return err
	}
	if _, err := gitOutput(repository, environment, "push", "--quiet", "--set-upstream", "origin", "unmerged-tracked"); err != nil {
		return fmt.Errorf("推送未合并分支并建立跟踪关系：%w", err)
	}
	if _, err := gitOutput(repository, environment, "switch", "--quiet", "--create", "unmerged-local", "main"); err != nil {
		return fmt.Errorf("创建未跟踪的未合并分支：%w", err)
	}
	if err := writeCommit(repository, environment, "local.txt", "本地分支的提交\n", "添加未跟踪分支提交"); err != nil {
		return err
	}
	return nil
}

func writeCommit(repository string, environment []string, fileName, contents, message string) error {
	if err := os.WriteFile(filepath.Join(repository, fileName), []byte(contents), 0o644); err != nil {
		return fmt.Errorf("写入临时提交文件 %s：%w", fileName, err)
	}
	if _, err := gitOutput(repository, environment, "add", fileName); err != nil {
		return fmt.Errorf("暂存临时提交文件 %s：%w", fileName, err)
	}
	if _, err := gitOutput(repository, environment, "commit", "--quiet", "-m", message); err != nil {
		return fmt.Errorf("创建临时提交 %q：%w", message, err)
	}
	return nil
}

func assertJSONStatuses(client *http.Client, baseURL, merged, tracking string, expectedBranches []string) error {
	query := url.Values{
		"target":   {"main"},
		"merged":   {merged},
		"tracking": {tracking},
	}
	response, err := client.Get(baseURL + "/api/branches/status?" + query.Encode())
	if err != nil {
		return fmt.Errorf("请求分支状态筛选 merged=%s、tracking=%s：%w", merged, tracking, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		return fmt.Errorf("分支状态筛选 merged=%s、tracking=%s 返回 HTTP %d：%s", merged, tracking, response.StatusCode, strings.TrimSpace(string(body)))
	}
	var statuses []branchStatus
	if err := json.NewDecoder(response.Body).Decode(&statuses); err != nil {
		return fmt.Errorf("解析分支状态筛选 merged=%s、tracking=%s 的 JSON：%w", merged, tracking, err)
	}
	if err := assertBranches(statuses, expectedBranches); err != nil {
		return fmt.Errorf("分支状态筛选 merged=%s、tracking=%s：%w", merged, tracking, err)
	}
	for _, status := range statuses {
		if merged == "merged" && !status.Merged {
			return fmt.Errorf("已合并筛选包含未合并分支 %q", status.Branch)
		}
		if merged == "unmerged" && status.Merged {
			return fmt.Errorf("未合并筛选包含已合并分支 %q", status.Branch)
		}
		if tracking == "tracked" && status.Upstream == "" {
			return fmt.Errorf("已跟踪筛选中的分支 %q 没有 upstream", status.Branch)
		}
		if tracking == "untracked" && status.Upstream != "" {
			return fmt.Errorf("未跟踪筛选中的分支 %q 意外具有 upstream %q", status.Branch, status.Upstream)
		}
	}
	return nil
}

func assertBranches(statuses []branchStatus, expectedBranches []string) error {
	if len(statuses) != len(expectedBranches) {
		return fmt.Errorf("返回分支 = %v，期望 %v", branchNames(statuses), expectedBranches)
	}
	for index, expected := range expectedBranches {
		if statuses[index].Branch != expected {
			return fmt.Errorf("返回分支 = %v，期望 %v", branchNames(statuses), expectedBranches)
		}
	}
	return nil
}

func assertCSVExport(client *http.Client, baseURL string) error {
	query := url.Values{
		"target":   {"main"},
		"merged":   {"unmerged"},
		"tracking": {"tracked"},
		"format":   {"csv"},
	}
	response, err := client.Get(baseURL + "/api/branches/status?" + query.Encode())
	if err != nil {
		return fmt.Errorf("请求当前筛选条件的 CSV 导出：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		return fmt.Errorf("CSV 导出返回 HTTP %d：%s", response.StatusCode, strings.TrimSpace(string(body)))
	}
	if contentType := response.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/csv") {
		return fmt.Errorf("CSV 导出的 Content-Type = %q，期望 text/csv", contentType)
	}
	reader := csv.NewReader(response.Body)
	records, err := reader.ReadAll()
	if err != nil {
		return fmt.Errorf("解析 CSV 导出内容：%w", err)
	}
	if len(records) != 2 {
		return fmt.Errorf("CSV 导出包含 %d 条记录，期望 1 条表头和 1 条筛选结果", len(records))
	}
	header := records[0]
	columns := make(map[string]int, len(header))
	for index, name := range header {
		name = strings.TrimPrefix(name, "\ufeff")
		columns[name] = index
	}
	for _, required := range []string{"分支", "状态", "上游分支"} {
		if _, ok := columns[required]; !ok {
			return fmt.Errorf("CSV 表头缺少 %q 字段：%v", required, header)
		}
	}
	row := records[1]
	branch := csvValue(row, columns, "分支")
	if branch != "unmerged-tracked" {
		return fmt.Errorf("CSV 导出的分支 = %q，期望 unmerged-tracked", branch)
	}
	if mergeState := csvValue(row, columns, "状态"); mergeState != "未合并" {
		return fmt.Errorf("CSV 中分支 %q 的状态 = %q，期望未合并", branch, mergeState)
	}
	if upstream := csvValue(row, columns, "上游分支"); upstream != "origin/unmerged-tracked" {
		return fmt.Errorf("CSV 中分支 %q 的 upstream = %q，期望 origin/unmerged-tracked", branch, upstream)
	}
	return nil
}

func csvValue(record []string, columns map[string]int, name string) string {
	index, ok := columns[name]
	if !ok || index >= len(record) {
		return ""
	}
	return record[index]
}

func branchNames(statuses []branchStatus) []string {
	names := make([]string, 0, len(statuses))
	for _, status := range statuses {
		names = append(names, status.Branch)
	}
	return names
}

func isolatedGitEnvironment(globalConfig string) []string {
	blockedKeys := map[string]bool{
		"GIT_CONFIG_GLOBAL":   true,
		"GIT_CONFIG_NOSYSTEM": true,
		"GIT_TERMINAL_PROMPT": true,
		"GIT_DIR":             true,
		"GIT_WORK_TREE":       true,
		"GIT_INDEX_FILE":      true,
		"GIT_COMMON_DIR":      true,
		"GIT_NAMESPACE":       true,
		"GIT_CONFIG_COUNT":    true,
	}
	environment := make([]string, 0, len(os.Environ())+3)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if blockedKeys[key] || strings.HasPrefix(key, "GIT_CONFIG_KEY_") || strings.HasPrefix(key, "GIT_CONFIG_VALUE_") {
			continue
		}
		environment = append(environment, entry)
	}
	environment = append(environment,
		"GIT_CONFIG_GLOBAL="+globalConfig,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
	)
	return environment
}

func gitOutput(repository string, environment []string, args ...string) ([]byte, error) {
	commandArgs := append([]string{"-C", repository}, args...)
	command := exec.Command("git", commandArgs...)
	command.Env = environment
	output, err := command.CombinedOutput()
	if err != nil {
		if len(output) == 0 {
			return output, fmt.Errorf("Git %s：%w", strings.Join(args, " "), err)
		}
		return output, fmt.Errorf("Git %s：%w\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return output, nil
}
