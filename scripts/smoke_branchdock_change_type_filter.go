//go:build smoke_branchdock_change_type_filter

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "分支差异文件类型筛选冒烟测试失败：", err)
		os.Exit(1)
	}
	fmt.Println("分支差异文件类型筛选冒烟测试通过。")
}

func run() error {
	workspace, err := os.MkdirTemp("", "branchdock-change-type-filter-")
	if err != nil {
		return fmt.Errorf("创建临时目录：%w", err)
	}
	defer os.RemoveAll(workspace)

	globalConfig := filepath.Join(workspace, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return fmt.Errorf("创建隔离 Git 配置：%w", err)
	}
	gitEnv := isolatedGitEnvironment(globalConfig)
	repository := filepath.Join(workspace, "repository")
	if err := createFixture(repository, gitEnv); err != nil {
		return err
	}

	filesByType := map[string]string{
		"code":   "src/main.go",
		"config": "config/app.yaml",
		"docs":   "docs/guide.md",
		"other":  "assets/logo.dat",
	}
	allOutput, err := runBranchDiff(repository, gitEnv, "")
	if err != nil {
		return fmt.Errorf("读取未筛选分支差异：%w", err)
	}
	if err := verifyOutput(allOutput, filesByType, "未筛选"); err != nil {
		return err
	}

	clearedOutput, err := runBranchDiff(repository, gitEnv, "all")
	if err != nil {
		return fmt.Errorf("清除文件类型筛选：%w", err)
	}
	if err := verifyOutput(clearedOutput, filesByType, "all"); err != nil {
		return err
	}

	for fileType, expectedPath := range filesByType {
		output, err := runBranchDiff(repository, gitEnv, fileType)
		if err != nil {
			return fmt.Errorf("筛选文件类型 %s：%w", fileType, err)
		}
		if !strings.Contains(output, "文件变化：4 个，+4 / -0") {
			return fmt.Errorf("筛选 %s 后摘要未保留原始统计：\n%s", fileType, output)
		}
		if !strings.Contains(output, expectedPath) {
			return fmt.Errorf("筛选 %s 后缺少预期文件 %s：\n%s", fileType, expectedPath, output)
		}
		for otherType, otherPath := range filesByType {
			if otherType != fileType && strings.Contains(output, otherPath) {
				return fmt.Errorf("筛选 %s 后仍包含 %s：\n%s", fileType, otherPath, output)
			}
		}
	}
	return nil
}

func createFixture(repository string, environment []string) error {
	if err := os.MkdirAll(repository, 0o755); err != nil {
		return fmt.Errorf("创建临时 Git 仓库：%w", err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"config", "user.name", "Branchdock Smoke Test"},
		{"config", "user.email", "branchdock-smoke@example.invalid"},
		{"config", "commit.gpgsign", "false"},
	} {
		if _, err := gitOutput(repository, environment, args...); err != nil {
			return fmt.Errorf("初始化临时 Git 仓库：%w", err)
		}
	}
	baseline := filepath.Join(repository, "baseline.txt")
	if err := os.WriteFile(baseline, []byte("baseline\n"), 0o644); err != nil {
		return fmt.Errorf("写入临时基线文件：%w", err)
	}
	if _, err := gitOutput(repository, environment, "add", "baseline.txt"); err != nil {
		return fmt.Errorf("暂存临时基线：%w", err)
	}
	if _, err := gitOutput(repository, environment, "commit", "--quiet", "-m", "建立冒烟测试基线"); err != nil {
		return fmt.Errorf("提交临时基线：%w", err)
	}
	if _, err := gitOutput(repository, environment, "switch", "--quiet", "--create", "feature/type-filter"); err != nil {
		return fmt.Errorf("创建临时目标分支：%w", err)
	}
	files := map[string]string{
		"src/main.go":     "package main\n",
		"config/app.yaml": "enabled: true\n",
		"docs/guide.md":   "# Guide\n",
		"assets/logo.dat": "binary-like asset\n",
	}
	for path, content := range files {
		fullPath := filepath.Join(repository, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			return fmt.Errorf("创建临时文件目录 %s：%w", path, err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
			return fmt.Errorf("写入临时文件 %s：%w", path, err)
		}
	}
	if _, err := gitOutput(repository, environment, "add", "--", "."); err != nil {
		return fmt.Errorf("暂存临时变更：%w", err)
	}
	if _, err := gitOutput(repository, environment, "commit", "--quiet", "-m", "新增文件类型筛选冒烟样例"); err != nil {
		return fmt.Errorf("提交临时变更：%w", err)
	}
	return nil
}

func runBranchDiff(repository string, environment []string, fileType string) (string, error) {
	args := []string{"run", "./cmd/branchdock", "branch-diff", "--repo", repository, "--base", "main", "--target", "feature/type-filter"}
	if fileType != "" {
		args = append(args, "--type", fileType)
	}
	output, err := runCommand(".", environment, "go", args...)
	if err != nil {
		return output, fmt.Errorf("go %s 失败：%w\n%s", strings.Join(args, " "), err, output)
	}
	return output, nil
}

func verifyOutput(output string, expected map[string]string, label string) error {
	if !strings.Contains(output, "文件变化：4 个，+4 / -0") {
		return fmt.Errorf("%s结果摘要不匹配：\n%s", label, output)
	}
	for _, path := range expected {
		if !strings.Contains(output, path) {
			return fmt.Errorf("%s结果缺少文件 %s：\n%s", label, path, output)
		}
	}
	return nil
}

func gitOutput(repository string, environment []string, args ...string) (string, error) {
	return runCommand(repository, environment, "git", args...)
}

func runCommand(directory string, environment []string, name string, args ...string) (string, error) {
	command := exec.Command(name, args...)
	command.Dir = directory
	command.Env = environment
	output, err := command.CombinedOutput()
	return string(output), err
}

func isolatedGitEnvironment(globalConfig string) []string {
	return append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+globalConfig,
		"GIT_TERMINAL_PROMPT=0",
		"LC_ALL=C",
	)
}
