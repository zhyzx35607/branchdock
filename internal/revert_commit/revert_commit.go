// Package revert_commit previews and applies a single commit revert in a
// selected Git worktree.
package revert_commit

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

var commitIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

// Commit describes the inverse changes that reverting one commit would make.
type Commit struct {
	Hash    string `json:"hash"`
	Branch  string `json:"branch"`
	Subject string `json:"subject"`
	Author  string `json:"author"`
	Date    string `json:"date"`
	Files   []File `json:"files"`
	Diff    string `json:"diff"`
	Patch   string `json:"patch"`
}

// File describes a path affected by the revert. Status is an inverse
// name-status code such as A, M, or D.
type File struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// Result describes the outcome or current state of a revert operation.
type Result struct {
	Applied       bool     `json:"applied"`
	Aborted       bool     `json:"aborted"`
	Conflict      bool     `json:"conflict"`
	Pending       bool     `json:"pending"`
	Operation     string   `json:"operation"`
	ConflictFiles []string `json:"conflict_files"`
	Message       string   `json:"message"`
}

// Preview returns metadata and the inverse patch for a commit. It does not
// change the worktree, index, refs, or repository objects.
func Preview(worktreePath, hash string) (Commit, error) {
	root, err := openWorktree(worktreePath)
	if err != nil {
		return Commit{}, err
	}
	fullHash, parents, err := resolveCommit(root, hash)
	if err != nil {
		return Commit{}, err
	}
	if len(parents) > 1 {
		return Commit{}, errors.New("暂不支持撤销合并提交")
	}
	branch, err := git(root, "branch", "--show-current")
	if err != nil {
		return Commit{}, fmt.Errorf("读取当前分支失败：%w", err)
	}

	metadata, err := commitMetadata(root, fullHash)
	if err != nil {
		return Commit{}, fmt.Errorf("读取提交 %s 的元信息失败：%w", shortHash(fullHash), err)
	}
	files, err := commitFiles(root, fullHash)
	if err != nil {
		return Commit{}, fmt.Errorf("读取提交 %s 的文件列表失败：%w", shortHash(fullHash), err)
	}
	diff, err := revertDiff(root, fullHash)
	if err != nil {
		return Commit{}, fmt.Errorf("读取提交 %s 的撤销 diff 失败：%w", shortHash(fullHash), err)
	}
	return Commit{
		Hash: metadata[0], Branch: strings.TrimSpace(branch), Subject: metadata[1], Author: metadata[2], Date: metadata[3], Files: files, Diff: diff, Patch: diff,
	}, nil
}

// Apply reverts one commit in the selected worktree. A clean worktree is
// required so the operation cannot overwrite pre-existing local changes.
func Apply(worktreePath, hash string) (Result, error) {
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
	fullHash, parents, err := resolveCommit(root, hash)
	if err != nil {
		return Result{}, err
	}
	if len(parents) > 1 {
		return Result{}, errors.New("暂不支持撤销合并提交")
	}
	message := revertCommitMessage(fullHash)
	status, err := git(root, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return Result{}, fmt.Errorf("读取目标工作区状态失败：%w", err)
	}
	if status != "" {
		return Result{}, errors.New("目标工作区存在未提交改动，请先提交或清理后再撤销提交")
	}
	args := []string{"revert", "--no-commit"}
	if len(parents) == 0 {
		args = append(args, "--root")
	}
	args = append(args, fullHash)
	_, err = git(root, args...)
	if err == nil {
		_, err = git(root, "commit", "-m", message)
	}
	if err != nil {
		current, stateErr := state(root)
		if stateErr != nil {
			return Result{}, fmt.Errorf("撤销提交失败：%w；无法读取当前仓库状态：%v。请先运行 git status 确认是否仍有未完成的 revert，再决定继续或放弃，不要直接重试", err, stateErr)
		}
		if current.Operation == "revert" {
			current.Message = revertFailureMessage(current, err)
			return current, nil
		}
		if current.Pending {
			current.Message = fmt.Sprintf("撤销命令失败：%v。当前仓库检测到未完成的 %s 操作；请运行 git status 检查仓库状态，并先在 Git 中继续或放弃该操作。", err, current.Operation)
			return current, nil
		}
		return Result{}, fmt.Errorf("撤销提交失败：%w", err)
	}
	return Result{Applied: true, Message: "已成功撤销提交 " + shortHash(fullHash) + "。"}, nil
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
	} else if result.Operation == "revert" {
		if result.Conflict {
			result.Message = revertConflictMessage()
		} else {
			result.Message = "当前仓库有未完成的 revert，但没有检测到未合并文件。请运行 git status 检查索引和工作区；确认撤销结果完整后可继续，否则可放弃本次操作。"
		}
	} else {
		result.Message = pendingMessage(result.Operation)
	}
	return result, nil
}

// Continue completes an in-progress revert after conflicts are resolved.
func Continue(worktreePath string) (Result, error) {
	root, err := openWorktree(worktreePath)
	if err != nil {
		return Result{}, err
	}
	current, err := state(root)
	if err != nil {
		return Result{}, err
	}
	if current.Operation != "revert" {
		if current.Pending {
			return Result{}, fmt.Errorf("%s", pendingMessage(current.Operation))
		}
		return Result{}, errors.New("当前没有可继续的撤销提交操作")
	}
	if len(current.ConflictFiles) > 0 {
		current.Conflict = true
		current.Message = revertConflictMessage()
		return current, nil
	}
	commit, err := git(root, "rev-parse", "--verify", "REVERT_HEAD^{commit}")
	if err != nil {
		return current, fmt.Errorf("读取待撤销的提交编号失败：%w", err)
	}
	message := revertCommitMessage(strings.TrimSpace(commit))
	messagePath, err := git(root, "rev-parse", "--git-path", "MERGE_MSG")
	if err != nil {
		return current, fmt.Errorf("定位 Git 撤销提交说明文件失败：%w", err)
	}
	messagePath = strings.TrimSpace(messagePath)
	if !filepath.IsAbs(messagePath) {
		messagePath = filepath.Join(root, messagePath)
	}
	if err := os.WriteFile(messagePath, []byte(message+"\n"), 0o600); err != nil {
		return current, fmt.Errorf("写入中文撤销提交说明失败：%w", err)
	}
	if _, err := git(root, "-c", "core.editor=true", "revert", "--continue"); err != nil {
		latest, stateErr := state(root)
		if stateErr == nil && latest.Operation == "revert" {
			latest.Message = fmt.Sprintf("继续撤销提交失败：%v。%s", err, revertRecoveryMessage(latest))
			return latest, nil
		}
		if stateErr != nil {
			return Result{}, fmt.Errorf("继续撤销提交失败：%w；读取当前仓库状态也失败：%v。请运行 git status 核实 revert 是否仍在进行，再决定下一步", err, stateErr)
		}
		return Result{}, fmt.Errorf("继续撤销提交失败：%w；当前未检测到仍在进行的 revert，请运行 git status 核实仓库状态", err)
	}
	return Result{Applied: true, Message: "已继续并完成撤销提交。"}, nil
}

// Abort abandons the current revert and restores the worktree state from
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
	if current.Operation != "revert" {
		if current.Pending {
			return Result{}, fmt.Errorf("%s", pendingMessage(current.Operation))
		}
		return Result{}, errors.New("当前没有可放弃的撤销提交操作")
	}
	unsafePaths, checkErr := stagedChangesOutsideRevert(root)
	if checkErr != nil {
		current.Message = fmt.Sprintf("未执行放弃：无法确认该操作不会覆盖其他暂存改动：%v。%s", checkErr, revertRecoveryMessage(current))
		return current, errors.New(current.Message)
	}
	if len(unsafePaths) > 0 {
		quotedPaths := make([]string, len(unsafePaths))
		for i, path := range unsafePaths {
			quotedPaths[i] = fmt.Sprintf("%q", path)
		}
		current.Message = fmt.Sprintf("未执行放弃：检测到撤销提交之外的暂存改动（%s），为避免丢失而保留当前仓库状态。请先提交、另行备份或确认清理这些改动，再查看 git status 并重试放弃。", strings.Join(quotedPaths, ", "))
		return current, errors.New(current.Message)
	}
	if _, err := git(root, "revert", "--abort"); err != nil {
		latest, stateErr := state(root)
		if stateErr != nil {
			return Result{}, fmt.Errorf("放弃撤销提交失败：%w；读取当前仓库状态也失败：%v。请运行 git status 检查状态，先备份任何需要保留的编辑，再手动决定继续或放弃", err, stateErr)
		}
		if latest.Pending {
			latest.Message = fmt.Sprintf("放弃撤销提交失败：%v。%s 请运行 git status 检查本地改动，先备份需要保留的编辑，再解决并暂存冲突后继续，或在确认可丢弃本次撤销内容后重试放弃。", err, pendingStateSummary(latest))
			return latest, errors.New(latest.Message)
		}
		return latest, fmt.Errorf("放弃撤销提交失败：%w；当前已没有检测到未完成的撤销操作。请运行 git status 核实仓库状态，并备份仍需保留的改动", err)
	}
	latest, err := state(root)
	if err != nil {
		return Result{}, fmt.Errorf("Git 已接受放弃命令，但无法核实当前仓库状态：%v。请运行 git status 确认撤销操作是否结束，并检查工作区改动", err)
	}
	if latest.Pending {
		latest.Message = "放弃命令已返回成功，但仓库仍报告有未完成操作；请运行 git status 核实状态后手动继续或放弃。"
		return latest, errors.New(latest.Message)
	}
	return Result{Aborted: true, Message: "已放弃本次 revert；目标分支回到撤销前的提交。中止不会清理其他未提交改动，请运行 git status 核对工作区。"}, nil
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

func resolveCommit(root, hash string) (string, []string, error) {
	if !commitIDPattern.MatchString(hash) {
		return "", nil, errors.New("提交编号格式无效")
	}
	resolved, err := git(root, "rev-parse", "--verify", hash+"^{commit}")
	if err != nil {
		return "", nil, fmt.Errorf("找不到提交 %q", hash)
	}
	fullHash := strings.TrimSpace(resolved)
	parentOutput, err := git(root, "show", "-s", "--format=%P", fullHash)
	if err != nil {
		return "", nil, fmt.Errorf("读取提交 %s 的父提交失败：%w", shortHash(fullHash), err)
	}
	return fullHash, strings.Fields(strings.TrimSpace(parentOutput)), nil
}

func commitMetadata(root, hash string) ([4]string, error) {
	output, err := git(root, "show", "-s", "--format=%H%x00%s%x00%an%x00%aI", hash)
	if err != nil {
		return [4]string{}, err
	}
	output = strings.TrimSuffix(strings.TrimSuffix(output, "\n"), "\r")
	fields := strings.Split(output, "\x00")
	if len(fields) != 4 {
		return [4]string{}, errors.New("Git 返回了无法解析的提交元信息")
	}
	return [4]string{fields[0], fields[1], fields[2], fields[3]}, nil
}

func commitFiles(root, hash string) ([]File, error) {
	output, err := git(root, "diff-tree", "--root", "--no-commit-id", "--name-status", "--no-renames", "-r", "-z", hash)
	if err != nil {
		return nil, err
	}
	fields := strings.Split(output, "\x00")
	files := make([]File, 0, len(fields)/2)
	for index := 0; index+1 < len(fields); index += 2 {
		status, path := fields[index], fields[index+1]
		if status == "" || path == "" {
			continue
		}
		switch status[0] {
		case 'A':
			status = "D"
		case 'D':
			status = "A"
		}
		files = append(files, File{Path: path, Status: status})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func revertDiff(root, hash string) (string, error) {
	return git(root, "show", "--no-ext-diff", "--no-textconv", "--no-color", "--format=", "--patch", "--find-renames", "--binary", "-R", hash)
}

func state(root string) (Result, error) {
	operationName, err := operation(root)
	if err != nil {
		return Result{}, err
	}
	output, err := git(root, "--no-optional-locks", "ls-files", "--unmerged", "-z")
	if err != nil {
		return Result{}, fmt.Errorf("读取冲突文件失败：%w", err)
	}
	conflicts := make([]string, 0)
	seen := make(map[string]struct{})
	for _, entry := range strings.Split(output, "\x00") {
		if entry == "" {
			continue
		}
		separator := strings.IndexByte(entry, '\t')
		if separator < 0 || separator == len(entry)-1 {
			return Result{}, errors.New("Git 返回了无法解析的冲突文件记录")
		}
		path := entry[separator+1:]
		if _, exists := seen[path]; !exists {
			seen[path] = struct{}{}
			conflicts = append(conflicts, path)
		}
	}
	sort.Strings(conflicts)
	result := Result{
		Pending: operationName != "" || len(conflicts) > 0, Operation: operationName,
		ConflictFiles: conflicts, Conflict: len(conflicts) > 0,
	}
	if len(conflicts) > 0 && result.Operation == "" {
		result.Operation = "unknown"
	}
	return result, nil
}

func operation(root string) (string, error) {
	for _, entry := range []struct{ path, name string }{
		{"REVERT_HEAD", "revert"},
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"MERGE_HEAD", "merge"},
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

func stagedChangesOutsideRevert(root string) ([]string, error) {
	commit, err := git(root, "rev-parse", "--verify", "REVERT_HEAD^{commit}")
	if err != nil {
		return nil, fmt.Errorf("读取当前撤销提交编号失败：%w", err)
	}
	changedOutput, err := git(root, "diff-tree", "--root", "--no-commit-id", "--name-only", "--no-renames", "-r", "-z", strings.TrimSpace(commit))
	if err != nil {
		return nil, fmt.Errorf("读取撤销提交涉及的文件失败：%w", err)
	}
	affectedPaths := make(map[string]struct{})
	for _, path := range strings.Split(changedOutput, "\x00") {
		if path != "" {
			affectedPaths[path] = struct{}{}
		}
	}
	stagedOutput, err := git(root, "diff", "--cached", "--name-only", "-z")
	if err != nil {
		return nil, fmt.Errorf("读取已暂存改动失败：%w", err)
	}
	outside := make([]string, 0)
	for _, path := range strings.Split(stagedOutput, "\x00") {
		if path == "" {
			continue
		}
		if _, ok := affectedPaths[path]; !ok {
			outside = append(outside, path)
		}
	}
	sort.Strings(outside)
	return outside, nil
}

func revertConflictMessage() string {
	return "当前仓库仍处于未完成的 revert。Git 已应用可自动合并的部分，但以下冲突文件尚未解决，应用没有替你选择冲突内容。请运行 git status，手动编辑冲突文件并逐个 git add <文件> 后继续（git revert --continue）；若要丢弃本次撤销，请在确认冲突解决内容可丢弃后放弃（git revert --abort）。"
}

func revertRecoveryMessage(current Result) string {
	if current.Conflict {
		return revertConflictMessage()
	}
	return "当前仓库仍有未完成的 revert，但没有检测到未合并文件。请运行 git status 检查仓库状态；确认结果完整后继续（git revert --continue），否则在备份需要保留的改动后放弃（git revert --abort）。"
}

func revertFailureMessage(current Result, cause error) string {
	if current.Conflict {
		return fmt.Sprintf("撤销提交未完成：%v。%s", cause, revertConflictMessage())
	}
	return fmt.Sprintf("撤销命令失败：%v。%s", cause, revertRecoveryMessage(current))
}

func pendingStateSummary(current Result) string {
	if current.Conflict {
		paths := make([]string, len(current.ConflictFiles))
		for index, path := range current.ConflictFiles {
			paths[index] = fmt.Sprintf("%q", path)
		}
		return fmt.Sprintf("当前仓库仍处于未完成的 revert，未解决冲突文件：%s。", strings.Join(paths, ", "))
	}
	if current.Operation == "revert" {
		return "当前仓库仍处于未完成的 revert，但没有检测到未合并文件。"
	}
	if current.Pending {
		return fmt.Sprintf("当前仓库仍有未完成的 %s 操作。", current.Operation)
	}
	return "当前仓库没有检测到未完成的 Git 操作。"
}

func pendingMessage(operation string) string {
	if operation == "" {
		operation = "其他 Git"
	}
	return fmt.Sprintf("当前工作区已有未完成的 %s 操作，请先在 Git 中继续或放弃后再撤销提交。", operation)
}

func shortHash(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}

func revertCommitMessage(hash string) string {
	return fmt.Sprintf("撤销提交：%s\n\n此提交撤销了 %s 的改动。", shortHash(hash), hash)
}

func git(root string, args ...string) (string, error) {
	command := exec.Command("git", args...)
	command.Dir = root
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		if stderr.Len() > 0 {
			return "", errors.New(strings.TrimSpace(stderr.String()))
		}
		return "", err
	}
	return string(output), nil
}
