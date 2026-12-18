package gitrepo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// WorktreeFileDiff returns one worktree file's diff from a specific change area.
func (r *Repo) WorktreeFileDiff(worktreePath, filePath, area string) (WorktreeFileDiff, error) {
	if err := r.requireWorktree(worktreePath); err != nil {
		return WorktreeFileDiff{}, err
	}
	if err := validFile(filePath); err != nil {
		return WorktreeFileDiff{}, err
	}
	if area != "staged" && area != "unstaged" && area != "untracked" {
		return WorktreeFileDiff{}, errors.New("差异区域必须是 staged、unstaged 或 untracked")
	}

	result := WorktreeFileDiff{Path: filePath, Area: area}
	var output string
	if area == "untracked" {
		status, statusErr := r.Status(worktreePath)
		if statusErr != nil {
			return WorktreeFileDiff{}, statusErr
		}
		isUntracked := false
		for _, file := range status.Files {
			if file.Path == filePath && file.Untracked {
				isUntracked = true
				break
			}
		}
		if !isUntracked {
			return WorktreeFileDiff{}, fmt.Errorf("文件 %q 不在未跟踪区域", filePath)
		}
		absoluteWorktreePath, err := filepath.Abs(worktreePath)
		if err != nil {
			return WorktreeFileDiff{}, err
		}
		absolutePath := filepath.Join(absoluteWorktreePath, filepath.FromSlash(filePath))
		output, err = runAllowExitOne(worktreePath, "git", "--no-optional-locks", "diff", "--no-index", "--no-ext-diff", "--no-color", "--binary", "--", os.DevNull, absolutePath)
		if err != nil {
			return WorktreeFileDiff{}, err
		}
		result.Status = "A"
	} else {
		args := []string{"--no-optional-locks", "diff", "--no-ext-diff", "--no-color", "--binary", "--find-renames"}
		statusArgs := []string{"--no-optional-locks", "diff", "--no-ext-diff", "--no-color", "--find-renames", "--name-status", "-z"}
		if area == "staged" {
			args = append(args, "--cached")
			statusArgs = append(statusArgs, "--cached")
		}
		statusOutput, err := run(worktreePath, "git", statusArgs...)
		if err != nil {
			return WorktreeFileDiff{}, err
		}
		status, effectivePath, oldPath, found, err := worktreeFileDiffStatus(statusOutput, filePath)
		if err != nil {
			return WorktreeFileDiff{}, err
		}
		if !found {
			return WorktreeFileDiff{}, fmt.Errorf("文件 %q 在 %s 区域没有差异", filePath, area)
		}
		result.Status = status
		result.Path = effectivePath
		result.OldPath = oldPath
		result.Renamed = oldPath != ""
		result.Deleted = strings.HasPrefix(status, "D")

		args = append(args, "--")
		if result.Renamed {
			args = append(args, ":(literal)"+oldPath, ":(literal)"+effectivePath)
		} else {
			args = append(args, ":(literal)"+filePath)
		}
		output, err = run(worktreePath, "git", args...)
		if err != nil {
			return WorktreeFileDiff{}, err
		}
	}

	if isBinaryDiff(output) {
		result.Binary = true
	} else {
		result.Diff = output
	}
	return result, nil
}

func worktreeFileDiffStatus(output, filePath string) (status, currentPath, oldPath string, found bool, err error) {
	fields := strings.Split(output, "\x00")
	for index := 0; index < len(fields); {
		if fields[index] == "" {
			index++
			continue
		}
		statusField := fields[index]
		index++
		if index >= len(fields) || fields[index] == "" {
			return "", "", "", false, errors.New("Git 返回了无效的 name-status 结果")
		}
		firstPath := fields[index]
		index++
		if strings.HasPrefix(statusField, "R") || strings.HasPrefix(statusField, "C") {
			if index >= len(fields) || fields[index] == "" {
				return "", "", "", false, errors.New("Git 返回了无效的重命名 name-status 结果")
			}
			secondPath := fields[index]
			index++
			if firstPath == filePath || secondPath == filePath {
				return statusField, secondPath, firstPath, true, nil
			}
			continue
		}
		if firstPath == filePath {
			return statusField, firstPath, "", true, nil
		}
	}
	return "", "", "", false, nil
}
