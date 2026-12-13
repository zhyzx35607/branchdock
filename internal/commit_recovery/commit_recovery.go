package commit_recovery

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var commitIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

type Candidate struct {
	Hash         string `json:"hash"`
	ShortHash    string `json:"short_hash"`
	Subject      string `json:"subject"`
	Time         string `json:"time"`
	Source       string `json:"source"`
	Unreferenced bool   `json:"unreferenced"`
}

type FileChange struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Binary bool   `json:"binary"`
	Diff   string `json:"diff,omitempty"`
}

type PreviewResult struct {
	Hash    string       `json:"hash"`
	Subject string       `json:"subject"`
	Files   []FileChange `json:"files"`
}

type Result struct {
	Branch string `json:"branch"`
	Hash   string `json:"hash"`
}

type reflogRecord struct {
	candidate Candidate
	epoch     int64
}

type changedPath struct {
	change FileChange
	paths  []string
}

func List(worktreePath string) ([]Candidate, error) {
	root, err := exactWorktreeRoot(worktreePath)
	if err != nil {
		return nil, err
	}
	output, err := git(root, "reflog", "show", "--all", "--date=unix", "--format=%H%x00%gD%x1e")
	if err != nil {
		return nil, fmt.Errorf("读取 Git reflog 失败：%w", err)
	}
	reachable, err := locallyReachableCommits(root)
	if err != nil {
		return nil, err
	}
	records := make([]reflogRecord, 0)
	byHash := make(map[string]int)
	for _, raw := range strings.Split(output, "\x1e") {
		fields := strings.Split(strings.Trim(raw, "\r\n\x00"), "\x00")
		if len(fields) != 2 || fields[0] == "" {
			continue
		}
		source, epoch, ok := parseReflogSelector(fields[1])
		if !ok {
			continue
		}
		hash := strings.ToLower(fields[0])
		if _, exists := byHash[hash]; exists {
			index := byHash[hash]
			if epoch <= records[index].epoch {
				continue
			}
			records[index].candidate.Time = time.Unix(epoch, 0).UTC().Format(time.RFC3339)
			records[index].candidate.Source = source
			records[index].epoch = epoch
			continue
		}
		if _, err := git(root, "cat-file", "-e", hash+"^{commit}"); err != nil {
			continue
		}
		subject, err := git(root, "show", "-s", "--format=%s", hash)
		if err != nil {
			return nil, fmt.Errorf("读取提交 %s 的标题失败：%w", shortHash(hash), err)
		}
		candidate := Candidate{
			Hash: hash, ShortHash: shortHash(hash), Subject: strings.TrimRight(subject, "\r\n"),
			Time: time.Unix(epoch, 0).UTC().Format(time.RFC3339), Source: source,
		}
		_, isReachable := reachable[hash]
		candidate.Unreferenced = !isReachable
		byHash[hash] = len(records)
		records = append(records, reflogRecord{candidate: candidate, epoch: epoch})
	}
	sort.Slice(records, func(i, j int) bool {
		left, right := records[i], records[j]
		if left.candidate.Unreferenced != right.candidate.Unreferenced {
			return left.candidate.Unreferenced
		}
		if left.epoch != right.epoch {
			return left.epoch > right.epoch
		}
		return left.candidate.Hash < right.candidate.Hash
	})
	candidates := make([]Candidate, 0, len(records))
	for _, record := range records {
		candidates = append(candidates, record.candidate)
	}
	return candidates, nil
}

func Preview(worktreePath, hash string) (PreviewResult, error) {
	root, err := exactWorktreeRoot(worktreePath)
	if err != nil {
		return PreviewResult{}, err
	}
	fullHash, err := resolveCommit(root, hash)
	if err != nil {
		return PreviewResult{}, err
	}
	subject, err := git(root, "show", "-s", "--format=%s", fullHash)
	if err != nil {
		return PreviewResult{}, fmt.Errorf("读取提交标题失败：%w", err)
	}
	output, err := git(root, "diff-tree", "--root", "--no-commit-id", "--name-status", "-r", "-z", "-M", fullHash)
	if err != nil {
		return PreviewResult{}, fmt.Errorf("读取提交文件列表失败：%w", err)
	}
	paths, err := parseChangedPaths(output)
	if err != nil {
		return PreviewResult{}, err
	}
	files := make([]FileChange, 0, len(paths))
	for _, path := range paths {
		diffArgs := []string{"show", "--format=", "--no-ext-diff", "--no-textconv", "--no-color", "--find-renames", fullHash, "--"}
		for _, changed := range path.paths {
			diffArgs = append(diffArgs, ":(literal)"+changed)
		}
		diff, err := git(root, diffArgs...)
		if err != nil {
			return PreviewResult{}, fmt.Errorf("读取文件 %q 的提交差异失败：%w", path.change.Path, err)
		}
		if strings.Contains(diff, "Binary files ") || strings.Contains(diff, "GIT binary patch") {
			path.change.Binary = true
		} else {
			path.change.Diff = diff
		}
		files = append(files, path.change)
	}
	return PreviewResult{Hash: fullHash, Subject: strings.TrimRight(subject, "\r\n"), Files: files}, nil
}

func Recover(worktreePath, hash, branch string) (Result, error) {
	root, err := exactWorktreeRoot(worktreePath)
	if err != nil {
		return Result{}, err
	}
	fullHash, err := resolveCommit(root, hash)
	if err != nil {
		return Result{}, err
	}
	if branch == "" || strings.TrimSpace(branch) != branch {
		return Result{}, errors.New("请提供有效的新分支名称")
	}
	ref := "refs/heads/" + branch
	if _, err := git(root, "check-ref-format", ref); err != nil {
		return Result{}, fmt.Errorf("新分支名称无效：%q", branch)
	}
	if exists, err := localBranchExists(root, ref); err != nil {
		return Result{}, fmt.Errorf("检查目标分支失败：%w", err)
	} else if exists {
		return Result{}, fmt.Errorf("本地分支 %q 已存在，未覆盖；请选择其他分支名称", branch)
	}
	if _, err := git(root, "branch", "--no-track", "--", branch, fullHash); err != nil {
		return Result{}, fmt.Errorf("创建恢复分支 %q 失败，现有分支未覆盖：%w", branch, err)
	}
	created, err := git(root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return Result{}, fmt.Errorf("创建恢复分支后验证失败，请检查分支 %q：%w", branch, err)
	}
	if strings.TrimSpace(created) != fullHash {
		return Result{}, fmt.Errorf("恢复分支 %q 指向的提交与预期不符，请检查仓库状态", branch)
	}
	return Result{Branch: branch, Hash: fullHash}, nil
}

func exactWorktreeRoot(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("必须指定 Git 工作区目录")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("解析工作区目录失败：%w", err)
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("解析工作区目录失败：%w", err)
	}
	output, err := git(abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("目录 %q 不是有效的 Git 工作区：%w", path, err)
	}
	root, err := filepath.Abs(strings.TrimSpace(output))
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
	return root, nil
}

func locallyReachableCommits(root string) (map[string]struct{}, error) {
	output, err := git(root, "rev-list", "--branches", "--tags")
	if err != nil {
		return nil, fmt.Errorf("读取本地分支和标签提交失败：%w", err)
	}
	reachable := make(map[string]struct{})
	for _, hash := range strings.Fields(output) {
		reachable[strings.ToLower(hash)] = struct{}{}
	}
	return reachable, nil
}

func parseReflogSelector(selector string) (string, int64, bool) {
	marker := strings.LastIndex(selector, "@{")
	if marker <= 0 || !strings.HasSuffix(selector, "}") {
		return "", 0, false
	}
	epoch, err := strconv.ParseInt(selector[marker+2:len(selector)-1], 10, 64)
	if err != nil {
		return "", 0, false
	}
	return selector[:marker], epoch, true
}

func parseChangedPaths(output string) ([]changedPath, error) {
	fields := strings.Split(output, "\x00")
	paths := make([]changedPath, 0, len(fields)/2)
	for index := 0; index < len(fields); {
		status := fields[index]
		index++
		if status == "" {
			continue
		}
		if index >= len(fields) {
			return nil, errors.New("Git 返回了无法解析的提交文件列表")
		}
		first := fields[index]
		index++
		change := changedPath{change: FileChange{Path: first, Status: status}, paths: []string{first}}
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if index >= len(fields) {
				return nil, errors.New("Git 返回了无法解析的重命名文件记录")
			}
			second := fields[index]
			index++
			change.change.Path = second
			change.paths = append(change.paths, second)
		}
		paths = append(paths, change)
	}
	return paths, nil
}

func resolveCommit(root, hash string) (string, error) {
	if !commitIDPattern.MatchString(hash) {
		return "", errors.New("提交编号格式无效")
	}
	resolved, err := git(root, "rev-parse", "--verify", hash+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("找不到提交 %q", hash)
	}
	return strings.ToLower(strings.TrimSpace(resolved)), nil
}

func localBranchExists(root, ref string) (bool, error) {
	command := exec.Command("git", "show-ref", "--verify", "--quiet", ref)
	command.Dir = root
	var stderr bytes.Buffer
	command.Stderr = &stderr
	err := command.Run()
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

func shortHash(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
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
