// Package merge_preview previews a merge between two local branches without
// changing the repository's refs, index, or worktree.
package merge_preview

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

const (
	StatusNoMerge     = "无需合并"
	StatusFastForward = "可快进"
	StatusAutoMerge   = "可自动合并"
	StatusConflict    = "存在冲突"

	FileStatusAdded    = "新增"
	FileStatusModified = "修改"
	FileStatusDeleted  = "删除"
	FileStatusType     = "类型变更"
	FileStatusConflict = "冲突"
)

const minimumGitMajor = 2
const minimumGitMinor = 38

// Result describes what Git would do when merging sourceBranch into
// targetBranch.
type Result struct {
	SourceBranch string     `json:"source_branch"`
	SourceOID    string     `json:"source_oid"`
	TargetBranch string     `json:"target_branch"`
	TargetOID    string     `json:"target_oid"`
	Status       string     `json:"status"`
	Files        []File     `json:"files"`
	Conflicts    []Conflict `json:"conflicts"`
}

// File describes a path changed by the previewed merge.
type File struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// Conflict contains the merge-base, target, and source contents for a
// conflicted path. A missing stage is represented by an empty string.
type Conflict struct {
	Path   string `json:"path"`
	Base   string `json:"base"`
	Target string `json:"target"`
	Source string `json:"source"`
}

type commandResult struct {
	stdout []byte
	stderr []byte
	code   int
}

type conflictStages map[string]map[int]string

// Preview determines whether sourceBranch can be merged into targetBranch,
// and returns the affected paths and any conflicting side contents. Both
// branch arguments must name existing local branches, with or without the
// refs/heads/ prefix.
func Preview(repoPath, sourceBranch, targetBranch string) (Result, error) {
	if err := ensureMergeTreeSupport(); err != nil {
		return Result{}, err
	}

	sourceName, sourceOID, err := localBranch(repoPath, sourceBranch)
	if err != nil {
		return Result{}, fmt.Errorf("来源分支无效：%w", err)
	}
	targetName, targetOID, err := localBranch(repoPath, targetBranch)
	if err != nil {
		return Result{}, fmt.Errorf("目标分支无效：%w", err)
	}
	return previewResolved(repoPath, sourceName, sourceOID, targetName, targetOID)
}

// PreviewResolved previews a merge using already-resolved local branch commits.
// The names are used for display only; merge operations use the supplied OIDs.
func PreviewResolved(repoPath, sourceBranch, sourceOID, targetBranch, targetOID string) (Result, error) {
	if err := ensureMergeTreeSupport(); err != nil {
		return Result{}, err
	}
	if !isObjectID(sourceOID) || !isObjectID(targetOID) {
		return Result{}, errors.New("预览合并失败：无效的提交编号")
	}
	for _, oid := range []string{sourceOID, targetOID} {
		if _, err := runGit(repoPath, "cat-file", "-e", oid+"^{commit}"); err != nil {
			return Result{}, fmt.Errorf("预览合并失败：无法读取提交 %s", oid)
		}
	}
	return previewResolved(repoPath, sourceBranch, sourceOID, targetBranch, targetOID)
}

func previewResolved(repoPath, sourceName, sourceOID, targetName, targetOID string) (Result, error) {
	result := Result{
		SourceBranch: sourceName,
		SourceOID:    sourceOID,
		TargetBranch: targetName,
		TargetOID:    targetOID,
		Files:        make([]File, 0),
		Conflicts:    make([]Conflict, 0),
	}

	ancestor, err := isAncestor(repoPath, sourceOID, targetOID)
	if err != nil {
		return Result{}, fmt.Errorf("判断分支提交关系失败：%w", err)
	}
	if ancestor {
		result.Status = StatusNoMerge
		return result, nil
	}

	ancestor, err = isAncestor(repoPath, targetOID, sourceOID)
	if err != nil {
		return Result{}, fmt.Errorf("判断分支提交关系失败：%w", err)
	}
	if ancestor {
		result.Status = StatusFastForward
		result.Files, err = changedFiles(repoPath, targetOID, sourceOID, nil)
		if err != nil {
			return Result{}, fmt.Errorf("读取快进后的文件列表失败：%w", err)
		}
		return result, nil
	}
	mergeBase, err := runGitRaw(repoPath, "merge-base", targetOID, sourceOID)
	if err != nil {
		return Result{}, fmt.Errorf("无法预测合并结果：无法检查来源和目标提交的共同祖先：%w", err)
	}
	if mergeBase.code == 1 {
		return Result{}, errors.New("无法预测合并结果：来源和目标提交没有共同祖先，无法按普通分支合并规则计算冲突")
	}
	if mergeBase.code != 0 {
		return Result{}, fmt.Errorf("无法预测合并结果：无法检查共同祖先：%s", commandMessage(mergeBase.stderr))
	}

	mergeTree, stages, exitCode, stderr, err := mergeTree(repoPath, targetOID, sourceOID)
	if err != nil {
		return Result{}, fmt.Errorf("无法预测合并结果：%w", err)
	}
	if exitCode != 0 && exitCode != 1 {
		return Result{}, fmt.Errorf("无法预测合并结果：Git merge-tree 执行失败：%s", commandMessage(stderr))
	}
	if exitCode == 1 && len(stages) == 0 {
		if message := commandMessage(stderr); message != "" {
			return Result{}, fmt.Errorf("无法预测合并结果：Git 未提供冲突阶段：%s", message)
		}
		return Result{}, errors.New("无法预测合并结果：merge-tree 返回失败但未提供冲突阶段")
	}
	if exitCode == 0 && len(stages) != 0 {
		return Result{}, errors.New("无法预测合并结果：Git 返回了不一致的合并预览结果")
	}

	conflicts, err := conflictContents(repoPath, stages)
	if err != nil {
		return Result{}, fmt.Errorf("读取冲突内容失败：%w", err)
	}
	conflictPaths := make(map[string]struct{}, len(conflicts))
	for _, conflict := range conflicts {
		conflictPaths[conflict.Path] = struct{}{}
	}
	result.Files, err = changedFiles(repoPath, targetOID, mergeTree, conflictPaths)
	if err != nil {
		return Result{}, fmt.Errorf("读取合并后的文件列表失败：%w", err)
	}
	for _, conflict := range conflicts {
		if !containsFile(result.Files, conflict.Path) {
			result.Files = append(result.Files, File{Path: conflict.Path, Status: FileStatusConflict})
		}
	}
	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Path < result.Files[j].Path })
	result.Conflicts = conflicts
	if len(conflicts) == 0 {
		result.Status = StatusAutoMerge
	} else {
		result.Status = StatusConflict
	}
	return result, nil
}

func ensureMergeTreeSupport() error {
	version, err := runGitRaw("", "--version")
	if err != nil || version.code != 0 {
		return fmt.Errorf("无法预测合并结果：无法检测 Git 版本，请安装 Git %d.%d 或更高版本", minimumGitMajor, minimumGitMinor)
	}
	major, minor, ok := parseGitVersion(string(version.stdout))
	if !ok || major < minimumGitMajor || major == minimumGitMajor && minor < minimumGitMinor {
		return fmt.Errorf("无法预测合并结果：需要 Git %d.%d 或更高版本，请通过系统软件源或 Git 官方发行渠道安装或升级，并确认 git --version 显示新版本", minimumGitMajor, minimumGitMinor)
	}

	help, err := runGitRaw("", "merge-tree", "-h")
	if err != nil {
		return fmt.Errorf("无法预测合并结果：无法检测 merge-tree 功能，请升级到 Git %d.%d 或更高版本", minimumGitMajor, minimumGitMinor)
	}
	helpText := string(help.stdout) + string(help.stderr)
	if !strings.Contains(helpText, "--write-tree") || !strings.Contains(helpText, "-z") || !strings.Contains(helpText, "messages") {
		return fmt.Errorf("无法预测合并结果：当前 Git 不支持 merge-tree 所需的 --write-tree、-z 或 --no-messages 功能，请升级到 Git %d.%d 或更高版本", minimumGitMajor, minimumGitMinor)
	}
	return nil
}

func parseGitVersion(output string) (int, int, bool) {
	fields := strings.Fields(output)
	if len(fields) < 3 || fields[0] != "git" || fields[1] != "version" {
		return 0, 0, false
	}
	parts := strings.Split(fields[2], ".")
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}
	minorDigits := parts[1]
	for i, r := range minorDigits {
		if r < '0' || r > '9' {
			minorDigits = minorDigits[:i]
			break
		}
	}
	minor, err := strconv.Atoi(minorDigits)
	if err != nil {
		return 0, 0, false
	}
	return major, minor, true
}

func localBranch(repoPath, input string) (string, string, error) {
	name := input
	if strings.HasPrefix(name, "refs/heads/") {
		name = strings.TrimPrefix(name, "refs/heads/")
	} else if strings.HasPrefix(name, "refs/") {
		return "", "", errors.New("仅接受本地分支名或 refs/heads/... 引用")
	}
	if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\r\n\x00") {
		return "", "", errors.New("分支名称无效")
	}
	ref := "refs/heads/" + name
	if _, err := runGit(repoPath, "check-ref-format", ref); err != nil {
		return "", "", fmt.Errorf("分支名称格式无效：%q", input)
	}
	if _, err := runGit(repoPath, "show-ref", "--verify", "--quiet", ref); err != nil {
		return "", "", fmt.Errorf("找不到本地分支 %q", input)
	}
	oid, err := runGit(repoPath, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", "", fmt.Errorf("无法读取本地分支 %q 的提交", input)
	}
	return name, strings.TrimSpace(oid), nil
}

func isAncestor(repoPath, ancestor, descendant string) (bool, error) {
	result, err := runGitRaw(repoPath, "merge-base", "--is-ancestor", ancestor, descendant)
	if err != nil {
		return false, err
	}
	if result.code == 0 {
		return true, nil
	}
	if result.code == 1 {
		return false, nil
	}
	return false, errors.New(commandMessage(result.stderr))
}

func mergeTree(repoPath, targetOID, sourceOID string) (string, conflictStages, int, []byte, error) {
	result, err := runGitRaw(repoPath, "merge-tree", "--write-tree", "-z", "--no-messages", targetOID, sourceOID)
	if err != nil {
		return "", nil, -1, nil, err
	}
	if result.code != 0 && result.code != 1 {
		return "", nil, result.code, result.stderr, nil
	}
	fields := bytes.Split(result.stdout, []byte{0})
	if len(fields) < 2 || len(fields[0]) == 0 || len(fields[len(fields)-1]) != 0 {
		return "", nil, result.code, result.stderr, errors.New("merge-tree 返回了无法解析的 NUL 分隔数据")
	}
	treeOID := string(fields[0])
	if !isObjectID(treeOID) {
		return "", nil, result.code, result.stderr, errors.New("merge-tree 返回了无效的结果树编号")
	}
	stages := make(conflictStages)
	for _, field := range fields[1 : len(fields)-1] {
		if len(field) == 0 {
			return "", nil, result.code, result.stderr, errors.New("merge-tree 返回了意外的空冲突记录")
		}
		separator := bytes.IndexByte(field, '\t')
		if separator < 0 {
			return "", nil, result.code, result.stderr, errors.New("merge-tree 返回了无法解析的冲突阶段")
		}
		header := strings.Fields(string(field[:separator]))
		if len(header) != 3 || !isObjectID(header[1]) {
			return "", nil, result.code, result.stderr, errors.New("merge-tree 返回了无效的冲突阶段")
		}
		stage, err := strconv.Atoi(header[2])
		if err != nil || stage < 1 || stage > 3 {
			return "", nil, result.code, result.stderr, errors.New("merge-tree 返回了无效的冲突阶段编号")
		}
		path := string(field[separator+1:])
		if path == "" {
			return "", nil, result.code, result.stderr, errors.New("merge-tree 返回了空的冲突路径")
		}
		if stages[path] == nil {
			stages[path] = make(map[int]string)
		}
		if _, exists := stages[path][stage]; exists {
			return "", nil, result.code, result.stderr, errors.New("merge-tree 重复返回了冲突阶段")
		}
		stages[path][stage] = header[1]
	}
	return treeOID, stages, result.code, result.stderr, nil
}

func conflictContents(repoPath string, stages conflictStages) ([]Conflict, error) {
	paths := make([]string, 0, len(stages))
	for path := range stages {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	conflicts := make([]Conflict, 0, len(paths))
	for _, path := range paths {
		items := stages[path]
		conflict := Conflict{Path: path}
		var err error
		if conflict.Base, err = readStageContent(repoPath, items[1]); err != nil {
			return nil, fmt.Errorf("读取 %q 的 base 内容失败：%w", path, err)
		}
		if conflict.Target, err = readStageContent(repoPath, items[2]); err != nil {
			return nil, fmt.Errorf("读取 %q 的 target 内容失败：%w", path, err)
		}
		if conflict.Source, err = readStageContent(repoPath, items[3]); err != nil {
			return nil, fmt.Errorf("读取 %q 的 source 内容失败：%w", path, err)
		}
		conflicts = append(conflicts, conflict)
	}
	return conflicts, nil
}

func readStageContent(repoPath, oid string) (string, error) {
	if oid == "" {
		return "", nil
	}
	objectType, err := runGit(repoPath, "cat-file", "-t", oid)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(objectType) != "blob" {
		return oid, nil
	}
	content, err := runGitBytes(repoPath, "cat-file", "blob", oid)
	if err != nil {
		return "", err
	}
	return string(content), nil
}

func changedFiles(repoPath, oldTree, newTree string, conflicts map[string]struct{}) ([]File, error) {
	output, err := runGitBytes(repoPath, "diff", "--no-renames", "--name-status", "-z", oldTree, newTree)
	if err != nil {
		return nil, fmt.Errorf("无法预测合并结果：无法读取合并后的文件列表：%w", err)
	}
	fields := strings.Split(string(output), "\x00")
	if len(fields) == 0 || fields[len(fields)-1] != "" {
		return nil, errors.New("无法预测合并结果：Git 返回了无法解析的文件列表")
	}
	fields = fields[:len(fields)-1]
	files := make([]File, 0, len(fields)/2)
	for i := 0; i < len(fields); {
		if fields[i] == "" || i+1 >= len(fields) {
			return nil, errors.New("无法预测合并结果：Git 返回了不完整的文件状态记录")
		}
		status, path := fields[i], fields[i+1]
		i += 2
		fileStatus, err := fileStatusForGitCode(status)
		if err != nil {
			return nil, fmt.Errorf("无法预测合并结果：%w", err)
		}
		if _, conflicted := conflicts[path]; conflicted {
			fileStatus = FileStatusConflict
		}
		files = append(files, File{Path: path, Status: fileStatus})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func fileStatusForGitCode(status string) (string, error) {
	switch status {
	case "A":
		return FileStatusAdded, nil
	case "M":
		return FileStatusModified, nil
	case "D":
		return FileStatusDeleted, nil
	case "T":
		return FileStatusType, nil
	default:
		return "", fmt.Errorf("Git 返回了不支持的文件状态 %q", status)
	}
}

func containsFile(files []File, path string) bool {
	for _, file := range files {
		if file.Path == path {
			return true
		}
	}
	return false
}

func isObjectID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, char := range value {
		if !(char >= '0' && char <= '9') && !(char >= 'a' && char <= 'f') {
			return false
		}
	}
	return true
}

func runGit(repoPath string, args ...string) (string, error) {
	output, err := runGitBytes(repoPath, args...)
	return string(output), err
}

func runGitBytes(repoPath string, args ...string) ([]byte, error) {
	result, err := runGitRaw(repoPath, args...)
	if err != nil {
		return nil, err
	}
	if result.code != 0 {
		return nil, errors.New(commandMessage(result.stderr))
	}
	return result.stdout, nil
}

func runGitRaw(repoPath string, args ...string) (commandResult, error) {
	gitArgs := make([]string, 0, len(args)+2)
	if repoPath != "" {
		gitArgs = append(gitArgs, "-C", repoPath)
	}
	gitArgs = append(gitArgs, args...)
	command := exec.Command("git", gitArgs...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	result := commandResult{stdout: stdout.Bytes(), stderr: stderr.Bytes(), code: 0}
	if err == nil {
		return result, nil
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		result.code = exitError.ExitCode()
		return result, nil
	}
	return result, err
}

func commandMessage(stderr []byte) string {
	message := strings.TrimSpace(string(stderr))
	if message == "" {
		return "Git 命令失败"
	}
	return message
}
