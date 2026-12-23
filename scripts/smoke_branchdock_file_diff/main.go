package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
	"github.com/zhyzx35607/branchdock/internal/webui"
)

const (
	baseBranch   = "main"
	targetBranch = "feature/file-review"
	remoteURL    = "git@github.com:example/project.git"
)

type fileResult struct {
	Path        string `json:"path"`
	OldPath     string `json:"old_path"`
	Status      string `json:"status"`
	Type        string `json:"type"`
	Additions   int    `json:"additions"`
	Deletions   int    `json:"deletions"`
	ViewURL     string `json:"view_url"`
	ViewError   string `json:"view_error"`
	ViewCommand string `json:"view_command"`
	Diff        string `json:"diff"`
}

type diffResult struct {
	Base                       string       `json:"base"`
	Target                     string       `json:"target"`
	Files                      []fileResult `json:"files"`
	TotalFiles                 int          `json:"total_files"`
	Insertions                 int          `json:"insertions"`
	Deletions                  int          `json:"deletions"`
	Patch                      string       `json:"patch"`
	ReadOnly                   bool         `json:"read_only"`
	UncommittedChangesIncluded bool         `json:"uncommitted_changes_included"`
	CompareURL                 string       `json:"compare_url"`
	CompareError               string       `json:"compare_error"`
}

type reviewResult struct {
	Base       string       `json:"base"`
	Head       string       `json:"head"`
	Scope      string       `json:"scope"`
	Files      []fileResult `json:"files"`
	TotalFiles int          `json:"total_files"`
	Additions  int          `json:"additions"`
	Deletions  int          `json:"deletions"`
}

type fixture struct {
	repository string
	baseSHA    string
	targetSHA  string
	paths      []string
}

type snapshot map[string]string

func main() {
	if err := runSmoke(); err != nil {
		fmt.Fprintln(os.Stderr, "Branchdock 文件差异冒烟测试失败：", err)
		os.Exit(1)
	}
	fmt.Println("Branchdock 文件差异冒烟测试通过：两套 CLI、legacy Web、WebUI、文件筛选和仓库只读状态均已验证。")
}

func runSmoke() error {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("获取仓库目录：%w", err)
	}
	temporaryRoot, err := os.MkdirTemp(os.Getenv("TMPDIR"), "branchdock-file-diff-")
	if err != nil {
		return fmt.Errorf("创建临时目录：%w", err)
	}
	defer os.RemoveAll(temporaryRoot)
	globalConfig := filepath.Join(temporaryRoot, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return fmt.Errorf("创建隔离 Git 配置：%w", err)
	}
	setIsolatedGitEnvironment(globalConfig)

	rootCLI := filepath.Join(temporaryRoot, "branchdock-root")
	commandCLI := filepath.Join(temporaryRoot, "branchdock-command")
	for _, build := range []struct {
		name string
		path string
		dir  string
	}{
		{name: "根 CLI", path: rootCLI, dir: "."},
		{name: "cmd/branchdock CLI", path: commandCLI, dir: "./cmd/branchdock"},
	} {
		command := exec.Command("go", "build", "-o", build.path, build.dir)
		command.Dir = workingDirectory
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("构建%s失败：%w\n%s", build.name, err, strings.TrimSpace(string(output)))
		}
	}

	created, err := createFixture(filepath.Join(temporaryRoot, "repository"))
	if err != nil {
		return err
	}
	servers, err := startServers(created.repository)
	if err != nil {
		return err
	}
	defer servers.close()

	for _, cli := range []struct {
		name string
		path string
	}{{"根 CLI", rootCLI}, {"cmd/branchdock CLI", commandCLI}} {
		if err := exerciseCLI(cli.path, cli.name, created, cli.name == "cmd/branchdock CLI"); err != nil {
			return err
		}
		fmt.Printf("%s：通过\n", cli.name)
	}
	for _, server := range []struct {
		name string
		url  string
	}{{"legacy Web", servers.legacyURL}, {"WebUI", servers.webUIURL}} {
		if err := exerciseHTTP(server.url, server.name, created); err != nil {
			return err
		}
		fmt.Printf("%s：通过\n", server.name)
	}

	if _, err := gitOutput(created.repository, "remote", "remove", "origin"); err != nil {
		return fmt.Errorf("移除测试远程：%w", err)
	}
	for _, cli := range []struct {
		name string
		path string
	}{{"根 CLI", rootCLI}, {"cmd/branchdock CLI", commandCLI}} {
		if err := checkUnchanged(created.repository, cli.name+" 无远程链接", func() error {
			output, err := runCommand(cli.path, "branch-diff", created.repository,
				"--base", baseBranch, "--target", targetBranch)
			if err != nil {
				return err
			}
			if !strings.Contains(output, "仓库未配置远程仓库，无法生成 GitHub Compare 链接") || strings.Contains(output, "https://github.com/") {
				return fmt.Errorf("无远程 branch-diff 链接输出异常：%s", output)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	for _, server := range []struct {
		name string
		url  string
	}{{"legacy Web", servers.legacyURL}, {"WebUI", servers.webUIURL}} {
		if err := checkUnchanged(created.repository, server.name+" 无远程链接", func() error {
			result, err := getDiff(server.url, url.Values{"base": {baseBranch}, "target": {targetBranch}})
			if err != nil {
				return err
			}
			if result.CompareURL != "" || result.CompareError == "" {
				return fmt.Errorf("无远程 HTTP Compare 字段异常：url=%q error=%q", result.CompareURL, result.CompareError)
			}
			for _, file := range result.Files {
				if file.ViewURL != "" || file.ViewError == "" || file.ViewCommand == "" {
					return fmt.Errorf("无远程 HTTP 文件链接字段异常：%+v", file)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	fmt.Println("无远程仓库：通过")
	return nil
}

func setIsolatedGitEnvironment(globalConfig string) {
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if ok && strings.HasPrefix(key, "GIT_") {
			_ = os.Unsetenv(key)
		}
	}
	_ = os.Setenv("GIT_CONFIG_GLOBAL", globalConfig)
	_ = os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	_ = os.Setenv("GIT_TERMINAL_PROMPT", "0")
	_ = os.Setenv("GIT_OPTIONAL_LOCKS", "0")
	_ = os.Setenv("LC_ALL", "C")
}

func createFixture(repository string) (fixture, error) {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return fixture{}, fmt.Errorf("创建临时 Git 仓库：%w", err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=" + baseBranch},
		{"config", "user.name", "Branchdock File Diff Smoke"},
		{"config", "user.email", "branchdock-file-diff@example.invalid"},
		{"config", "commit.gpgsign", "false"},
		{"config", "core.hooksPath", "/dev/null"},
		{"config", "core.quotePath", "false"},
	} {
		if _, err := gitOutput(repository, args...); err != nil {
			return fixture{}, fmt.Errorf("初始化测试仓库：%w", err)
		}
	}
	baseFiles := map[string]string{
		"src/main.go":        "package main\n// MAIN_BASE\nfunc main() {}\n",
		"src/old.go":         "package old\n// OLD_FIRST\n// OLD_SECOND\n",
		"legacy/rename.txt":  "RENAME_KEEP_A\nRENAME_KEEP_B\nRENAME_KEEP_C\n",
		"web/client.TS":      "const client = \"CLIENT_BASE\";\n",
		"config/app.yaml":    "name: APP_BASE\n",
		"docs/readme.md":     "# README_BASE\n",
		"资料/说明 文档.md":        "# 中文文档基线\n",
		"dirty-unstaged.txt": "DIRTY_UNSTAGED_BASE\n",
		"dirty-staged.txt":   "DIRTY_STAGED_BASE\n",
	}
	for path, contents := range baseFiles {
		if err := writeFile(repository, path, contents); err != nil {
			return fixture{}, err
		}
	}
	if _, err := gitOutput(repository, "add", "--all"); err != nil {
		return fixture{}, fmt.Errorf("暂存基线文件：%w", err)
	}
	if _, err := gitOutput(repository, "commit", "--quiet", "-m", "建立分支差异基线"); err != nil {
		return fixture{}, fmt.Errorf("提交基线：%w", err)
	}
	baseSHA, err := gitOutput(repository, "rev-parse", "HEAD")
	if err != nil {
		return fixture{}, fmt.Errorf("读取基线提交：%w", err)
	}
	if _, err := gitOutput(repository, "switch", "--quiet", "-c", targetBranch); err != nil {
		return fixture{}, fmt.Errorf("创建目标分支：%w", err)
	}
	changes := map[string]string{
		"src/main.go":     "package main\n// MAIN_TARGET\nfunc main() {}\n",
		"web/client.TS":   "const client = \"CLIENT_TARGET\";\n",
		"config/app.yaml": "name: APP_TARGET\n",
		"docs/readme.md":  "# README_TARGET\n",
		"资料/说明 文档.md":     "# 中文文档更新\n",
		"src/new.go":      "package newfile\n// NEW_FIRST\n// NEW_SECOND\n",
	}
	for path, contents := range changes {
		if err := writeFile(repository, path, contents); err != nil {
			return fixture{}, err
		}
	}
	if err := os.Remove(filepath.Join(repository, "src", "old.go")); err != nil {
		return fixture{}, fmt.Errorf("删除测试文件：%w", err)
	}
	if err := os.MkdirAll(filepath.Join(repository, "src"), 0o755); err != nil {
		return fixture{}, err
	}
	if err := os.Rename(filepath.Join(repository, "legacy", "rename.txt"), filepath.Join(repository, "src", "renamed.go")); err != nil {
		return fixture{}, fmt.Errorf("重命名测试文件：%w", err)
	}
	if _, err := gitOutput(repository, "add", "--all"); err != nil {
		return fixture{}, fmt.Errorf("暂存目标分支文件：%w", err)
	}
	if _, err := gitOutput(repository, "commit", "--quiet", "-m", "新增多类文件差异"); err != nil {
		return fixture{}, fmt.Errorf("提交目标分支改动：%w", err)
	}
	targetSHA, err := gitOutput(repository, "rev-parse", "HEAD")
	if err != nil {
		return fixture{}, fmt.Errorf("读取目标提交：%w", err)
	}
	if _, err := gitOutput(repository, "remote", "add", "origin", remoteURL); err != nil {
		return fixture{}, fmt.Errorf("配置测试远程仓库：%w", err)
	}
	if err := writeFile(repository, "dirty-unstaged.txt", "DIRTY_UNSTAGED_WORKTREE\n"); err != nil {
		return fixture{}, err
	}
	if err := writeFile(repository, "dirty-staged.txt", "DIRTY_STAGED_WORKTREE\n"); err != nil {
		return fixture{}, err
	}
	if _, err := gitOutput(repository, "add", "dirty-staged.txt"); err != nil {
		return fixture{}, fmt.Errorf("暂存工作树测试改动：%w", err)
	}
	if err := writeFile(repository, "untracked.txt", "UNTRACKED_WORKTREE_CONTENT\n"); err != nil {
		return fixture{}, err
	}
	return fixture{
		repository: repository,
		baseSHA:    strings.TrimSpace(string(baseSHA)),
		targetSHA:  strings.TrimSpace(string(targetSHA)),
		paths: []string{
			"src/main.go", "src/new.go", "src/old.go", "src/renamed.go",
			"web/client.TS", "config/app.yaml", "docs/readme.md", "资料/说明 文档.md",
		},
	}, nil
}

func writeFile(repository, relativePath, contents string) error {
	path := filepath.Join(repository, filepath.FromSlash(relativePath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建 %s 目录：%w", relativePath, err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		return fmt.Errorf("写入 %s：%w", relativePath, err)
	}
	return nil
}

func exerciseCLI(binary, name string, created fixture, supportsReviewFilters bool) error {
	if err := checkUnchanged(created.repository, name+" branch-diff CLI", func() error {
		output, err := runCommand(binary, "branch-diff", created.repository, "--base", baseBranch, "--target", targetBranch)
		if err != nil {
			return err
		}
		return validateCLIDiff(output, created.paths, len(created.paths))
	}); err != nil {
		return err
	}
	if err := checkUnchanged(created.repository, name+" branch-review JSON", func() error {
		result, err := runReviewJSON(binary, created.repository, "--base", baseBranch, "--scope", "committed")
		if err != nil {
			return err
		}
		return validateReview(result, created.paths, name == "cmd/branchdock CLI")
	}); err != nil {
		return err
	}
	if supportsReviewFilters {
		if err := checkFiltersCLI(binary, name, created); err != nil {
			return err
		}
	}
	if err := checkUnchanged(created.repository, name+" 精确补丁", func() error {
		output, err := runCommand(binary, "branch-diff", created.repository,
			"--base", baseBranch, "--target", targetBranch, "--file", "资料/说明 文档.md")
		if err != nil {
			return err
		}
		if !strings.Contains(output, "资料/说明 文档.md") || !strings.Contains(output, "中文文档更新") {
			return fmt.Errorf("精确文件补丁缺少中文路径或目标内容：%s", output)
		}
		if strings.Contains(output, "MAIN_TARGET") || strings.Contains(output, "CLIENT_TARGET") {
			return fmt.Errorf("精确文件补丁包含其他文件内容：%s", output)
		}
		return nil
	}); err != nil {
		return err
	}
	return checkUnchanged(created.repository, name+" 未提交审阅", func() error {
		result, err := runReviewJSON(binary, created.repository, "--base", baseBranch, "--scope", "uncommitted")
		if err != nil {
			return err
		}
		if len(result.Files) != 3 || result.TotalFiles != 3 {
			return fmt.Errorf("uncommitted 文件数错误：total_files=%d files=%+v", result.TotalFiles, result.Files)
		}
		commands := 0
		untrackedFound := false
		for _, file := range result.Files {
			if file.Path == "untracked.txt" {
				untrackedFound = true
				if !strings.Contains(file.ViewCommand, "diff --no-index") || !strings.Contains(file.ViewCommand, "/dev/null") || !strings.Contains(file.ViewCommand, "untracked.txt") {
					return fmt.Errorf("未跟踪文件命令不正确：%q", file.ViewCommand)
				}
			}
			if supportsReviewFilters && file.ViewCommand != "" {
				commands++
			}
		}
		if !untrackedFound || (supportsReviewFilters && commands != 3) {
			return fmt.Errorf("uncommitted 文件链接或命令缺失：%+v", result.Files)
		}
		return nil
	})
}

func checkFiltersCLI(binary, name string, created fixture) error {
	filters := [][]string{
		{"--file-path", "src/main.go", "--file-path", "docs/readme.md"},
		{"--extension", ".GO", "--extension", "md"},
		{"--file-path", "src/", "--file-path", "资料/", "--extension", "go", "--extension", "md", "--type", "code"},
		{"--file-path", "SRC/"},
	}
	expectedCounts := []int{2, 6, 4, 0}
	reviewFilters := [][]string{
		{"--file-path", "src/main.go", "--file-path", "docs/readme.md"},
		{"--extension", ".GO", "--extension", "md"},
		{"--file-path", "src/", "--file-path", "docs/", "--file-path", "资料/", "--extension", "go", "--extension", "md"},
		{"--file-path", "SRC/"},
	}
	reviewExpectedCounts := []int{2, 6, 6, 0}
	for index, filter := range filters {
		if err := checkUnchanged(created.repository, fmt.Sprintf("%s branch-diff 筛选 %d", name, index+1), func() error {
			args := append([]string{"--base", baseBranch, "--target", targetBranch}, filter...)
			output, err := runCommand(binary, "branch-diff", created.repository, args...)
			if err != nil {
				return err
			}
			return validateCLIFileFilter(output, expectedCounts[index], len(created.paths))
		}); err != nil {
			return err
		}
		if err := checkUnchanged(created.repository, fmt.Sprintf("%s branch-review 筛选 %d", name, index+1), func() error {
			args := append([]string{"--base", baseBranch, "--scope", "committed"}, reviewFilters[index]...)
			result, err := runReviewJSON(binary, created.repository, args...)
			if err != nil {
				return err
			}
			if result.TotalFiles != len(created.paths) || len(result.Files) != reviewExpectedCounts[index] {
				return fmt.Errorf("review 筛选结果为 total_files=%d files=%d，期望 %d/%d", result.TotalFiles, len(result.Files), len(created.paths), reviewExpectedCounts[index])
			}
			if index == 3 && (result.Additions != 0 || result.Deletions != 0) {
				return fmt.Errorf("无匹配审阅仍包含行统计：+%d -%d", result.Additions, result.Deletions)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return checkUnchanged(created.repository, name+" Markdown 筛选", func() error {
		output, err := runCommand(binary, "branch-diff", created.repository,
			"--base", baseBranch, "--target", targetBranch,
			"--file-path", "资料/", "--extension", "md", "--format", "markdown")
		if err != nil {
			return err
		}
		if !strings.Contains(output, "资料/说明 文档.md") || strings.Contains(output, "src/main.go") {
			return fmt.Errorf("Markdown 筛选内容错误：%s", output)
		}
		return nil
	})
}

func exerciseHTTP(baseURL, name string, created fixture) error {
	diffQuery := url.Values{"base": {baseBranch}, "target": {targetBranch}}
	if name == "legacy Web" {
		diffQuery.Set("path", created.repository)
	}
	if err := checkUnchanged(created.repository, name+" branch-diff", func() error {
		result, err := getDiff(baseURL, diffQuery)
		if err != nil {
			return err
		}
		return validateDiff(result, created.paths, true)
	}); err != nil {
		return err
	}
	if name == "legacy Web" {
		if err := checkUnchanged(created.repository, name+" branch-review", func() error {
			query := url.Values{"path": {created.repository}, "base": {baseBranch}, "scope": {"committed"}}
			result, err := getReview(baseURL, query)
			if err != nil {
				return err
			}
			return validateReview(result, created.paths, true)
		}); err != nil {
			return err
		}
	}
	filters := [][]string{
		{"file_path", "src/main.go", "file_path", "docs/readme.md"},
		{"extension", ".GO", "extension", "md"},
		{"file_path", "src/", "file_path", "资料/", "extension", "go", "extension", "md", "file_type", "code"},
		{"file_path", "SRC/"},
	}
	expectedCounts := []int{2, 6, 4, 0}
	for index, entries := range filters {
		query := url.Values{}
		for field := 0; field < len(entries); field += 2 {
			query.Add(entries[field], entries[field+1])
		}
		for key, values := range diffQuery {
			for _, value := range values {
				query.Add(key, value)
			}
		}
		if err := checkUnchanged(created.repository, fmt.Sprintf("%s HTTP 筛选 %d", name, index+1), func() error {
			result, err := getDiff(baseURL, query)
			if err != nil {
				return err
			}
			return validateFilteredDiff(result, expectedCounts[index], len(created.paths))
		}); err != nil {
			return err
		}
		if name == "legacy Web" {
			query = url.Values{"path": {created.repository}, "base": {baseBranch}, "scope": {"committed"}}
			for field := 0; field < len(entries); field += 2 {
				query.Add(entries[field], entries[field+1])
			}
			if err := checkUnchanged(created.repository, fmt.Sprintf("%s HTTP review 筛选 %d", name, index+1), func() error {
				result, err := getReview(baseURL, query)
				if err != nil {
					return err
				}
				if result.TotalFiles != len(created.paths) || len(result.Files) != expectedCounts[index] {
					return fmt.Errorf("HTTP review 筛选结果为 total_files=%d files=%d，期望 %d/%d", result.TotalFiles, len(result.Files), len(created.paths), expectedCounts[index])
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateDiff(result diffResult, expectedPaths []string, checkLinks bool) error {
	if result.TotalFiles != len(expectedPaths) || len(result.Files) != len(expectedPaths) {
		return fmt.Errorf("branch-diff 文件数错误：total_files=%d files=%d，期望 %d", result.TotalFiles, len(result.Files), len(expectedPaths))
	}
	if !result.ReadOnly || result.UncommittedChangesIncluded {
		return fmt.Errorf("branch-diff 只读元数据错误：read_only=%t uncommitted_changes_included=%t", result.ReadOnly, result.UncommittedChangesIncluded)
	}
	if result.Insertions != 8 || result.Deletions != 8 {
		return fmt.Errorf("branch-diff 行数错误：+%d -%d，期望 +8/-8", result.Insertions, result.Deletions)
	}
	files := make(map[string]fileResult, len(result.Files))
	for _, file := range result.Files {
		files[file.Path] = file
	}
	for _, path := range expectedPaths {
		if _, ok := files[path]; !ok {
			return fmt.Errorf("branch-diff 缺少文件 %q", path)
		}
	}
	deleted := files["src/old.go"]
	renamed := files["src/renamed.go"]
	if deleted.Status != "删除" || renamed.Status != "重命名" || renamed.OldPath != "legacy/rename.txt" {
		return fmt.Errorf("删除或重命名状态错误：删除=%+v 重命名=%+v", deleted, renamed)
	}
	if checkLinks {
		for _, file := range result.Files {
			if !strings.HasPrefix(file.ViewURL, "https://github.com/example/project/compare/main...feature/file-review#diff-") || file.ViewCommand == "" || file.ViewError != "" {
				return fmt.Errorf("GitHub 文件链接或本地命令异常：%+v", file)
			}
		}
	}
	return nil
}

func validateFilteredDiff(result diffResult, expectedCount, originalCount int) error {
	if result.TotalFiles != originalCount || len(result.Files) != expectedCount {
		return fmt.Errorf("branch-diff 筛选文件数错误：total_files=%d files=%d，期望 %d/%d", result.TotalFiles, len(result.Files), originalCount, expectedCount)
	}
	if expectedCount == 0 && (result.Insertions != 0 || result.Deletions != 0 || strings.TrimSpace(result.Patch) != "") {
		return fmt.Errorf("无匹配 branch-diff 仍包含补丁或行数：+%d -%d patch=%q", result.Insertions, result.Deletions, result.Patch)
	}
	return nil
}

func validateCLIDiff(output string, expectedPaths []string, expectedCount int) error {
	fileCount, additions, deletions, err := parseCLIFileSummary(output)
	if err != nil {
		return err
	}
	if fileCount != expectedCount || additions != 8 || deletions != 8 {
		return fmt.Errorf("branch-diff CLI 行统计错误：%d 个，+%d / -%d，期望 %d 个，+8 / -8", fileCount, additions, deletions, expectedCount)
	}
	paths := cliFilePaths(output)
	if len(paths) != expectedCount {
		return fmt.Errorf("branch-diff CLI 文件清单包含 %d 个文件，期望 %d：%v", len(paths), expectedCount, paths)
	}
	for _, path := range expectedPaths {
		if _, ok := paths[path]; !ok {
			return fmt.Errorf("branch-diff CLI 文件清单缺少 %q", path)
		}
	}
	return nil
}

func validateCLIFileFilter(output string, expectedCount, originalCount int) error {
	overallFileCount, _, _, err := parseCLIFileSummary(output)
	if err != nil {
		return err
	}
	if overallFileCount != originalCount {
		return fmt.Errorf("branch-diff CLI 整体摘要包含 %d 个文件，期望 %d", overallFileCount, originalCount)
	}
	fileCount, additions, deletions, err := parseCLIFileSummaryWithPrefix(output, "筛选后变化：")
	if err != nil {
		return err
	}
	if fileCount != expectedCount {
		return fmt.Errorf("branch-diff CLI 筛选行统计包含 %d 个文件，期望 %d", fileCount, expectedCount)
	}
	filterSummary := fmt.Sprintf("筛选结果：%d/%d 个文件", expectedCount, originalCount)
	if !strings.Contains(output, filterSummary) {
		return fmt.Errorf("branch-diff CLI 筛选摘要缺少 %q：%s", filterSummary, output)
	}
	paths := cliFilePaths(output)
	if len(paths) != expectedCount {
		return fmt.Errorf("branch-diff CLI 筛选清单包含 %d 个文件，期望 %d：%v", len(paths), expectedCount, paths)
	}
	if expectedCount == 0 && (additions != 0 || deletions != 0 || !strings.Contains(output, "文件清单：无匹配文件。")) {
		return fmt.Errorf("无匹配 branch-diff CLI 仍包含行数或文件清单：+%d / -%d\n%s", additions, deletions, output)
	}
	return nil
}

func parseCLIFileSummary(output string) (fileCount, additions, deletions int, err error) {
	return parseCLIFileSummaryWithPrefix(output, "文件变化：")
}

func parseCLIFileSummaryWithPrefix(output, prefix string) (fileCount, additions, deletions int, err error) {
	for _, line := range strings.Split(output, "\n") {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		countText, remaining, ok := strings.Cut(strings.TrimPrefix(line, prefix), " 个，+")
		if !ok {
			break
		}
		additionText, deletionText, ok := strings.Cut(remaining, " / -")
		if !ok {
			break
		}
		fileCount, err = strconv.Atoi(countText)
		if err != nil {
			break
		}
		additions, err = strconv.Atoi(additionText)
		if err != nil {
			break
		}
		deletions, err = strconv.Atoi(strings.TrimSpace(deletionText))
		if err != nil {
			break
		}
		return fileCount, additions, deletions, nil
	}
	return 0, 0, 0, fmt.Errorf("branch-diff CLI 输出缺少可识别的 %s 摘要：%s", prefix, output)
}

func cliFilePaths(output string) map[string]struct{} {
	paths := make(map[string]struct{})
	for _, line := range strings.Split(output, "\n") {
		if !strings.HasPrefix(line, "  [") {
			continue
		}
		_, file, ok := strings.Cut(strings.TrimPrefix(line, "  ["), "] ")
		if !ok {
			continue
		}
		path, _, ok := strings.Cut(file, "（")
		if !ok {
			continue
		}
		paths[strings.TrimSpace(path)] = struct{}{}
	}
	return paths
}

func validateReview(result reviewResult, expectedPaths []string, committed bool) error {
	if result.TotalFiles != len(expectedPaths) || len(result.Files) != len(expectedPaths) || result.Scope != "committed" {
		return fmt.Errorf("branch-review 文件数或范围错误：total_files=%d files=%d scope=%q，期望 %d committed", result.TotalFiles, len(result.Files), result.Scope, len(expectedPaths))
	}
	files := make(map[string]fileResult, len(result.Files))
	for _, file := range result.Files {
		files[file.Path] = file
	}
	for _, path := range expectedPaths {
		if _, ok := files[path]; !ok {
			return fmt.Errorf("branch-review 缺少文件 %q", path)
		}
	}
	if committed {
		for _, file := range result.Files {
			if !strings.HasPrefix(file.ViewURL, "https://github.com/example/project/compare/main...HEAD#diff-") || file.ViewError != "" || file.ViewCommand == "" {
				return fmt.Errorf("branch-review 文件链接或本地命令异常：%+v", file)
			}
		}
	}
	return nil
}

func runReviewJSON(binary, repository string, args ...string) (reviewResult, error) {
	commandArgs := []string{"branch-review", "--repo", repository}
	commandArgs = append(commandArgs, args...)
	commandArgs = append(commandArgs, "--json")
	output, err := runProcess(binary, commandArgs...)
	if err != nil {
		return reviewResult{}, err
	}
	var result reviewResult
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		return reviewResult{}, fmt.Errorf("解析 branch-review JSON：%w\n%s", err, strings.TrimSpace(output))
	}
	return result, nil
}

func runCommand(binary, commandName, repository string, args ...string) (string, error) {
	commandArgs := []string{commandName, "--repo", repository}
	commandArgs = append(commandArgs, args...)
	return runProcess(binary, commandArgs...)
}

func runProcess(binary string, args ...string) (string, error) {
	command := exec.Command(binary, args...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return "", fmt.Errorf("执行 %s 失败：%w\n%s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()+stdout.String()))
	}
	return stdout.String() + stderr.String(), nil
}

type runningServers struct {
	legacyURL string
	webUIURL  string
	servers   []*http.Server
	listeners []net.Listener
}

func (servers *runningServers) close() {
	for _, server := range servers.servers {
		_ = server.Close()
	}
	for _, listener := range servers.listeners {
		_ = listener.Close()
	}
}

func startServers(repository string) (runningServers, error) {
	legacyRepo, err := gitrepo.Open(repository)
	if err != nil {
		return runningServers{}, fmt.Errorf("打开 legacy Web 仓库：%w", err)
	}
	legacyListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return runningServers{}, fmt.Errorf("监听 legacy Web：%w", err)
	}
	legacyServer := &http.Server{Handler: web.New(legacyRepo)}
	go func() { _ = legacyServer.Serve(legacyListener) }()

	ui, err := webui.New(repository)
	if err != nil {
		_ = legacyServer.Close()
		_ = legacyListener.Close()
		return runningServers{}, fmt.Errorf("创建 WebUI：%w", err)
	}
	uiListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = legacyServer.Close()
		_ = legacyListener.Close()
		return runningServers{}, fmt.Errorf("监听 WebUI：%w", err)
	}
	go func() { _ = ui.Serve(uiListener) }()
	servers := runningServers{
		legacyURL: "http://" + legacyListener.Addr().String(),
		webUIURL:  "http://" + uiListener.Addr().String(),
		servers:   []*http.Server{legacyServer},
		listeners: []net.Listener{legacyListener, uiListener},
	}
	for _, address := range []string{servers.legacyURL, servers.webUIURL} {
		if err := waitForHTTP(address + "/"); err != nil {
			servers.close()
			return runningServers{}, err
		}
	}
	return servers, nil
}

func waitForHTTP(endpoint string) error {
	client := &http.Client{Timeout: time.Second}
	defer client.CloseIdleConnections()
	for attempt := 0; attempt < 50; attempt++ {
		response, err := client.Get(endpoint)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode >= 200 && response.StatusCode < 500 {
				return nil
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("HTTP 服务未就绪：%s", endpoint)
}

func getDiff(baseURL string, query url.Values) (diffResult, error) {
	if query.Get("path") == "" {
		query.Set("path", ".")
	}
	result := diffResult{}
	if err := getJSON(baseURL+"/api/worktrees/branch-diff?"+query.Encode(), &result); err != nil {
		return diffResult{}, err
	}
	return result, nil
}

func getReview(baseURL string, query url.Values) (reviewResult, error) {
	result := reviewResult{}
	if err := getJSON(baseURL+"/api/worktrees/review?"+query.Encode(), &result); err != nil {
		return reviewResult{}, err
	}
	return result, nil
}

func getJSON(endpoint string, result any) error {
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Get(endpoint)
	if err != nil {
		return fmt.Errorf("请求 %s：%w", endpoint, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("读取 %s 响应：%w", endpoint, err)
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("请求 %s 返回 HTTP %d：%s", endpoint, response.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, result); err != nil {
		return fmt.Errorf("解析 %s 响应：%w\n%s", endpoint, err, strings.TrimSpace(string(body)))
	}
	return nil
}

func gitOutput(repository string, arguments ...string) ([]byte, error) {
	command := exec.Command("git", arguments...)
	command.Dir = repository
	output, err := command.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("git %s：%w\n%s", strings.Join(arguments, " "), err, strings.TrimSpace(string(output)))
	}
	return output, nil
}

func checkUnchanged(repository, operation string, run func() error) error {
	before, err := takeSnapshot(repository)
	if err != nil {
		return fmt.Errorf("%s 前读取仓库快照：%w", operation, err)
	}
	if err := run(); err != nil {
		return fmt.Errorf("%s：%w", operation, err)
	}
	after, err := takeSnapshot(repository)
	if err != nil {
		return fmt.Errorf("%s 后读取仓库快照：%w", operation, err)
	}
	if differences := snapshotDifferences(before, after); len(differences) > 0 {
		return fmt.Errorf("%s 修改了 Git 仓库状态：%s", operation, strings.Join(differences, ", "))
	}
	return nil
}

func takeSnapshot(repository string) (snapshot, error) {
	result := snapshot{}
	for _, item := range []struct {
		key  string
		args []string
	}{
		{"HEAD", []string{"symbolic-ref", "--quiet", "HEAD"}},
		{"HEAD commit", []string{"rev-parse", "HEAD"}},
		{"refs", []string{"for-each-ref", "--format=%(refname) %(objectname) %(symref)"}},
		{"status", []string{"status", "--porcelain=v1", "--untracked-files=all", "-z"}},
		{"staged diff", []string{"diff", "--cached", "--binary"}},
		{"worktree diff", []string{"diff", "--binary"}},
	} {
		output, err := gitOutput(repository, item.args...)
		if err != nil {
			return nil, fmt.Errorf("读取 %s：%w", item.key, err)
		}
		result["git "+item.key] = digest(output)
	}
	gitDirectoryOutput, err := gitOutput(repository, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return nil, fmt.Errorf("读取 Git 目录：%w", err)
	}
	gitDirectory := strings.TrimSpace(string(gitDirectoryOutput))
	if err := filepath.WalkDir(gitDirectory, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(gitDirectory, path)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		value := info.Mode().String()
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			value += "\x00" + link
		} else if info.Mode().IsRegular() {
			contents, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			value += "\x00" + digest(contents)
		}
		result["git-file:"+filepath.ToSlash(relative)] = value
		return nil
	}); err != nil {
		return nil, fmt.Errorf("遍历 Git 元数据：%w", err)
	}
	if err := filepath.WalkDir(repository, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == repository {
			return nil
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		relative, err := filepath.Rel(repository, path)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		value := info.Mode().String()
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			value += "\x00" + link
		} else if info.Mode().IsRegular() {
			contents, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			value += "\x00" + digest(contents)
		}
		result["worktree:"+filepath.ToSlash(relative)] = value
		return nil
	}); err != nil {
		return nil, fmt.Errorf("遍历工作树：%w", err)
	}
	return result, nil
}

func snapshotDifferences(before, after snapshot) []string {
	keys := make(map[string]struct{}, len(before)+len(after))
	for key := range before {
		keys[key] = struct{}{}
	}
	for key := range after {
		keys[key] = struct{}{}
	}
	differences := make([]string, 0)
	for key := range keys {
		if before[key] != after[key] {
			differences = append(differences, key)
		}
	}
	sort.Strings(differences)
	return differences
}

func digest(contents []byte) string {
	hash := sha256.Sum256(contents)
	return hex.EncodeToString(hash[:])
}
