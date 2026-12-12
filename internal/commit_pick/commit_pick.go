// Package commit_pick reads local branch commits and applies a selected commit
// to one of the repository's worktrees.
package commit_pick

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
)

const recentCommitLimit = 30

var commitIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

// Commit describes one recent commit on a local branch.
type Commit struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
	Author  string `json:"author"`
	Date    string `json:"date"`
	Files   []File `json:"files"`
}

// File describes a file changed by a commit. Status uses Git's name-status
// code, such as A, M, D, or R100.
type File struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// Result describes the outcome or current state of a cherry-pick operation.
type Result struct {
	Applied       bool     `json:"applied"`
	Aborted       bool     `json:"aborted"`
	Conflict      bool     `json:"conflict"`
	Pending       bool     `json:"pending"`
	Operation     string   `json:"operation"`
	ConflictFiles []string `json:"conflict_files"`
	Message       string   `json:"message"`
}

// ListBranches returns all local branches in the selected worktree's repo.
func ListBranches(worktreePath string) ([]string, error) {
	root, err := openWorktree(worktreePath)
	if err != nil {
		return nil, err
	}
	output, err := git(root, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil, fmt.Errorf("读取本地分支失败：%w", err)
	}
	branches := make([]string, 0)
	for _, branch := range strings.Split(strings.TrimSpace(output), "\n") {
		if branch != "" {
			branches = append(branches, branch)
		}
	}
	sort.Strings(branches)
	return branches, nil
}

// ListCommits returns the latest non-merge commits on a local branch. Dates
// use Git's RFC3339-compatible %aI format.
func ListCommits(worktreePath, branch string) ([]Commit, error) {
	root, err := openWorktree(worktreePath)
	if err != nil {
		return nil, err
	}
	ref, err := localBranchRef(root, branch)
	if err != nil {
		return nil, err
	}
	output, err := git(root, "log", "--no-merges", "--max-count="+fmt.Sprint(recentCommitLimit), "--format=%H%x00%s%x00%an%x00%aI%x1e", "HEAD.."+ref)
	if err != nil {
		return nil, fmt.Errorf("读取分支提交失败：%w", err)
	}
	commits := make([]Commit, 0)
	for _, record := range strings.Split(output, "\x1e") {
		record = strings.Trim(record, "\r\n\x00")
		if record == "" {
			continue
		}
		fields := strings.SplitN(record, "\x00", 4)
		if len(fields) != 4 {
			return nil, errors.New("Git 返回了无法解析的提交记录")
		}
		files, err := commitFiles(root, fields[0])
		if err != nil {
			return nil, fmt.Errorf("读取提交 %s 的文件列表失败：%w", shortHash(fields[0]), err)
		}
		commits = append(commits, Commit{
			Hash: fields[0], Subject: fields[1], Author: fields[2], Date: fields[3], Files: files,
		})
	}
	return commits, nil
}

// Pick applies a commit from a local source branch to the selected worktree.
func Pick(worktreePath, branch, hash string) (Result, error) {
	root, err := openWorktree(worktreePath)
	if err != nil {
		return Result{}, err
	}
	current, err := state(root)
	if err != nil {
		return Result{}, err
	}
	if current.Pending {
		return Result{}, fmt.Errorf("%s", pendingMessage(current.Operation))
	}
	ref, err := localBranchRef(root, branch)
	if err != nil {
		return Result{}, err
	}
	fullHash, err := resolveCommit(root, hash)
	if err != nil {
		return Result{}, err
	}
	isAncestor, err := ancestor(root, fullHash, ref)
	if err != nil {
		return Result{}, fmt.Errorf("确认提交属于来源分支失败：%w", err)
	}
	if !isAncestor {
		return Result{}, fmt.Errorf("提交 %s 不属于来源分支 %q", shortHash(fullHash), branch)
	}
	status, err := git(root, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return Result{}, fmt.Errorf("读取目标工作区状态失败：%w", err)
	}
	if status != "" {
		return Result{}, errors.New("目标工作区存在未提交改动，请先提交或清理后再挑选提交")
	}
	if _, err := git(root, "cherry-pick", "--no-edit", fullHash); err != nil {
		current, stateErr := state(root)
		if stateErr != nil {
			return Result{}, fmt.Errorf("挑选提交失败：%w（读取冲突状态失败：%v）", err, stateErr)
		}
		if current.Operation == "cherry-pick" {
			current.Conflict = len(current.ConflictFiles) > 0
			current.Message = "挑选提交发生冲突；请解决并暂存冲突文件后继续，或放弃本次操作。"
			return current, nil
		}
		return Result{}, fmt.Errorf("挑选提交失败：%w", err)
	}
	return Result{Applied: true, Message: "已成功挑选提交 " + shortHash(fullHash) + "。"}, nil
}

// Status reports an unfinished Git operation and any unresolved files.
func Status(worktreePath string) (Result, error) {
	root, err := openWorktree(worktreePath)
	if err != nil {
		return Result{}, err
	}
	result, err := state(root)
	if err != nil {
		return Result{}, err
	}
	if !result.Pending {
		result.Message = "当前没有未完成的 Git 操作。"
	} else if result.Operation == "cherry-pick" {
		if result.Conflict {
			result.Message = "当前挑选提交存在冲突；解决并暂存冲突文件后可继续，也可放弃本次操作。"
		} else {
			result.Message = "当前有未完成的挑选提交，可继续或放弃本次操作。"
		}
	} else {
		result.Message = pendingMessage(result.Operation)
	}
	return result, nil
}

// Continue completes an in-progress cherry-pick after conflicts are resolved.
func Continue(worktreePath string) (Result, error) {
	root, err := openWorktree(worktreePath)
	if err != nil {
		return Result{}, err
	}
	current, err := state(root)
	if err != nil {
		return Result{}, err
	}
	if current.Operation != "cherry-pick" {
		if current.Pending {
			return Result{}, fmt.Errorf("%s", pendingMessage(current.Operation))
		}
		return Result{}, errors.New("当前没有可继续的挑选提交操作")
	}
	if len(current.ConflictFiles) > 0 {
		current.Conflict = true
		current.Message = "仍有冲突文件，请先解决并暂存后再继续。"
		return current, nil
	}
	if _, err := git(root, "-c", "core.editor=true", "cherry-pick", "--continue"); err != nil {
		latest, stateErr := state(root)
		if stateErr == nil && latest.Operation == "cherry-pick" {
			latest.Conflict = len(latest.ConflictFiles) > 0
			latest.Message = "继续挑选提交失败：" + err.Error()
			return latest, nil
		}
		return Result{}, fmt.Errorf("继续挑选提交失败：%w", err)
	}
	return Result{Applied: true, Message: "已继续并完成挑选提交。"}, nil
}

// Abort abandons the current cherry-pick and restores the worktree state from
// before that operation began.
func Abort(worktreePath string) (Result, error) {
	root, err := openWorktree(worktreePath)
	if err != nil {
		return Result{}, err
	}
	current, err := state(root)
	if err != nil {
		return Result{}, err
	}
	if current.Operation != "cherry-pick" {
		if current.Pending {
			return Result{}, fmt.Errorf("%s", pendingMessage(current.Operation))
		}
		return Result{}, errors.New("当前没有可放弃的挑选提交操作")
	}
	if _, err := git(root, "cherry-pick", "--abort"); err != nil {
		return Result{}, fmt.Errorf("放弃挑选提交失败：%w", err)
	}
	return Result{Aborted: true, Message: "已放弃挑选提交，工作区已恢复。"}, nil
}

func openWorktree(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("工作区路径不能为空")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("解析工作区路径失败：%w", err)
	}
	root, err := git("", "-C", abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("路径 %q 不是有效的 Git 工作区：%w", path, err)
	}
	root, err = filepath.Abs(strings.TrimSpace(root))
	if err != nil {
		return "", err
	}
	root = filepath.Clean(root)
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("读取工作区路径失败：%w", err)
	}
	if filepath.Clean(abs) != filepath.Clean(root) {
		return "", errors.New("请选择 Git 工作区根目录")
	}
	repo, err := gitrepo.Open(root)
	if err != nil {
		return "", err
	}
	if _, err := repo.Status(root); err != nil {
		return "", err
	}
	return root, nil
}

func localBranchRef(root, branch string) (string, error) {
	if strings.TrimSpace(branch) == "" || strings.TrimSpace(branch) != branch || strings.ContainsAny(branch, "\r\n\x00") {
		return "", errors.New("请选择有效的来源本地分支")
	}
	ref := "refs/heads/" + branch
	if _, err := git(root, "show-ref", "--verify", "--quiet", ref); err != nil {
		return "", fmt.Errorf("找不到来源本地分支 %q", branch)
	}
	return ref, nil
}

func resolveCommit(root, hash string) (string, error) {
	if !commitIDPattern.MatchString(hash) {
		return "", errors.New("提交编号格式无效")
	}
	resolved, err := git(root, "rev-parse", "--verify", hash+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("找不到提交 %q", hash)
	}
	return strings.TrimSpace(resolved), nil
}

func ancestor(root, commit, ref string) (bool, error) {
	cmd := exec.Command("git", "merge-base", "--is-ancestor", commit, ref)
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

func commitFiles(root, hash string) ([]File, error) {
	output, err := git(root, "diff-tree", "--root", "--no-commit-id", "--name-status", "-r", "-z", "-M", hash)
	if err != nil {
		return nil, err
	}
	fields := strings.Split(output, "\x00")
	files := make([]File, 0, len(fields)/2)
	for i := 0; i < len(fields); i++ {
		status := fields[i]
		if status == "" || i+1 >= len(fields) {
			continue
		}
		path := fields[i+1]
		i++
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if i+1 < len(fields) {
				i++
				path = fields[i]
			}
		}
		files = append(files, File{Path: path, Status: status})
	}
	return files, nil
}

func state(root string) (Result, error) {
	operation, err := operation(root)
	if err != nil {
		return Result{}, err
	}
	output, err := git(root, "diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return Result{}, fmt.Errorf("读取冲突文件失败：%w", err)
	}
	conflicts := make([]string, 0)
	for _, path := range strings.Split(output, "\x00") {
		if path != "" {
			conflicts = append(conflicts, path)
		}
	}
	result := Result{
		Pending: operation != "" || len(conflicts) > 0, Operation: operation,
		ConflictFiles: conflicts, Conflict: len(conflicts) > 0,
	}
	if len(conflicts) > 0 && result.Operation == "" {
		result.Operation = "unknown"
	}
	return result, nil
}

func operation(root string) (string, error) {
	for _, entry := range []struct{ path, name string }{
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"MERGE_HEAD", "merge"},
		{"REVERT_HEAD", "revert"},
		{"rebase-merge", "rebase"},
		{"rebase-apply", "rebase"},
		{"sequencer", "sequencer"},
	} {
		path, err := git(root, "rev-parse", "--git-path", entry.path)
		if err != nil {
			return "", fmt.Errorf("检查 Git 操作状态失败：%w", err)
		}
		path = strings.TrimSpace(path)
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		if _, err := os.Stat(path); err == nil {
			return entry.name, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("读取 Git 操作状态失败：%w", err)
		}
	}
	return "", nil
}

func pendingMessage(operation string) string {
	if operation == "" {
		operation = "其他 Git"
	}
	return fmt.Sprintf("当前工作区已有未完成的 %s 操作，请先在 Git 中继续或放弃后再挑选提交。", operation)
}

func shortHash(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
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
