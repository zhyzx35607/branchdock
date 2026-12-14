package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type commitLocationsCLIResult struct {
	Commit         string                     `json:"commit"`
	LocalBranches  []commitLocationsCLIBranch `json:"local_branches"`
	RemoteBranches []commitLocationsCLIBranch `json:"remote_branches"`
	Tags           []string                   `json:"tags"`
}

type commitLocationsCLIBranch struct {
	Name          string   `json:"name"`
	WorktreePaths []string `json:"worktree_paths"`
}

func TestCommitLocationsCLIJSONListsRefsAndWorktreePaths(t *testing.T) {
	repo, commit, ancestor := newCommitLocationsCLIRepo(t)
	worktreePath := filepath.Join(filepath.Dir(repo), "feature worktree")
	commitLocationsCLIGit(t, repo, "worktree", "add", worktreePath, "feature/review")
	commitLocationsCLIGit(t, repo, "tag", "release/target", commit)
	commitLocationsCLIGit(t, repo, "tag", "release/ancestor", ancestor)
	commitLocationsCLIGit(t, repo, "branch", "older", ancestor)
	commitLocationsCLIGit(t, repo, "update-ref", "refs/remotes/origin/cached-target", commit)
	commitLocationsCLIGit(t, repo, "update-ref", "refs/remotes/origin/older", ancestor)

	status, stdout, stderr := runCommitLocationsCLIForTest(t, "commit-locations", "--repo", repo, "--commit", commit, "--json")
	if status != 0 {
		t.Fatalf("commit-locations failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	var result commitLocationsCLIResult
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode JSON output: %v; output=%s", err, stdout)
	}
	if result.Commit != commit {
		t.Errorf("commit = %q, want %q", result.Commit, commit)
	}
	localBranches := make(map[string]commitLocationsCLIBranch)
	for _, branch := range result.LocalBranches {
		localBranches[branch.Name] = branch
	}
	if len(localBranches) != 2 {
		t.Errorf("local branches = %+v, want only main and feature/review", result.LocalBranches)
	}
	for _, name := range []string{"main", "feature/review"} {
		if _, ok := localBranches[name]; !ok {
			t.Errorf("local branches omit %q: %+v", name, result.LocalBranches)
		}
	}
	if got := localBranches["main"].WorktreePaths; !containsCommitLocationsPath(got, repo) {
		t.Errorf("main worktree paths %q omit repo %q", got, repo)
	}
	if got := localBranches["feature/review"].WorktreePaths; !containsCommitLocationsPath(got, worktreePath) {
		t.Errorf("feature worktree paths %q omit path %q", got, worktreePath)
	}
	if len(result.RemoteBranches) != 1 || result.RemoteBranches[0].Name != "origin/cached-target" {
		t.Errorf("remote branches = %+v, want only origin/cached-target", result.RemoteBranches)
	}
	if len(result.Tags) != 1 || result.Tags[0] != "release/target" {
		t.Errorf("tags = %q, want only release/target", result.Tags)
	}

	status, stdout, stderr = runCommitLocationsCLIForTest(t, "commit-locations", "--repo", repo, "--json", commit[:8])
	if status != 0 {
		t.Fatalf("commit-locations abbreviated hash failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode abbreviated-hash JSON output: %v; output=%s", err, stdout)
	}
	if result.Commit != commit {
		t.Errorf("abbreviated hash resolved to %q, want %q", result.Commit, commit)
	}

	status, stdout, stderr = runCommitLocationsCLIForTest(t, "commit-locations", "--repo", repo, "--commit", commit)
	if status != 0 {
		t.Fatalf("human-readable commit-locations failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"提交：" + commit, "本地分支：", "已缓存远端分支：", "标签：", "main", "feature/review", repo, worktreePath, "origin/cached-target", "release/target", "祖先关系", "cherry-pick", "本地缓存", "不联网", "不切换分支", "不修改仓库"} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("human-readable result omitted %q: %s", expected, stdout)
		}
	}
	for _, excluded := range []string{"  older\n", "origin/older", "release/ancestor"} {
		if strings.Contains(stdout, excluded) {
			t.Errorf("human-readable result included non-containing reference %q: %s", excluded, stdout)
		}
	}
}

func TestCommitLocationsCLIDefaultsToCurrentRepoAndAcceptsAbbreviatedCommitFlag(t *testing.T) {
	repo, commit, _ := newCommitLocationsCLIRepo(t)
	originalDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalDirectory); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})

	status, stdout, stderr := runCommitLocationsCLIForTest(t, "commit-locations", "--commit", commit[:8], "--json")
	if status != 0 {
		t.Fatalf("default-repository query failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	var result commitLocationsCLIResult
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode default-repository JSON output: %v; output=%s", err, stdout)
	}
	if result.Commit != commit {
		t.Errorf("abbreviated hash resolved to %q, want %q", result.Commit, commit)
	}
}

func TestCommitLocationsCLIHelpDescribesReadOnlyQuery(t *testing.T) {
	status, stdout, stderr := runCommitLocationsCLIForTest(t, "commit-locations", "--help")
	if status != 0 {
		t.Fatalf("help failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"用法：", "--repo", "--commit", "--json", "本地分支", "已缓存远端分支", "工作树目录", "标签", "祖先关系", "cherry-pick", "不联网", "不切换分支", "不修改仓库"} {
		if !strings.Contains(stdout+stderr, expected) {
			t.Errorf("help omitted %q: stdout=%s stderr=%s", expected, stdout, stderr)
		}
	}
}

func TestCommitLocationsCLIRejectsInvalidOptions(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		args     []string
		expected string
	}{
		{name: "multiple positional hashes", args: []string{"first", "second"}, expected: "只接受一个位置提交编号"},
		{name: "flag and positional hash", args: []string{"--commit", "first", "second"}, expected: "请勿同时使用 --commit 和位置提交编号"},
		{name: "empty repository", args: []string{"--repo", "", "--commit", "abcdef00"}, expected: "Git 仓库目录不能为空"},
		{name: "empty commit", args: []string{"--commit", "  "}, expected: "请通过 --commit 指定提交编号"},
		{name: "unknown flag", args: []string{"--unknown"}, expected: "解析 commit-locations 选项失败"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			args := append([]string{"commit-locations"}, testCase.args...)
			status, stdout, stderr := runCommitLocationsCLIForTest(t, args...)
			if status == 0 || !strings.Contains(stderr, testCase.expected) {
				t.Errorf("invalid options did not produce expected error %q: status=%d stdout=%s stderr=%s", testCase.expected, status, stdout, stderr)
			}
		})
	}
}

func TestCommitLocationsCLIReportsChineseEmptyAndInvalidResults(t *testing.T) {
	repo, _, _ := newCommitLocationsCLIRepo(t)
	tree := strings.TrimSpace(commitLocationsCLIGit(t, repo, "rev-parse", "HEAD^{tree}"))
	unreferenced := strings.TrimSpace(commitLocationsCLIGit(t, repo, "-c", "user.name=Branchdock Test", "-c", "user.email=branchdock-test@example.invalid", "commit-tree", tree, "-m", "未被引用的提交"))

	status, stdout, stderr := runCommitLocationsCLIForTest(t, "commit-locations", "--repo", repo, "--commit", unreferenced)
	if status != 0 {
		t.Fatalf("empty commit-locations query failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{"本地分支：", "已缓存远端分支：", "标签：", "无匹配", "没有找到包含该提交"} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("empty result omitted %q: %s", expected, stdout)
		}
	}

	blob := strings.TrimSpace(commitLocationsCLIGit(t, repo, "rev-parse", "HEAD:target.txt"))
	for _, invalidCommit := range []string{"not-a-commit", "main", blob} {
		status, stdout, stderr = runCommitLocationsCLIForTest(t, "commit-locations", "--repo", repo, "--commit", invalidCommit)
		if status == 0 {
			t.Errorf("invalid commit %q unexpectedly succeeded: stdout=%s stderr=%s", invalidCommit, stdout, stderr)
		}
		if !strings.Contains(stderr, "错误：") || !strings.Contains(stderr, "查询提交位置失败") {
			t.Errorf("invalid commit %q error is not localized: %s", invalidCommit, stderr)
		}
	}

	status, stdout, stderr = runCommitLocationsCLIForTest(t, "commit-locations")
	if status == 0 || (!strings.Contains(stderr, "请通过 --commit 指定提交编号") && !strings.Contains(stderr, "请提供提交编号")) {
		t.Errorf("missing commit did not produce a Chinese usage error: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
}

func newCommitLocationsCLIRepo(t *testing.T) (string, string, string) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	commitLocationsCLIGit(t, repo, "init", "--quiet", "--initial-branch=main")
	commitLocationsCLIGit(t, repo, "config", "user.name", "Branchdock Test")
	commitLocationsCLIGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitLocationsCLIGit(t, repo, "add", "base.txt")
	commitLocationsCLIGit(t, repo, "commit", "--quiet", "-m", "基础提交")
	ancestor := strings.TrimSpace(commitLocationsCLIGit(t, repo, "rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(repo, "target.txt"), []byte("target\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitLocationsCLIGit(t, repo, "add", "target.txt")
	commitLocationsCLIGit(t, repo, "commit", "--quiet", "-m", "目标提交")
	commit := strings.TrimSpace(commitLocationsCLIGit(t, repo, "rev-parse", "HEAD"))
	commitLocationsCLIGit(t, repo, "branch", "feature/review", commit)
	return repo, commit, ancestor
}

func runCommitLocationsCLIForTest(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	originalStdout, originalStderr := os.Stdout, os.Stderr
	stdoutFile, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	stderrFile, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = stdoutFile, stderrFile
	status := run(args)
	os.Stdout, os.Stderr = originalStdout, originalStderr
	stdout, err := readCommitLocationsCLIOutput(stdoutFile)
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := readCommitLocationsCLIOutput(stderrFile)
	if err != nil {
		t.Fatal(err)
	}
	return status, stdout, stderr
}

func readCommitLocationsCLIOutput(file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return string(content), nil
}

func commitLocationsCLIGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

func containsCommitLocationsPath(paths []string, expected string) bool {
	for _, path := range paths {
		if filepath.Clean(path) == filepath.Clean(expected) {
			return true
		}
	}
	return false
}
