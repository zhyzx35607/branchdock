// Package commit_revert previews reverting a commit without changing the
// selected worktree.
package commit_revert

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const (
	StatusReady    = "可撤销"
	StatusConflict = "存在冲突"
	StatusEmpty    = "无变更"

	FileStatusConflict = "冲突"
)

// Result describes the inverse patch Git would apply to the selected HEAD.
type Result struct {
	Hash      string   `json:"hash"`
	Subject   string   `json:"subject"`
	Author    string   `json:"author"`
	Date      string   `json:"date"`
	Head      string   `json:"head"`
	Status    string   `json:"status"`
	Files     []File   `json:"files"`
	Conflicts []string `json:"conflicts"`
	Diff      string   `json:"diff"`
}

// File describes a path changed by the simulated revert. Status uses Git's
// name-status code, such as A, M, or D.
type File struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type commandResult struct {
	stdout []byte
	stderr []byte
	code   int
}

// Preview simulates reverting hash on the selected worktree's HEAD. All
// checkout and index changes happen in a temporary shared clone, leaving the
// selected repository's refs, index, and worktree untouched.
func Preview(worktreePath, hash string) (Result, error) {
	if strings.TrimSpace(worktreePath) == "" {
		return Result{}, errors.New("工作区路径不能为空")
	}
	if !validObjectID(hash) {
		return Result{}, errors.New("提交编号格式无效")
	}
	rootOutput, err := runGit(worktreePath, "rev-parse", "--show-toplevel")
	if err != nil {
		return Result{}, fmt.Errorf("打开 Git 工作区失败：%w", err)
	}
	root, err := filepath.Abs(strings.TrimSpace(string(rootOutput)))
	if err != nil {
		return Result{}, fmt.Errorf("解析 Git 工作区路径失败：%w", err)
	}

	fullHashOutput, err := runGit(root, "rev-parse", "--verify", hash+"^{commit}")
	if err != nil {
		return Result{}, fmt.Errorf("找不到提交 %q", hash)
	}
	fullHash := strings.TrimSpace(string(fullHashOutput))
	metadataOutput, err := runGit(root, "show", "-s", "--format=%H%x00%s%x00%an%x00%aI", fullHash)
	if err != nil {
		return Result{}, fmt.Errorf("读取提交元信息失败：%w", err)
	}
	metadata := strings.Split(strings.TrimSuffix(strings.TrimSpace(string(metadataOutput)), "\x00"), "\x00")
	if len(metadata) != 4 {
		return Result{}, errors.New("Git 返回了无法解析的提交元信息")
	}
	parentOutput, err := runGit(root, "rev-list", "--parents", "-n", "1", fullHash)
	if err != nil {
		return Result{}, fmt.Errorf("读取提交父级失败：%w", err)
	}
	parentFields := strings.Fields(string(parentOutput))
	if len(parentFields) < 2 {
		return Result{}, errors.New("根提交没有父级，无法预览撤销")
	}
	if len(parentFields) > 2 {
		return Result{}, errors.New("合并提交需要指定主线父级，当前预览仅支持普通提交")
	}

	headOutput, err := runGit(root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Result{}, fmt.Errorf("读取目标工作区 HEAD 失败：%w", err)
	}
	head := strings.TrimSpace(string(headOutput))

	tempPath, err := os.MkdirTemp("", "branchdock-revert-preview-")
	if err != nil {
		return Result{}, fmt.Errorf("创建临时预览仓库失败：%w", err)
	}
	if err := os.Remove(tempPath); err != nil {
		return Result{}, fmt.Errorf("准备临时预览仓库失败：%w", err)
	}
	defer os.RemoveAll(tempPath)

	if _, err := runGit("", "clone", "--quiet", "--shared", "--no-checkout", "--", root, tempPath); err != nil {
		return Result{}, fmt.Errorf("创建临时预览仓库失败：%w", err)
	}
	if _, err := runGit(tempPath, "checkout", "--quiet", "--detach", head); err != nil {
		return Result{}, fmt.Errorf("准备目标提交失败：%w", err)
	}
	args := []string{"-c", "core.hooksPath=/dev/null", "revert", "--no-edit", "--no-commit", fullHash}
	revertResult, revertErr := runGitResult(tempPath, args...)
	if revertErr != nil {
		return Result{}, fmt.Errorf("启动 Git 撤销预览失败：%w", revertErr)
	}

	conflictOutput, err := runGit(tempPath, "diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return Result{}, fmt.Errorf("读取撤销冲突文件失败：%w", err)
	}
	conflicts := splitNUL(conflictOutput)
	if revertResult.code != 0 && len(conflicts) == 0 {
		message := commandMessage(revertResult.stderr)
		if message == "" {
			message = commandMessage(revertResult.stdout)
		}
		if message == "" {
			message = fmt.Sprintf("git revert 退出码为 %d", revertResult.code)
		}
		return Result{}, fmt.Errorf("撤销预览失败：%s", message)
	}

	filesOutput, err := runGit(tempPath, "diff", "--cached", "--name-status", "-z", "--no-renames")
	if err != nil {
		return Result{}, fmt.Errorf("读取撤销变更文件失败：%w", err)
	}
	files, err := parseFiles(filesOutput)
	if err != nil {
		return Result{}, err
	}
	for _, path := range conflicts {
		files = append(files, File{Path: path, Status: FileStatusConflict})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	diffOutput, err := runGit(tempPath, "diff", "--cached", "--no-ext-diff", "--no-color", "--binary")
	if err != nil {
		return Result{}, fmt.Errorf("读取撤销统一 diff 失败：%w", err)
	}
	status := StatusReady
	if len(conflicts) > 0 {
		status = StatusConflict
	} else if len(files) == 0 {
		status = StatusEmpty
	}
	return Result{
		Hash: metadata[0], Subject: metadata[1], Author: metadata[2], Date: metadata[3],
		Head: head, Status: status, Files: files, Conflicts: conflicts, Diff: string(diffOutput),
	}, nil
}

func runGit(directory string, args ...string) ([]byte, error) {
	result, err := runGitResult(directory, args...)
	if err != nil {
		return nil, err
	}
	if result.code != 0 {
		message := commandMessage(result.stderr)
		if message == "" {
			message = commandMessage(result.stdout)
		}
		return nil, errors.New(message)
	}
	return result.stdout, nil
}

func runGitResult(directory string, args ...string) (commandResult, error) {
	commandArgs := make([]string, 0, len(args)+2)
	if directory != "" {
		commandArgs = append(commandArgs, "-C", directory)
	}
	commandArgs = append(commandArgs, args...)
	command := exec.Command("git", commandArgs...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	result := commandResult{stdout: stdout.Bytes(), stderr: stderr.Bytes()}
	if err == nil {
		return result, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.code = exitErr.ExitCode()
		return result, nil
	}
	return commandResult{}, err
}

func validObjectID(value string) bool {
	if len(value) < 7 || len(value) > 64 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') && (char < 'A' || char > 'F') {
			return false
		}
	}
	return true
}

func splitNUL(output []byte) []string {
	parts := bytes.Split(output, []byte{0})
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		if len(part) > 0 {
			values = append(values, string(part))
		}
	}
	return values
}

func parseFiles(output []byte) ([]File, error) {
	fields := splitNUL(output)
	if len(fields)%2 != 0 {
		return nil, errors.New("Git 返回了无法解析的撤销文件列表")
	}
	files := make([]File, 0, len(fields)/2)
	for index := 0; index < len(fields); index += 2 {
		files = append(files, File{Status: fields[index], Path: fields[index+1]})
	}
	return files, nil
}

func commandMessage(output []byte) string {
	return strings.TrimSpace(string(output))
}
