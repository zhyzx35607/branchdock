//go:build smoke_worktree_management

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "worktree management smoke test failed:", err)
		os.Exit(1)
	}
	fmt.Println("真实 CLI 工作树管理冒烟测试通过。")
}

func run() error {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		return errors.New("locate smoke script source")
	}
	moduleRoot, err := filepath.Abs(filepath.Join(filepath.Dir(sourceFile), ".."))
	if err != nil {
		return fmt.Errorf("locate repository root: %w", err)
	}
	temporaryRoot, err := os.MkdirTemp("", "branchdock-worktree-management-")
	if err != nil {
		return fmt.Errorf("create temporary directory: %w", err)
	}
	defer os.RemoveAll(temporaryRoot)

	home := filepath.Join(temporaryRoot, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return fmt.Errorf("create temporary home directory: %w", err)
	}
	globalConfig := filepath.Join(temporaryRoot, "gitconfig")
	if err := os.WriteFile(globalConfig, nil, 0o600); err != nil {
		return fmt.Errorf("create isolated Git config: %w", err)
	}
	for key, value := range map[string]string{
		"HOME":                home,
		"GIT_CONFIG_GLOBAL":   globalConfig,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_AUTHOR_NAME":     "Branchdock Smoke Test",
		"GIT_AUTHOR_EMAIL":    "branchdock-smoke@example.invalid",
		"GIT_COMMITTER_NAME":  "Branchdock Smoke Test",
		"GIT_COMMITTER_EMAIL": "branchdock-smoke@example.invalid",
	} {
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("isolate Git environment: %w", err)
		}
	}

	branchdockPath := filepath.Join(temporaryRoot, "branchdock")
	if output, err := runCommand(moduleRoot, "go", "build", "-o", branchdockPath, "./cmd/branchdock"); err != nil {
		return fmt.Errorf("构建 Branchdock CLI：%w\n%s", err, output)
	}

	repositoryPath := filepath.Join(temporaryRoot, "fixture repo")
	if err := os.MkdirAll(repositoryPath, 0o755); err != nil {
		return fmt.Errorf("create fixture repository directory: %w", err)
	}
	if output, err := runCommand(moduleRoot, "git", "init", "--quiet", "--initial-branch=main", repositoryPath); err != nil {
		return fmt.Errorf("initialize fixture repository: %w\n%s", err, output)
	}
	for _, args := range [][]string{
		{"config", "user.name", "Branchdock Smoke Test"},
		{"config", "user.email", "branchdock-smoke@example.invalid"},
		{"config", "core.hooksPath", os.DevNull},
	} {
		if output, err := gitCommand(repositoryPath, args...); err != nil {
			return fmt.Errorf("configure fixture repository: %w\n%s", err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(repositoryPath, "base.txt"), []byte("smoke fixture\n"), 0o644); err != nil {
		return fmt.Errorf("write fixture commit file: %w", err)
	}
	for _, args := range [][]string{{"add", "base.txt"}, {"commit", "--quiet", "-m", "工作树管理冒烟测试样例提交"}} {
		if output, err := gitCommand(repositoryPath, args...); err != nil {
			return fmt.Errorf("create fixture commit: %w\n%s", err, output)
		}
	}

	worktreePath := filepath.Join(temporaryRoot, "linked worktree")
	createOutput, err := runCommand(moduleRoot, branchdockPath,
		"worktree", "create", "--root", repositoryPath,
		"--branch", "feature/smoke", "--path", worktreePath,
	)
	if err != nil {
		return fmt.Errorf("运行 worktree create：%w\n%s", err, createOutput)
	}
	if !strings.Contains(string(createOutput), worktreePath) || !strings.Contains(string(createOutput), "feature/smoke") {
		return fmt.Errorf("worktree create 未显示工作区路径和分支：%s", createOutput)
	}
	fmt.Print(strings.TrimSpace(string(createOutput)) + "\n")
	if err := os.WriteFile(filepath.Join(worktreePath, "untracked.txt"), []byte("dirty fixture\n"), 0o644); err != nil {
		return fmt.Errorf("make worktree dirty: %w", err)
	}

	listOutput, err := runCommand(moduleRoot, branchdockPath, "worktree", "list", "--root", repositoryPath)
	if err != nil {
		return fmt.Errorf("运行 worktree list：%w\n%s", err, listOutput)
	}
	if !strings.Contains(string(listOutput), "路径") || !strings.Contains(string(listOutput), "分支") || !strings.Contains(string(listOutput), "未提交") {
		return fmt.Errorf("worktree list 未显示路径、分支和未提交状态：%s", listOutput)
	}
	var linkedRow string
	for _, line := range strings.Split(string(listOutput), "\n") {
		if strings.Contains(line, worktreePath) && strings.Contains(line, "feature/smoke") {
			linkedRow = line
			break
		}
	}
	if linkedRow == "" || !strings.Contains(linkedRow, "有") {
		return fmt.Errorf("worktree list 未显示 feature/smoke 工作区的脏状态：%s", listOutput)
	}
	fmt.Println(strings.TrimSpace(linkedRow))

	dirtyRemoveOutput, dirtyRemoveErr := runCommand(moduleRoot, branchdockPath,
		"worktree", "remove", "--root", repositoryPath, "--path", worktreePath, "--yes",
	)
	const dirtyRemovalReason = "未移除工作区：仍有 1 个文件存在未提交改动"
	if dirtyRemoveErr == nil || !strings.Contains(string(dirtyRemoveOutput), dirtyRemovalReason) {
		return fmt.Errorf("脏工作区移除结果未包含预期中文原因 %q：输出=%s 错误=%v", dirtyRemovalReason, dirtyRemoveOutput, dirtyRemoveErr)
	}
	fmt.Printf("脏工作区移除被拒绝：%s\n", dirtyRemovalReason)

	if err := os.Remove(filepath.Join(worktreePath, "untracked.txt")); err != nil {
		return fmt.Errorf("clean linked worktree: %w", err)
	}
	removeOutput, err := runCommand(moduleRoot, branchdockPath,
		"worktree", "remove", "--root", repositoryPath, "--path", worktreePath, "--yes",
	)
	if err != nil {
		return fmt.Errorf("运行 worktree remove：%w\n%s", err, removeOutput)
	}
	fmt.Print(strings.TrimSpace(string(removeOutput)) + "\n")
	if _, err := os.Lstat(worktreePath); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removed worktree path still exists or cannot be checked: %v", err)
	}
	fmt.Printf("移除后目标路径不存在：%s\n", worktreePath)
	if output, err := gitCommand(repositoryPath, "show-ref", "--verify", "--quiet", "refs/heads/feature/smoke"); err != nil {
		return fmt.Errorf("removed worktree branch was not retained: %w\n%s", err, output)
	}
	fmt.Println("移除后关联分支仍保留：feature/smoke")
	listOutput, err = runCommand(moduleRoot, branchdockPath, "worktree", "list", "--root", repositoryPath)
	if err != nil {
		return fmt.Errorf("移除后运行 worktree list：%w\n%s", err, listOutput)
	}
	if strings.Contains(string(listOutput), worktreePath) || strings.Contains(string(listOutput), "feature/smoke") {
		return fmt.Errorf("移除后的工作区列表仍包含目标工作区：%s", listOutput)
	}
	fmt.Println("移除后列表已不含目标路径或分支。")
	return nil
}

func gitCommand(repository string, args ...string) ([]byte, error) {
	gitArgs := append([]string{"-C", repository}, args...)
	return runCommand("", "git", gitArgs...)
}

func runCommand(directory, name string, args ...string) ([]byte, error) {
	command := exec.Command(name, args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return output, nil
}
