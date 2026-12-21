package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// CompareWorktrees compares commits and dirty files for two registered
// worktrees belonging to this repository. Commit identity is based on the
// resolved HEAD object IDs, so detached worktrees are handled the same as
// branch worktrees. The query does not update refs, check out branches, or
// write worktree indexes.
func (r *Repo) CompareWorktrees(firstPath, secondPath string) (WorktreeCommitComparison, error) {
	if err := r.requireWorktree(firstPath); err != nil {
		return WorktreeCommitComparison{}, fmt.Errorf("第一个路径不是当前仓库已登记的工作区：%w", err)
	}
	if err := r.requireWorktree(secondPath); err != nil {
		return WorktreeCommitComparison{}, fmt.Errorf("第二个路径不是当前仓库已登记的工作区：%w", err)
	}

	worktrees, err := r.listWorktrees()
	if err != nil {
		return WorktreeCommitComparison{}, fmt.Errorf("无法读取已登记的工作区：%w", err)
	}
	first, firstFound := registeredWorktree(worktrees, firstPath)
	second, secondFound := registeredWorktree(worktrees, secondPath)
	if !firstFound || !secondFound {
		return WorktreeCommitComparison{}, errors.New("比较期间工作区登记状态发生变化，请重试")
	}

	firstHead, err := resolveCommit(first.Path, "HEAD")
	if err != nil {
		return WorktreeCommitComparison{}, fmt.Errorf("无法解析第一个工作区 %q 的 HEAD：%w", first.Path, err)
	}
	secondHead, err := resolveCommit(second.Path, "HEAD")
	if err != nil {
		return WorktreeCommitComparison{}, fmt.Errorf("无法解析第二个工作区 %q 的 HEAD：%w", second.Path, err)
	}

	firstStatus, err := r.Status(first.Path)
	if err != nil {
		return WorktreeCommitComparison{}, fmt.Errorf("无法读取第一个工作区 %q 的未提交文件：%w", first.Path, err)
	}
	secondStatus, err := r.Status(second.Path)
	if err != nil {
		return WorktreeCommitComparison{}, fmt.Errorf("无法读取第二个工作区 %q 的未提交文件：%w", second.Path, err)
	}

	comparison := WorktreeCommitComparison{
		First: WorktreeCommitSide{
			Path:       first.Path,
			Branch:     first.Branch,
			Head:       firstHead,
			Detached:   first.Detached,
			IsMain:     first.IsMain,
			Dirty:      len(firstStatus.Files) > 0,
			DirtyFiles: firstStatus.Files,
		},
		Second: WorktreeCommitSide{
			Path:       second.Path,
			Branch:     second.Branch,
			Head:       secondHead,
			Detached:   second.Detached,
			IsMain:     second.IsMain,
			Dirty:      len(secondStatus.Files) > 0,
			DirtyFiles: secondStatus.Files,
		},
		SameHead:   firstHead == secondHead,
		FirstOnly:  []WorktreeCommit{},
		SecondOnly: []WorktreeCommit{},
	}

	mergeBaseOutput, err := runAllowExitOne(first.Path, "git", "--no-optional-locks", "merge-base", firstHead, secondHead)
	if err != nil {
		return WorktreeCommitComparison{}, fmt.Errorf("无法查找两个工作区 HEAD 的共同基准：%w", err)
	}
	comparison.MergeBase = strings.TrimSpace(mergeBaseOutput)
	comparison.HasCommonBase = comparison.MergeBase != ""

	if comparison.SameHead {
		return comparison, nil
	}

	firstCommits, err := worktreeUniqueCommits(first.Path, firstHead, secondHead)
	if err != nil {
		return WorktreeCommitComparison{}, fmt.Errorf("无法读取第一个工作区独有的提交：%w", err)
	}
	secondCommits, err := worktreeUniqueCommits(second.Path, secondHead, firstHead)
	if err != nil {
		return WorktreeCommitComparison{}, fmt.Errorf("无法读取第二个工作区独有的提交：%w", err)
	}
	comparison.FirstOnly = firstCommits
	comparison.SecondOnly = secondCommits
	return comparison, nil
}

func registeredWorktree(worktrees []Worktree, path string) (Worktree, bool) {
	for _, worktree := range worktrees {
		if samePath(worktree.Path, path) {
			return worktree, true
		}
	}
	return Worktree{}, false
}

func worktreeUniqueCommits(path, head, otherHead string) ([]WorktreeCommit, error) {
	summaries, err := worktreeCommitSummaries(path, otherHead, head)
	if err != nil {
		return nil, err
	}
	commits := make([]WorktreeCommit, 0, len(summaries))
	for _, summary := range summaries {
		files, err := worktreeCommitFiles(path, summary.Hash)
		if err != nil {
			return nil, fmt.Errorf("无法读取提交 %s 的文件状态：%w", summary.Hash, err)
		}
		commits = append(commits, WorktreeCommit{
			Hash:    summary.Hash,
			Subject: summary.Subject,
			Files:   files,
		})
	}
	return commits, nil
}

func worktreeCommitFiles(path, hash string) ([]ComparedCommitFile, error) {
	parentsOutput, err := run(path, "git", "--no-optional-locks", "rev-list", "--parents", "-n", "1", hash)
	if err != nil {
		return nil, err
	}
	parents := strings.Fields(parentsOutput)
	if len(parents) == 0 || parents[0] != hash {
		return nil, errors.New("Git 返回了无效的提交父级信息")
	}
	arguments := []string{"--no-optional-locks", "diff-tree", "--no-commit-id", "--name-status", "-r", "-z", "--find-renames"}
	if len(parents) == 1 {
		arguments = append(arguments, "--root", hash)
	} else {
		arguments = append(arguments, parents[1], hash)
	}
	output, err := run(path, "git", arguments...)
	if err != nil {
		return nil, err
	}
	fields := bytes.Split([]byte(output), []byte{0})
	files := make([]ComparedCommitFile, 0)
	for index := 0; index < len(fields); {
		if len(fields[index]) == 0 {
			index++
			continue
		}
		status := string(fields[index])
		index++
		if index >= len(fields) || len(fields[index]) == 0 {
			return nil, errors.New("Git 返回了无效的提交文件状态")
		}
		file := ComparedCommitFile{Status: status}
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			file.OldPath = string(fields[index])
			index++
			if index >= len(fields) || len(fields[index]) == 0 {
				return nil, errors.New("Git 返回了无效的重命名提交文件状态")
			}
			file.Path = string(fields[index])
			index++
		} else {
			file.Path = string(fields[index])
			index++
		}
		files = append(files, file)
	}
	return files, nil
}
