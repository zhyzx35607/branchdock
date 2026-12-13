// Package branch_rename safely renames the current local branch in a Git
// worktree.
package branch_rename

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// Result identifies the local branch rename that was completed.
type Result struct {
	OldBranch string `json:"old_branch"`
	NewBranch string `json:"new_branch"`
}

// Rename renames the current local branch in the exact selected worktree.
func Rename(worktreePath, newBranch string) (Result, error) {
	root, err := exactWorktreeRoot(worktreePath)
	if err != nil {
		return Result{}, err
	}

	currentRef, err := git(root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return Result{}, errors.New("当前工作区处于分离头指针状态，无法重命名分支")
	}
	currentRef = strings.TrimSpace(currentRef)
	if !strings.HasPrefix(currentRef, "refs/heads/") {
		return Result{}, errors.New("当前 HEAD 未指向本地分支，无法重命名")
	}
	oldBranch := strings.TrimPrefix(currentRef, "refs/heads/")
	if oldBranch == "" {
		return Result{}, errors.New("当前 HEAD 未指向有效的本地分支，无法重命名")
	}
	if newBranch == "" || strings.TrimSpace(newBranch) != newBranch || strings.ContainsAny(newBranch, "\r\n\x00") {
		return Result{}, errors.New("请提供有效的新分支名称")
	}
	if oldBranch == newBranch {
		return Result{}, errors.New("新分支名称必须与当前名称不同")
	}
	newRef := "refs/heads/" + newBranch
	if _, err := git(root, "check-ref-format", newRef); err != nil {
		return Result{}, fmt.Errorf("新分支名称无效：%q", newBranch)
	}
	if exists, err := localBranchExists(root, newRef); err != nil {
		return Result{}, fmt.Errorf("检查目标分支失败：%w", err)
	} else if exists {
		return Result{}, fmt.Errorf("本地分支 %q 已存在", newBranch)
	}

	if _, err := git(root, "branch", "--move", "--", oldBranch, newBranch); err != nil {
		return Result{}, fmt.Errorf("将本地分支 %q 重命名为 %q 失败：%w", oldBranch, newBranch, err)
	}
	if err := verifyRenameState(root, "refs/heads/"+oldBranch, newRef); err != nil {
		return Result{}, err
	}
	return Result{OldBranch: oldBranch, NewBranch: newBranch}, nil
}

func exactWorktreeRoot(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("必须指定工作区目录")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("解析工作区目录失败：%w", err)
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("解析工作区目录失败：%w", err)
	}
	rootOutput, err := git(abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("目录 %q 不是有效的 Git 工作区：%w", path, err)
	}
	root, err := filepath.Abs(strings.TrimSpace(rootOutput))
	if err != nil {
		return "", fmt.Errorf("解析 Git 工作区根目录失败：%w", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("解析 Git 工作区根目录失败：%w", err)
	}
	if filepath.Clean(abs) != filepath.Clean(root) {
		return "", errors.New("请指定 Git 工作区根目录，不能使用其子目录")
	}
	if err := requireRegisteredWorktree(root); err != nil {
		return "", err
	}
	return root, nil
}

func requireRegisteredWorktree(root string) error {
	output, err := git(root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return fmt.Errorf("读取已登记的 Git 工作区失败：%w", err)
	}
	for _, field := range strings.Split(output, "\x00") {
		if !strings.HasPrefix(field, "worktree ") {
			continue
		}
		registeredPath, err := filepath.Abs(strings.TrimPrefix(field, "worktree "))
		if err != nil {
			continue
		}
		if canonicalPath, err := filepath.EvalSymlinks(registeredPath); err == nil {
			registeredPath = canonicalPath
		}
		if filepath.Clean(registeredPath) == filepath.Clean(root) {
			return nil
		}
	}
	return errors.New("所选目录不是 Git 已登记的工作区")
}

func verifyRenameState(root, oldRef, newRef string) error {
	currentRef, err := git(root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return fmt.Errorf("验证重命名结果失败：所选工作区的 HEAD 已分离：%w", err)
	}
	if currentRef = strings.TrimSpace(currentRef); currentRef != newRef {
		return fmt.Errorf("验证重命名结果失败：所选工作区 HEAD 指向 %q，预期为 %q", currentRef, newRef)
	}
	if exists, err := localBranchExists(root, newRef); err != nil {
		return fmt.Errorf("验证新分支 %q 失败：%w", strings.TrimPrefix(newRef, "refs/heads/"), err)
	} else if !exists {
		return fmt.Errorf("验证重命名结果失败：本地分支 %q 不存在", strings.TrimPrefix(newRef, "refs/heads/"))
	}
	if exists, err := localBranchExists(root, oldRef); err != nil {
		return fmt.Errorf("验证旧分支 %q 状态失败：%w", strings.TrimPrefix(oldRef, "refs/heads/"), err)
	} else if exists {
		return fmt.Errorf("验证重命名结果失败：旧本地分支 %q 仍然存在", strings.TrimPrefix(oldRef, "refs/heads/"))
	}
	return nil
}

func localBranchExists(root, ref string) (bool, error) {
	cmd := exec.Command("git", "show-ref", "--verify", "--quiet", ref)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	if stderr.Len() > 0 {
		return false, errors.New(strings.TrimSpace(stderr.String()))
	}
	return false, err
}

func git(root string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		if stderr.Len() > 0 {
			return "", errors.New(strings.TrimSpace(stderr.String()))
		}
		return "", err
	}
	return string(output), nil
}
