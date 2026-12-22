//go:build smoke_branchdock_branch_review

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
		fmt.Fprintln(os.Stderr, "分支审阅冒烟测试失败：", err)
		os.Exit(1)
	}
}

func run() error {
	workspace, err := os.MkdirTemp("", "branchdock-branch-review-")
	if err != nil {
		return fmt.Errorf("创建临时目录：%w", err)
	}
	defer os.RemoveAll(workspace)

	repository := filepath.Join(workspace, "repository")
	if err := os.Mkdir(repository, 0o755); err != nil {
		return fmt.Errorf("创建示例仓库：%w", err)
	}

	git := func(args ...string) (string, error) {
		return runCommand(repository, "git", args...)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"config", "user.name", "Branchdock Smoke Test"},
		{"config", "user.email", "branchdock-smoke@example.invalid"},
		{"config", "commit.gpgsign", "false"},
	} {
		if _, err := git(args...); err != nil {
			return err
		}
	}

	if err := writeFile(repository, "shared.txt", "共同基线\n"); err != nil {
		return err
	}
	if _, err := git("add", "shared.txt"); err != nil {
		return err
	}
	if _, err := git("commit", "--quiet", "-m", "基线：建立共同文件"); err != nil {
		return err
	}

	branches := []struct {
		name    string
		file    string
		message string
		content string
	}{
		{name: "feature/alpha", file: "alpha.txt", message: "功能：新增甲分支说明", content: "甲分支改动\n"},
		{name: "feature/beta", file: "beta.txt", message: "功能：新增乙分支说明", content: "乙分支改动\n"},
	}
	for _, branch := range branches {
		if _, err := git("switch", "--quiet", "--create", branch.name, "main"); err != nil {
			return err
		}
		if err := writeFile(repository, branch.file, branch.content); err != nil {
			return err
		}
		if _, err := git("add", branch.file); err != nil {
			return err
		}
		if _, err := git("commit", "--quiet", "-m", branch.message); err != nil {
			return err
		}
	}

	cliPath := filepath.Join(workspace, "branchdock")
	if _, err := runCommand(".", "go", "build", "-o", cliPath, "./cmd/branchdock"); err != nil {
		return fmt.Errorf("构建真实 CLI：%w", err)
	}

	for _, branch := range branches {
		args := []string{"branch-diff", "--repo", repository, "--base", "main", "--target", branch.name}
		output, err := runCommand(".", cliPath, args...)
		if err != nil {
			return fmt.Errorf("审阅目标分支 %s：%w", branch.name, err)
		}
		for _, expected := range []string{branch.message, "[新增] " + branch.file, "提交数：1"} {
			if !strings.Contains(output, expected) {
				return fmt.Errorf("审阅 %s 时缺少 %q：\n%s", branch.name, expected, output)
			}
		}
		other := branches[1]
		if branch.name == other.name {
			other = branches[0]
		}
		if strings.Contains(output, other.message) || strings.Contains(output, other.file) {
			return fmt.Errorf("审阅 %s 时混入另一目标分支的结果：\n%s", branch.name, output)
		}
		fmt.Printf("真实 CLI 命令：branchdock %s\n%s", strings.Join(args, " "), output)
	}

	fmt.Println("分支审阅验证通过：切换目标分支后，提交摘要与变更文件均对应更新。")
	return nil
}

func runCommand(directory, name string, args ...string) (string, error) {
	command := exec.Command(name, args...)
	command.Dir = directory
	command.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"LC_ALL=C",
	)
	output, err := command.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("%s %s 失败：%w\n%s", name, strings.Join(args, " "), err, output)
	}
	return string(output), nil
}

func writeFile(repository, name, content string) error {
	if err := os.WriteFile(filepath.Join(repository, name), []byte(content), 0o644); err != nil {
		return fmt.Errorf("写入示例文件 %s：%w", name, err)
	}
	return nil
}
