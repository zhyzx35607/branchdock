package commit_locations

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/workspace_search"
)

type Result struct {
	Commit         string   `json:"commit"`
	LocalBranches  []Branch `json:"local_branches"`
	RemoteBranches []Branch `json:"remote_branches"`
	Tags           []string `json:"tags"`
}

type Branch struct {
	Name          string   `json:"name"`
	WorktreePaths []string `json:"worktree_paths"`
}

func Find(repoPath, commit string) (Result, error) {
	result := Result{LocalBranches: []Branch{}, RemoteBranches: []Branch{}, Tags: []string{}}
	if !validHash(commit) {
		return result, errors.New("提交编号必须是完整或至少 4 位的十六进制提交哈希，不接受分支名或修订表达式")
	}
	output, err := readGit(repoPath, "rev-parse", "--disambiguate="+strings.ToLower(commit))
	if err != nil {
		return result, fmt.Errorf("解析本地提交编号失败: %w", err)
	}
	objects := strings.Fields(string(output))
	if len(objects) == 0 {
		return result, errors.New("本地仓库中不存在该提交编号，未联网获取对象")
	}
	if len(objects) != 1 {
		return result, errors.New("提交编号缩写存在歧义，请使用更长或完整的提交哈希")
	}
	objectType, err := readGit(repoPath, "cat-file", "-t", objects[0])
	if err != nil {
		return result, fmt.Errorf("读取本地提交对象失败，未联网获取对象: %w", err)
	}
	if strings.TrimSpace(string(objectType)) != "commit" {
		return result, errors.New("该哈希对应的不是提交对象")
	}
	result.Commit = objects[0]
	output, err = readGit(repoPath, "for-each-ref", "--contains="+result.Commit, "--format=%(refname)%00%(symref)", "refs/heads/", "refs/remotes/", "refs/tags/")
	if err != nil {
		return result, fmt.Errorf("查询本地提交归属失败，未联网获取对象: %w", err)
	}
	workspaces, err := workspace_search.List(repoPath)
	if err != nil {
		return result, err
	}
	pathsByBranch := make(map[string][]string)
	for _, workspace := range workspaces {
		pathsByBranch[workspace.Branch] = append(pathsByBranch[workspace.Branch], workspace.Path)
	}
	for _, paths := range pathsByBranch {
		sort.Strings(paths)
	}
	for _, record := range strings.Split(strings.TrimSuffix(string(output), "\n"), "\n") {
		if record == "" {
			continue
		}
		fields := strings.SplitN(record, "\x00", 2)
		if len(fields) != 2 {
			return result, errors.New("本地 Git 引用查询结果格式无效")
		}
		name := fields[0]
		switch {
		case strings.HasPrefix(name, "refs/heads/"):
			branch := Branch{Name: strings.TrimPrefix(name, "refs/heads/"), WorktreePaths: []string{}}
			branch.WorktreePaths = append(branch.WorktreePaths, pathsByBranch[branch.Name]...)
			result.LocalBranches = append(result.LocalBranches, branch)
		case strings.HasPrefix(name, "refs/remotes/"):
			if fields[1] == "" {
				result.RemoteBranches = append(result.RemoteBranches, Branch{Name: strings.TrimPrefix(name, "refs/remotes/"), WorktreePaths: []string{}})
			}
		case strings.HasPrefix(name, "refs/tags/"):
			result.Tags = append(result.Tags, strings.TrimPrefix(name, "refs/tags/"))
		}
	}
	sort.Slice(result.LocalBranches, func(left, right int) bool { return result.LocalBranches[left].Name < result.LocalBranches[right].Name })
	sort.Slice(result.RemoteBranches, func(left, right int) bool {
		return result.RemoteBranches[left].Name < result.RemoteBranches[right].Name
	})
	sort.Strings(result.Tags)
	return result, nil
}

func validHash(value string) bool {
	if len(value) < 4 || len(value) > 64 {
		return false
	}
	for _, character := range value {
		if !(character >= '0' && character <= '9' || character >= 'a' && character <= 'f' || character >= 'A' && character <= 'F') {
			return false
		}
	}
	return true
}

func readGit(repoPath string, args ...string) ([]byte, error) {
	options := []string{"--no-optional-locks", "--no-replace-objects", "-c", "core.commitGraph=false", "-C", repoPath}
	command := exec.Command("git", append(options, args...)...)
	command.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_GRAFT_FILE="+os.DevNull)
	var output, stderr bytes.Buffer
	command.Stdout = &output
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return nil, fmt.Errorf("%w: %s", err, detail)
		}
		return nil, err
	}
	if detail := strings.TrimSpace(stderr.String()); hasGitErrorDiagnostic(detail) {
		return nil, fmt.Errorf("Git 报告读取错误: %s", detail)
	}
	return output.Bytes(), nil
}

func hasGitErrorDiagnostic(stderr string) bool {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "error:") || strings.HasPrefix(line, "fatal:") {
			return true
		}
	}
	return false
}
