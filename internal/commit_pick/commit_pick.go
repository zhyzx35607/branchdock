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
	Diff    string `json:"diff"`
	Patch   string `json:"patch"`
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
		diff, err := commitDiff(root, fields[0])
		if err != nil {
			return nil, fmt.Errorf("读取提交 %s 的统一 diff 失败：%w", shortHash(fields[0]), err)
		}
		commits = append(commits, Commit{
			Hash: fields[0], Subject: fields[1], Author: fields[2], Date: fields[3], Files: files, Diff: diff, Patch: diff,
		})
	}
	return commits, nil
}

// Preview returns metadata and the complete patch for a commit on a local
// source branch. It only reads Git data and leaves the worktree and index
// untouched.
func Preview(worktreePath, branch, hash string) (Commit, error) {
	root, err := openWorktree(worktreePath)
	if err != nil {
		return Commit{}, err
	}
	ref, err := localBranchRef(root, branch)
	if err != nil {
		return Commit{}, err
	}
	fullHash, err := resolveCommit(root, hash)
	if err != nil {
		return Commit{}, err
	}
	isAncestor, err := ancestor(root, fullHash, ref)
	if err != nil {
		return Commit{}, fmt.Errorf("确认提交属于来源分支失败：%w", err)
	}
	if !isAncestor {
		return Commit{}, fmt.Errorf("提交 %s 不属于来源分支 %q", shortHash(fullHash), branch)
	}

	metadata, err := commitMetadata(root, fullHash)
	if err != nil {
		return Commit{}, fmt.Errorf("读取提交 %s 的元信息失败：%w", shortHash(fullHash), err)
	}
	files, err := commitFiles(root, fullHash)
	if err != nil {
		return Commit{}, fmt.Errorf("读取提交 %s 的文件列表失败：%w", shortHash(fullHash), err)
	}
	diff, err := commitDiff(root, fullHash)
	if err != nil {
		return Commit{}, fmt.Errorf("读取提交 %s 的统一 diff 失败：%w", shortHash(fullHash), err)
	}
	return Commit{
		Hash: metadata[0], Subject: metadata[1], Author: metadata[2], Date: metadata[3], Files: files, Diff: diff, Patch: diff,
	}, nil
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
			return Result{}, fmt.Errorf("挑选提交失败：%w；无法读取当前仓库状态：%v。请先运行 git status 确认是否仍有未完成的 cherry-pick，再决定继续或放弃，不要直接重试", err, stateErr)
		}
		if current.Operation == "cherry-pick" {
			current.Conflict = len(current.ConflictFiles) > 0
			current.Message = cherryPickFailureMessage(current, err)
			return current, nil
		}
		if current.Pending {
			current.Message = fmt.Sprintf("挑选命令失败：%v。当前仓库检测到未完成的 %s 操作；请运行 git status 检查仓库状态，并先在 Git 中继续或放弃该操作。", err, current.Operation)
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
			result.Message = cherryPickConflictMessage()
		} else {
			result.Message = "当前仓库有未完成的 cherry-pick，但没有检测到未合并文件。请运行 git status 检查索引和工作区；确认挑选结果完整后可继续，否则可放弃本次操作。"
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
		current.Message = cherryPickConflictMessage()
		return current, nil
	}
	if _, err := git(root, "-c", "core.editor=true", "cherry-pick", "--continue"); err != nil {
		latest, stateErr := state(root)
		if stateErr == nil && latest.Operation == "cherry-pick" {
			latest.Conflict = len(latest.ConflictFiles) > 0
			latest.Message = fmt.Sprintf("继续挑选提交失败：%v。%s", err, cherryPickRecoveryMessage(latest))
			return latest, nil
		}
		if stateErr != nil {
			return Result{}, fmt.Errorf("继续挑选提交失败：%w；读取当前仓库状态也失败：%v。请运行 git status 核实 cherry-pick 是否仍在进行，再决定下一步", err, stateErr)
		}
		return Result{}, fmt.Errorf("继续挑选提交失败：%w；当前未检测到仍在进行的 cherry-pick，请运行 git status 核实仓库状态", err)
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
	unsafePaths, checkErr := stagedChangesOutsidePick(root)
	if checkErr != nil {
		current.Message = fmt.Sprintf("未执行放弃：无法确认该操作不会覆盖其他暂存改动：%v。%s %s", checkErr, pendingStateSummary(current), cherryPickRecoveryMessage(current))
		return current, errors.New(current.Message)
	}
	if len(unsafePaths) > 0 {
		quotedPaths := make([]string, len(unsafePaths))
		for i, path := range unsafePaths {
			quotedPaths[i] = fmt.Sprintf("%q", path)
		}
		current.Message = fmt.Sprintf("未执行放弃：检测到挑选提交之外的暂存改动（%s），为避免丢失而保留当前仓库状态。%s 请先提交、另行备份或确认清理这些改动，再查看 git status 并重试放弃。", strings.Join(quotedPaths, ", "), pendingStateSummary(current))
		return current, errors.New(current.Message)
	}
	if _, err := git(root, "cherry-pick", "--abort"); err != nil {
		latest, stateErr := state(root)
		if stateErr != nil {
			return Result{}, fmt.Errorf("放弃挑选提交失败：%w；读取当前仓库状态也失败：%v。请运行 git status 检查状态，先备份任何需要保留的编辑，再手动决定继续或放弃", err, stateErr)
		}
		if latest.Pending {
			latest.Message = fmt.Sprintf("放弃挑选提交失败：%v。%s 请运行 git status 检查本地改动，先备份需要保留的编辑，再解决并暂存冲突后继续，或在确认可丢弃本次挑选内容后重试放弃。", err, pendingStateSummary(latest))
			return latest, errors.New(latest.Message)
		}
		return latest, fmt.Errorf("放弃挑选提交失败：%w；当前已没有检测到未完成的挑选操作。请运行 git status 核实仓库状态，并备份仍需保留的改动", err)
	}
	latest, err := state(root)
	if err != nil {
		return Result{}, fmt.Errorf("Git 已接受放弃命令，但无法核实当前仓库状态：%v。请运行 git status 确认挑选操作是否结束，并检查工作区改动", err)
	}
	if latest.Pending {
		latest.Message = "放弃命令已返回成功，但仓库仍报告有未完成操作；请运行 git status 核实状态后手动继续或放弃。"
		return latest, errors.New(latest.Message)
	}
	return Result{Aborted: true, Message: "已放弃本次 cherry-pick；目标分支回到挑选前的提交。中止不会清理其他未提交改动，请运行 git status 核对工作区。"}, nil
}

func cherryPickConflictMessage() string {
	return "当前仓库仍处于未完成的 cherry-pick。Git 已应用可自动合并的部分，但以下冲突文件尚未解决，应用没有替你选择冲突内容。请运行 git status，手动编辑冲突文件并逐个 git add <文件> 后继续（git cherry-pick --continue）；若要丢弃本次挑选，请在确认冲突解决内容可丢弃后放弃（git cherry-pick --abort）。"
}

func cherryPickRecoveryMessage(current Result) string {
	if current.Conflict {
		return cherryPickConflictMessage()
	}
	return "当前仓库仍有未完成的 cherry-pick，但没有检测到未合并文件。请运行 git status 检查仓库状态；确认结果完整后继续（git cherry-pick --continue），否则在备份需要保留的改动后放弃（git cherry-pick --abort）。"
}

func pendingStateSummary(current Result) string {
	if current.Conflict {
		paths := make([]string, len(current.ConflictFiles))
		for i, path := range current.ConflictFiles {
			paths[i] = fmt.Sprintf("%q", path)
		}
		return fmt.Sprintf("当前仓库仍处于未完成的 cherry-pick，未解决冲突文件：%s。", strings.Join(paths, ", "))
	}
	if current.Operation == "cherry-pick" {
		return "当前仓库仍处于未完成的 cherry-pick，但没有检测到未合并文件。"
	}
	if current.Pending {
		return fmt.Sprintf("当前仓库仍有未完成的 %s 操作。", current.Operation)
	}
	return "当前仓库没有检测到未完成的 Git 操作。"
}

func cherryPickFailureMessage(current Result, cause error) string {
	if current.Conflict {
		return fmt.Sprintf("挑选提交未完成：%v。%s", cause, cherryPickConflictMessage())
	}
	return fmt.Sprintf("挑选命令失败：%v。当前仓库仍有未完成的 cherry-pick，但没有检测到未合并文件。请运行 git status 检查仓库状态；确认结果完整后继续（git cherry-pick --continue），否则在备份需要保留的改动后放弃（git cherry-pick --abort）。", cause)
}

func stagedChangesOutsidePick(root string) ([]string, error) {
	commit, err := git(root, "rev-parse", "--verify", "CHERRY_PICK_HEAD^{commit}")
	if err != nil {
		return nil, fmt.Errorf("读取当前挑选提交编号失败：%w", err)
	}
	changedOutput, err := git(root, "diff-tree", "--root", "--no-commit-id", "--name-only", "--no-renames", "-r", "-z", strings.TrimSpace(commit))
	if err != nil {
		return nil, fmt.Errorf("读取挑选提交涉及的文件失败：%w", err)
	}
	pickedPaths := make(map[string]struct{})
	for _, path := range strings.Split(changedOutput, "\x00") {
		if path != "" {
			pickedPaths[path] = struct{}{}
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
		if _, ok := pickedPaths[path]; !ok {
			outside = append(outside, path)
		}
	}
	sort.Strings(outside)
	return outside, nil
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

func commitMetadata(root, hash string) ([4]string, error) {
	output, err := git(root, "show", "-s", "--format=%H%x00%s%x00%an%x00%aI", hash)
	if err != nil {
		return [4]string{}, err
	}
	output = strings.TrimSuffix(output, "\n")
	output = strings.TrimSuffix(output, "\r")
	fields := strings.Split(output, "\x00")
	if len(fields) != 4 {
		return [4]string{}, errors.New("Git 返回了无法解析的提交元信息")
	}
	return [4]string{fields[0], fields[1], fields[2], fields[3]}, nil
}

func commitDiff(root, hash string) (string, error) {
	return git(root, "show", "--no-ext-diff", "--no-textconv", "--no-color", "--format=", "--patch", "--find-renames", "--binary", hash)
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
