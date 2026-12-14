// Package stash_shelf exposes Git stash operations for Branchdock's web and CLI.
package stash_shelf

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
)

type WorktreePreview struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Files  []File `json:"files"`
}

type File struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Staged    bool   `json:"staged"`
	Unstaged  bool   `json:"unstaged"`
	Untracked bool   `json:"untracked"`
	Binary    bool   `json:"binary"`
	Diff      string `json:"diff,omitempty"`
}

type Stash struct {
	Ref     string      `json:"ref"`
	OID     string      `json:"oid"`
	Message string      `json:"message"`
	Branch  string      `json:"branch"`
	Date    string      `json:"date"`
	Files   []StashFile `json:"files"`
}

type StashFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Binary bool   `json:"binary"`
	Diff   string `json:"diff,omitempty"`
}

type ApplyResult struct {
	Applied       bool     `json:"applied"`
	Conflict      bool     `json:"conflict"`
	ConflictFiles []string `json:"conflict_files"`
	Message       string   `json:"message"`
}

type worktree struct {
	root   string
	common string
	branch string
}

// Preview returns the current file states and diffs without changing the worktree.
func Preview(path string) (WorktreePreview, error) {
	wt, err := openWorktree(path)
	if err != nil {
		return WorktreePreview{}, err
	}
	repo, err := gitrepo.Open(wt.root)
	if err != nil {
		return WorktreePreview{}, err
	}
	status, err := repo.Status(wt.root)
	if err != nil {
		return WorktreePreview{}, err
	}
	result := WorktreePreview{Path: wt.root, Branch: wt.branch, Files: make([]File, 0, len(status.Files))}
	for _, changed := range status.Files {
		diff, err := repo.Diff(wt.root, changed.Path)
		if err != nil {
			return WorktreePreview{}, err
		}
		result.Files = append(result.Files, File{
			Path: changed.Path, Status: changed.Status, Staged: changed.Staged,
			Unstaged: changed.Unstaged, Untracked: changed.Untracked,
			Binary: diff.Binary, Diff: diff.Text,
		})
	}
	return result, nil
}

// Save stores the selected worktree changes under a named stash entry.
func Save(path, message string, includeUntracked bool) (Stash, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return Stash{}, errors.New("暂存备注不能为空")
	}
	wt, err := openWorktree(path)
	if err != nil {
		return Stash{}, err
	}
	preview, err := Preview(wt.root)
	if err != nil {
		return Stash{}, err
	}
	if len(preview.Files) == 0 {
		return Stash{}, errors.New("工作区没有可暂存的改动")
	}
	trackedChanges := false
	for _, file := range preview.Files {
		if !file.Untracked {
			trackedChanges = true
			break
		}
	}
	if !trackedChanges && !includeUntracked {
		return Stash{}, errors.New("当前只有未跟踪文件；勾选“包含未跟踪文件”后才能暂存")
	}
	before, err := list(wt.root)
	if err != nil {
		return Stash{}, err
	}
	args := []string{"stash", "push", "--message", message}
	if includeUntracked {
		args = append(args, "--include-untracked")
	}
	if _, err := git(wt.root, args...); err != nil {
		return Stash{}, fmt.Errorf("保存暂存失败；工作区可能已部分变更。请先检查 git status 和 git stash list，确认状态后再决定是否重试：%w", err)
	}
	after, err := list(wt.root)
	if err != nil {
		return Stash{}, fmt.Errorf("Git 已执行保存暂存命令，但无法确认新暂存状态；请先运行 git stash list 检查是否已保存，不要立即重复保存：%w", err)
	}
	priorOIDs := make(map[string]int, len(before))
	for _, entry := range before {
		priorOIDs[entry.OID]++
	}
	created := make([]Stash, 0, 1)
	for _, entry := range after {
		if priorOIDs[entry.OID] > 0 {
			priorOIDs[entry.OID]--
			continue
		}
		created = append(created, entry)
	}
	if len(created) == 0 {
		return Stash{}, errors.New("Git 返回保存成功，但无法在暂存栈中确认新条目；请检查 git status 和 git stash list，确认内容后再决定是否重试")
	}
	if len(created) > 1 {
		return Stash{}, errors.New("Git 保存期间暂存栈发生并发变化，无法确认本次新条目；请检查 git stash list 中的备注和文件差异，不要删除未确认的条目")
	}
	return created[0], nil
}

// List returns Git's actual stash stack, including each entry's changed files and diffs.
func List(repoRoot string) ([]Stash, error) {
	wt, err := openWorktree(repoRoot)
	if err != nil {
		return nil, err
	}
	return list(wt.root)
}

// Apply applies one stash to a worktree and never removes the stash entry.
func Apply(repoRoot, ref, targetWorktree string) (ApplyResult, error) {
	return apply(repoRoot, ref, "", targetWorktree)
}

// ApplyWithOID applies the stash identified by oid, even if its positional ref changed.
func ApplyWithOID(repoRoot, ref, oid, targetWorktree string) (ApplyResult, error) {
	if strings.TrimSpace(oid) == "" {
		return ApplyResult{}, errors.New("缺少已确认暂存的 ID")
	}
	return apply(repoRoot, ref, oid, targetWorktree)
}

func apply(repoRoot, ref, expectedOID, targetWorktree string) (ApplyResult, error) {
	repo, err := openWorktree(repoRoot)
	if err != nil {
		return ApplyResult{}, err
	}
	entries, err := list(repo.root)
	if err != nil {
		return ApplyResult{}, err
	}
	var selected Stash
	for _, entry := range entries {
		if expectedOID != "" && entry.OID == expectedOID || expectedOID == "" && entry.Ref == ref {
			selected = entry
			break
		}
	}
	if selected.OID == "" {
		if expectedOID != "" {
			return ApplyResult{}, fmt.Errorf("已确认的暂存 %q 已不存在", expectedOID)
		}
		return ApplyResult{}, fmt.Errorf("找不到暂存 %q", ref)
	}
	target, err := openWorktree(targetWorktree)
	if err != nil {
		return ApplyResult{}, err
	}
	if target.common != repo.common {
		return ApplyResult{}, errors.New("目标工作区不属于当前仓库")
	}
	preexistingConflicts, err := conflictFiles(target.root)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("无法检查目标工作区是否已有未解决冲突，未应用暂存：%w", err)
	}
	if len(preexistingConflicts) > 0 {
		return ApplyResult{}, fmt.Errorf("目标工作区已有未解决冲突（%s），未应用暂存；请先处理这些冲突", strings.Join(preexistingConflicts, ", "))
	}
	// Resolve the selected stack entry before applying so a concurrent stash
	// push cannot make a positional ref such as stash@{0} point elsewhere.
	output, applyErr := gitOutput(target.root, "stash", "apply", "--index", selected.OID)
	result := ApplyResult{ConflictFiles: []string{}}
	if output != "" {
		result.Message = strings.TrimSpace(output)
	}
	if applyErr == nil {
		result.Applied = true
		if result.Message == "" {
			result.Message = "暂存已恢复，原暂存仍保留。"
		}
		return result, nil
	}
	result.ConflictFiles, err = conflictFiles(target.root)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("应用暂存失败，原暂存仍保留，目标工作区可能已部分修改；请检查目标工作区的 git status 并保留现场，再手动处理：%w（读取冲突文件列表失败：%v）", applyErr, err)
	}
	if len(result.ConflictFiles) > 0 {
		result.Conflict = true
		result.Message = fmt.Sprintf("应用暂存时产生冲突，原暂存仍保留，Git 的冲突文件未被清理。请在目标工作区手动检查并解决列出的文件；处理完成前不要再次应用此暂存。Git 信息：%s", applyErr)
		return result, nil
	}
	return ApplyResult{}, fmt.Errorf("应用暂存失败，原暂存仍保留，目标工作区可能已部分修改；请检查目标工作区的 git status、保留现有文件，再决定如何手动恢复：%w", applyErr)
}

// Drop removes one named entry from Git's stash stack.
func Drop(repoRoot, ref string) error {
	wt, err := openWorktree(repoRoot)
	if err != nil {
		return err
	}
	entries, err := list(wt.root)
	if err != nil {
		return err
	}
	if !containsRef(entries, ref) {
		return fmt.Errorf("找不到暂存 %q", ref)
	}
	if _, err := git(wt.root, "stash", "drop", ref); err != nil {
		return fmt.Errorf("删除暂存失败：%w", err)
	}
	return nil
}

func list(repoRoot string) ([]Stash, error) {
	output, err := git(repoRoot, "stash", "list", "--format=%gd%x00%H%x00%gs%x00%ci")
	if err != nil {
		return nil, fmt.Errorf("读取 Git 暂存列表失败：%w", err)
	}
	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	entries := make([]Stash, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, "\x00", 4)
		if len(fields) != 4 {
			return nil, errors.New("Git 返回了无法解析的暂存列表")
		}
		branch, message := splitSubject(fields[2])
		entry := Stash{Ref: fields[0], OID: fields[1], Message: message, Branch: branch, Date: fields[3], Files: []StashFile{}}
		entry.Files, err = stashFiles(repoRoot, entry.OID)
		if err != nil {
			return nil, fmt.Errorf("读取 %s 的文件差异失败：%w", entry.Ref, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func stashFiles(repoRoot, oid string) ([]StashFile, error) {
	tracked, err := git(repoRoot, "diff", "--no-ext-diff", "--no-color", "--name-status", "-z", "-M", oid+"^1", oid)
	if err != nil {
		return nil, err
	}
	files := make([]StashFile, 0)
	seen := make(map[string]bool)
	for _, change := range parseNameStatus(tracked) {
		file, err := stashFile(repoRoot, oid+"^1", oid, change.path, change.status)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
		seen[file.Path] = true
	}
	parents, err := git(repoRoot, "rev-list", "--parents", "-n", "1", oid)
	if err != nil {
		return nil, err
	}
	parentFields := strings.Fields(parents)
	// A stash's second parent stores the index snapshot. Include paths that only
	// changed there: a file can be staged and then edited back to its base value
	// in the worktree, yet `stash apply --index` still restores the staged edit.
	if len(parentFields) >= 3 {
		index := parentFields[2]
		staged, err := git(repoRoot, "diff", "--no-ext-diff", "--no-color", "--name-status", "-z", "-M", parentFields[1], index)
		if err != nil {
			return nil, err
		}
		for _, change := range parseNameStatus(staged) {
			if seen[change.path] {
				continue
			}
			file, err := stashFile(repoRoot, parentFields[1], index, change.path, change.status)
			if err != nil {
				return nil, err
			}
			files = append(files, file)
			seen[file.Path] = true
		}
	}
	if len(parentFields) >= 4 {
		thirdParent := parentFields[3]
		untracked, err := git(repoRoot, "diff-tree", "--root", "--no-commit-id", "-r", "--name-status", "-z", thirdParent)
		if err != nil {
			return nil, err
		}
		for _, change := range parseNameStatus(untracked) {
			if seen[change.path] {
				continue
			}
			file, err := stashFile(repoRoot, "", thirdParent, change.path, "?")
			if err != nil {
				return nil, err
			}
			files = append(files, file)
			seen[file.Path] = true
		}
	}
	return files, nil
}

func stashFileSource(repoRoot string, stash Stash, file StashFile) (string, error) {
	parents, err := git(repoRoot, "rev-list", "--parents", "-n", "1", stash.OID)
	if err != nil {
		return "", err
	}
	parentFields := strings.Fields(parents)
	if len(parentFields) < 2 {
		return "", errors.New("暂存缺少基准提交")
	}
	base := parentFields[1]
	if file.Status == "?" {
		if len(parentFields) < 4 {
			return "", errors.New("暂存中找不到未跟踪文件快照")
		}
		return parentFields[3], nil
	}
	if strings.HasPrefix(file.Status, "D") {
		return base, nil
	}
	pathspec := ":(literal)" + file.Path
	worktreeChanges, err := git(repoRoot, "diff", "--name-only", "-z", base, stash.OID, "--", pathspec)
	if err != nil {
		return "", err
	}
	if worktreeChanges != "" {
		return stash.OID, nil
	}
	if len(parentFields) >= 3 {
		indexChanges, err := git(repoRoot, "diff", "--name-only", "-z", base, parentFields[2], "--", pathspec)
		if err != nil {
			return "", err
		}
		if indexChanges != "" {
			return parentFields[2], nil
		}
	}
	return stash.OID, nil
}

func stashFile(repoRoot, from, to, path, status string) (StashFile, error) {
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color"}
	pathspec := ":(literal)" + path
	if from == "" {
		args = append(args, "--root", "-p", to, "--", pathspec)
	} else {
		args = append(args, "-p", from, to, "--", pathspec)
	}
	diff, err := git(repoRoot, args...)
	if err != nil {
		return StashFile{}, err
	}
	return StashFile{Path: path, Status: status, Binary: gitrepoIsBinary(diff), Diff: diff}, nil
}

func openWorktree(path string) (worktree, error) {
	if strings.TrimSpace(path) == "" {
		return worktree{}, errors.New("工作区目录不能为空")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return worktree{}, err
	}
	absolute = filepath.Clean(absolute)
	rootOutput, err := git(absolute, "rev-parse", "--show-toplevel")
	if err != nil {
		return worktree{}, fmt.Errorf("不是有效的 Git 工作区：%s", absolute)
	}
	root, err := filepath.Abs(strings.TrimSpace(rootOutput))
	if err != nil {
		return worktree{}, err
	}
	root = filepath.Clean(root)
	if !samePath(absolute, root) {
		return worktree{}, fmt.Errorf("请指定 Git 工作区根目录：%s", root)
	}
	commonOutput, err := git(root, "rev-parse", "--git-common-dir")
	if err != nil {
		return worktree{}, err
	}
	common := strings.TrimSpace(commonOutput)
	if !filepath.IsAbs(common) {
		common = filepath.Join(root, common)
	}
	common, err = filepath.Abs(filepath.Clean(common))
	if err != nil {
		return worktree{}, err
	}
	if real, err := filepath.EvalSymlinks(common); err == nil {
		common = real
	}
	branchOutput, _ := git(root, "symbolic-ref", "--short", "-q", "HEAD")
	return worktree{root: root, common: filepath.Clean(common), branch: strings.TrimSpace(branchOutput)}, nil
}

func splitSubject(subject string) (branch, message string) {
	for _, prefix := range []string{"On ", "WIP on "} {
		if strings.HasPrefix(subject, prefix) {
			rest := strings.TrimPrefix(subject, prefix)
			if colon := strings.Index(rest, ": "); colon >= 0 {
				return rest[:colon], rest[colon+2:]
			}
		}
	}
	return "", subject
}

type nameStatus struct {
	status string
	path   string
}

func parseNameStatus(output string) []nameStatus {
	fields := strings.Split(output, "\x00")
	changes := make([]nameStatus, 0, len(fields)/2)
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
		changes = append(changes, nameStatus{status: status, path: path})
	}
	return changes
}

func conflictFiles(path string) ([]string, error) {
	output, err := git(path, "diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return nil, err
	}
	files := make([]string, 0)
	for _, file := range strings.Split(output, "\x00") {
		if file != "" {
			files = append(files, file)
		}
	}
	return files, nil
}

func containsRef(entries []Stash, ref string) bool {
	for _, entry := range entries {
		if entry.Ref == ref {
			return true
		}
	}
	return false
}

func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	if realA, err := filepath.EvalSymlinks(absA); err == nil {
		absA = realA
	}
	if realB, err := filepath.EvalSymlinks(absB); err == nil {
		absB = realB
	}
	return filepath.Clean(absA) == filepath.Clean(absB)
}

func gitrepoIsBinary(diff string) bool {
	return strings.Contains(diff, "Binary files ") || strings.Contains(diff, "GIT binary patch")
}

func git(dir string, args ...string) (string, error) {
	output, err := gitOutput(dir, args...)
	if err != nil {
		return "", err
	}
	return output, nil
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return string(output), errors.New(message)
	}
	return string(output), nil
}
