// Package workspace_search searches tracked files across Git worktrees.
package workspace_search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const MaxContextLines = 20

type Workspace struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Branch string `json:"branch"`
}

type ContextLine struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

type Result struct {
	WorkspaceID   string        `json:"workspace_id"`
	WorkspacePath string        `json:"workspace_path"`
	Branch        string        `json:"branch"`
	FilePath      string        `json:"file_path"`
	AbsolutePath  string        `json:"absolute_path"`
	Line          int           `json:"line"`
	Text          string        `json:"text"`
	Before        []ContextLine `json:"before"`
	After         []ContextLine `json:"after"`
}

// List returns the worktrees known to the Git repository containing root.
func List(root string) ([]Workspace, error) {
	output, err := exec.Command("git", "--no-optional-locks", "-C", root, "worktree", "list", "--porcelain", "-z").Output()
	if err != nil {
		return nil, fmt.Errorf("读取 Git 工作区列表失败: %w", err)
	}

	var workspaces []Workspace
	var path, branch string
	appendWorkspace := func() error {
		if path == "" {
			return nil
		}
		canonical, err := canonicalPath(path)
		if err != nil {
			return fmt.Errorf("解析工作区路径 %q 失败: %w", path, err)
		}
		if branch == "" {
			branch = "游离 HEAD"
		}
		workspaces = append(workspaces, Workspace{ID: canonical, Path: canonical, Branch: branch})
		path, branch = "", ""
		return nil
	}

	for _, line := range strings.Split(string(output), "\x00") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			if err := appendWorkspace(); err != nil {
				return nil, err
			}
			path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch "):
			branch = strings.TrimPrefix(line, "branch refs/heads/")
		case line == "detached":
			branch = "游离 HEAD"
		case line == "":
			if err := appendWorkspace(); err != nil {
				return nil, err
			}
		}
	}
	if err := appendWorkspace(); err != nil {
		return nil, err
	}
	return workspaces, nil
}

// Select returns the requested workspaces, accepting either their ID or path.
// Relative paths are resolved from the current working directory.
func Select(all []Workspace, requested []string) ([]Workspace, error) {
	if len(requested) == 0 {
		return all, nil
	}
	selected := make([]Workspace, 0, len(requested))
	seen := make(map[string]bool)
	for _, value := range requested {
		matched := false
		requestedPath, requestErr := filepath.Abs(value)
		for _, workspace := range all {
			workspacePath, workspaceErr := filepath.Abs(workspace.Path)
			if value != workspace.ID && (requestErr != nil || workspaceErr != nil || filepath.Clean(requestedPath) != filepath.Clean(workspacePath)) {
				continue
			}
			matched = true
			if !seen[workspace.Path] {
				selected = append(selected, workspace)
				seen[workspace.Path] = true
			}
			break
		}
		if !matched {
			return nil, fmt.Errorf("工作区 %q 不在仓库的工作区列表中", value)
		}
	}
	return selected, nil
}

// Search uses git grep's fixed-string mode in each selected worktree.
func Search(ctx context.Context, selected []Workspace, query string, contextLines int) ([]Result, error) {
	if strings.TrimSpace(query) == "" || strings.ContainsAny(query, "\r\n\x00") {
		return nil, errors.New("搜索内容不能为空，且必须为单行文本")
	}
	if contextLines < 0 || contextLines > MaxContextLines {
		return nil, fmt.Errorf("上下文行数必须在 0 到 %d 之间", MaxContextLines)
	}

	var results []Result
	for _, workspace := range selected {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		root, err := canonicalPath(workspace.Path)
		if err != nil {
			return nil, fmt.Errorf("解析工作区路径 %q 失败: %w", workspace.Path, err)
		}
		cmd := exec.CommandContext(ctx, "git", "-C", root, "grep", "--no-color", "--line-number", "--null", "--fixed-strings", "-I", "-e", query)
		output, err := cmd.Output()
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
				continue
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("搜索工作区 %q 失败: %w", root, err)
		}
		matches, err := parseMatches(output)
		if err != nil {
			return nil, fmt.Errorf("解析工作区 %q 的搜索结果失败: %w", root, err)
		}
		for _, match := range matches {
			absolutePath := filepath.Join(root, filepath.FromSlash(match.path))
			context, err := readContext(absolutePath, match.line, contextLines)
			if err != nil {
				return nil, fmt.Errorf("读取 %s 的上下文失败: %w", absolutePath, err)
			}
			id := workspace.ID
			if id == "" {
				id = root
			}
			results = append(results, Result{
				WorkspaceID: id, WorkspacePath: root, Branch: workspace.Branch,
				FilePath: match.path, AbsolutePath: absolutePath, Line: match.line,
				Text: match.text, Before: context.before, After: context.after,
			})
		}
	}
	return results, nil
}

type match struct {
	path string
	line int
	text string
}

// With --null, git grep separates path and line number with NUL, then ends
// each matching line with LF. Source lines cannot contain LF or NUL.
func parseMatches(output []byte) ([]match, error) {
	var matches []match
	for len(output) > 0 {
		pathEnd := bytes.IndexByte(output, 0)
		if pathEnd < 0 {
			return nil, errors.New("缺少文件路径分隔符")
		}
		path := string(output[:pathEnd])
		output = output[pathEnd+1:]
		lineEnd := bytes.IndexByte(output, 0)
		if lineEnd < 0 {
			return nil, errors.New("缺少行号分隔符")
		}
		line, err := strconv.Atoi(string(output[:lineEnd]))
		if err != nil {
			return nil, fmt.Errorf("无效行号: %w", err)
		}
		output = output[lineEnd+1:]
		textEnd := bytes.IndexByte(output, '\n')
		if textEnd < 0 {
			return nil, errors.New("匹配行未以换行符结束")
		}
		text := string(output[:textEnd])
		text = strings.TrimSuffix(text, "\r")
		matches = append(matches, match{path: path, line: line, text: text})
		output = output[textEnd+1:]
	}
	return matches, nil
}

type surrounding struct {
	before []ContextLine
	after  []ContextLine
}

func readContext(path string, line, count int) (surrounding, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return surrounding{}, err
	}
	lines := bytes.Split(data, []byte("\n"))
	if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	if line < 1 || line > len(lines) {
		return surrounding{}, fmt.Errorf("行号 %d 超出文件范围", line)
	}
	var result surrounding
	beforeStart := max(0, line-count-1)
	for i := beforeStart; i < line-1; i++ {
		result.before = append(result.before, ContextLine{Line: i + 1, Text: trimCR(string(lines[i]))})
	}
	afterEnd := min(len(lines), line+count)
	for i := line; i < afterEnd; i++ {
		result.after = append(result.after, ContextLine{Line: i + 1, Text: trimCR(string(lines[i]))})
	}
	return result, nil
}

func trimCR(s string) string { return strings.TrimSuffix(s, "\r") }

func canonicalPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}
