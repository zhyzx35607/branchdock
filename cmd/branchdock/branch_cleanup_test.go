package main

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBranchCleanupStandaloneCLIList(t *testing.T) {
	repo := newStandaloneBranchCleanupRepo(t)
	standaloneBranchCleanupAddMerged(t, repo, "feature/merged")
	standaloneBranchCleanupAddUnmerged(t, repo, "feature/open")
	standaloneBranchCleanupSetDefaultRemote(t, repo, "main")

	var stdout, stderr bytes.Buffer
	if err := run([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("top-level help failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "branch-cleanup <list|preview|delete>") {
		t.Fatalf("top-level help omitted branch-cleanup: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"branch-cleanup", "list", "--repo", repo, "--target", "main"}, &stdout, &stderr); err != nil {
		t.Fatalf("branch-cleanup list failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	for _, expected := range []string{"目标分支：main", "已合并", "当前", "默认", "受保护", "feature/merged", "可删除", "feature/open", "分支有未合并到目标分支的提交"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("branch-cleanup list omitted %q: %s", expected, stdout.String())
		}
	}
	assertBranchCleanupRow(t, stdout.String(), "main", "是", "是", "是", "是")
	if got := strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "branch", "--list", "feature/merged")); got != "feature/merged" {
		t.Fatalf("read-only list preview changed branch state: %q", got)
	}
}

func TestBranchCleanupStandaloneCLIHelpDescribesPreviewAndBatchDelete(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("top-level help failed: %v", err)
	}
	for _, expected := range []string{"查看本地分支状态和删除资格", "branch-cleanup <list|preview|delete>"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("top-level help omitted %q: %s", expected, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"branch-cleanup", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("branch-cleanup help failed: %v", err)
	}
	for _, expected := range []string{"只读预览", "逐个确认", "--all"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("branch-cleanup help omitted %q: %s", expected, stdout.String())
		}
	}
}

func TestBranchCleanupStandaloneCLIDeleteAll(t *testing.T) {
	repo := newStandaloneBranchCleanupRepo(t)
	standaloneBranchCleanupAddMerged(t, repo, "feature/merged")
	standaloneBranchCleanupGit(t, repo, "branch", "feature/protected", "main")

	var stdout, stderr bytes.Buffer
	if err := run([]string{"branch-cleanup", "delete", "--repo", repo, "--target", "main", "--all", "--protect", "feature/protected", "--yes"}, &stdout, &stderr); err != nil {
		t.Fatalf("branch-cleanup delete --all failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "已删除：feature/merged") {
		t.Fatalf("delete --all omitted deleted branch: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "所选分支检查结果：") {
		t.Fatalf("delete --all omitted its pre-delete preview: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "跳过：feature/protected（受保护分支已设置为跳过）") {
		t.Fatalf("delete --all omitted protected branch: %s", stdout.String())
	}
	if got := strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "branch", "--list", "feature/merged")); got != "" {
		t.Fatalf("deleted branch still exists: %q", got)
	}
}

func TestBranchCleanupStandaloneCLIPreviewSelectedIsReadOnly(t *testing.T) {
	repo := newStandaloneBranchCleanupRepo(t)
	standaloneBranchCleanupAddMerged(t, repo, "feature/merged")
	standaloneBranchCleanupAddUnmerged(t, repo, "feature/open")
	standaloneBranchCleanupSetDefaultRemote(t, repo, "main")
	refsBefore := standaloneBranchCleanupGit(t, repo, "show-ref", "--heads")
	currentBefore := strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "symbolic-ref", "--quiet", "--short", "HEAD"))

	var stdout, stderr bytes.Buffer
	if err := run([]string{"branch-cleanup", "preview", "--repo", repo, "--target", "main", "--branch", "feature/merged"}, &stdout, &stderr); err != nil {
		t.Fatalf("branch-cleanup preview failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "只读预览：未修改任何分支。") {
		t.Fatalf("preview omitted read-only notice: %s", stdout.String())
	}
	assertBranchCleanupRow(t, stdout.String(), "feature/merged", "是", "否", "否", "否")
	if refsAfter := standaloneBranchCleanupGit(t, repo, "show-ref", "--heads"); refsAfter != refsBefore {
		t.Fatalf("selected CLI preview changed local refs:\nbefore:\n%s\nafter:\n%s", refsBefore, refsAfter)
	}
	if currentAfter := strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "symbolic-ref", "--quiet", "--short", "HEAD")); currentAfter != currentBefore {
		t.Fatalf("selected CLI preview changed current branch from %q to %q", currentBefore, currentAfter)
	}
}

func TestBranchCleanupStandaloneCLIDeleteConfirmsEachBranch(t *testing.T) {
	t.Run("single branch", func(t *testing.T) {
		repo := newStandaloneBranchCleanupRepo(t)
		standaloneBranchCleanupAddMerged(t, repo, "feature/single")
		var stdout, stderr bytes.Buffer
		inputRequests := 0
		err := branchCleanupDeleteWithConfirmationInput(
			[]string{"--repo", repo, "--target", "main", "--branch", "feature/single"}, &stdout, &stderr,
			func() (*bufio.Reader, error) {
				inputRequests++
				return bufio.NewReader(strings.NewReader("n\n")), nil
			},
		)
		if err != nil {
			t.Fatalf("branch-cleanup delete --branch failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
		}
		if inputRequests != 1 || !strings.Contains(stderr.String(), `确认删除分支 "feature/single"`) {
			t.Fatalf("single selection did not receive its own confirmation prompt: requests=%d stderr=%s", inputRequests, stderr.String())
		}
		if !strings.Contains(stdout.String(), "已跳过：feature/single（未确认删除）") || !branchCleanupTestBranchExists(t, repo, "feature/single") {
			t.Fatalf("negative confirmation did not retain the selected branch: stdout=%s", stdout.String())
		}
	})

	t.Run("batch branches", func(t *testing.T) {
		repo := newStandaloneBranchCleanupRepo(t)
		standaloneBranchCleanupAddMerged(t, repo, "feature/keep")
		standaloneBranchCleanupAddMerged(t, repo, "feature/remove")
		var stdout, stderr bytes.Buffer
		inputRequests := 0
		err := branchCleanupDeleteWithConfirmationInput(
			[]string{"--repo", repo, "--target", "main", "--all"}, &stdout, &stderr,
			func() (*bufio.Reader, error) {
				inputRequests++
				return bufio.NewReader(strings.NewReader("y\nn\n")), nil
			},
		)
		if err != nil {
			t.Fatalf("branch-cleanup delete --all failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
		}
		if inputRequests != 1 {
			t.Fatalf("batch should open one confirmation stream, got %d", inputRequests)
		}
		for _, name := range []string{"feature/keep", "feature/remove"} {
			if !strings.Contains(stderr.String(), `确认删除分支 "`+name+`"`) {
				t.Errorf("batch omitted confirmation prompt for %s: %s", name, stderr.String())
			}
		}
		if !strings.Contains(stdout.String(), "已删除：feature/keep") || !strings.Contains(stdout.String(), "已跳过：feature/remove（未确认删除）") {
			t.Fatalf("batch confirmations were not applied separately: %s", stdout.String())
		}
		if branchCleanupTestBranchExists(t, repo, "feature/keep") || !branchCleanupTestBranchExists(t, repo, "feature/remove") {
			t.Fatal("batch deletion result did not match individual answers")
		}
	})
}

func assertBranchCleanupRow(t *testing.T, output, branch string, merged, current, defaultBranch, protected string) {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 6 && fields[0] == branch {
			want := []string{branch, merged, current, defaultBranch, protected}
			for index, expected := range want {
				if fields[index] != expected {
					t.Fatalf("branch %q state columns = %v, want prefix %v; output=%s", branch, fields[:5], want, output)
				}
			}
			return
		}
	}
	t.Fatalf("branch %q row not found in output: %s", branch, output)
}

func branchCleanupTestBranchExists(t *testing.T, repo, branch string) bool {
	t.Helper()
	return strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "branch", "--list", branch)) != ""
}

func newStandaloneBranchCleanupRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	standaloneBranchCleanupGit(t, repo, "init", "--quiet", "--initial-branch=main")
	standaloneBranchCleanupGit(t, repo, "config", "user.name", "Branchdock Test")
	standaloneBranchCleanupGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	standaloneBranchCleanupGit(t, repo, "add", "base.txt")
	standaloneBranchCleanupGit(t, repo, "commit", "--quiet", "-m", "initial")
	return repo
}

func standaloneBranchCleanupAddMerged(t *testing.T, repo, name string) {
	t.Helper()
	standaloneBranchCleanupGit(t, repo, "switch", "-c", name)
	path := strings.ReplaceAll(name, "/", "-") + ".txt"
	if err := os.WriteFile(filepath.Join(repo, path), []byte("merged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	standaloneBranchCleanupGit(t, repo, "add", path)
	standaloneBranchCleanupGit(t, repo, "commit", "--quiet", "-m", "merged change")
	standaloneBranchCleanupGit(t, repo, "switch", "main")
	standaloneBranchCleanupGit(t, repo, "merge", "--quiet", "--ff-only", name)
}

func standaloneBranchCleanupAddUnmerged(t *testing.T, repo, name string) {
	t.Helper()
	standaloneBranchCleanupGit(t, repo, "switch", "-c", name)
	path := strings.ReplaceAll(name, "/", "-") + ".txt"
	if err := os.WriteFile(filepath.Join(repo, path), []byte("unmerged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	standaloneBranchCleanupGit(t, repo, "add", path)
	standaloneBranchCleanupGit(t, repo, "commit", "--quiet", "-m", "unmerged change")
	standaloneBranchCleanupGit(t, repo, "switch", "main")
}

func standaloneBranchCleanupSetDefaultRemote(t *testing.T, repo, branch string) {
	t.Helper()
	remote := filepath.Join(t.TempDir(), "origin.git")
	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatal(err)
	}
	standaloneBranchCleanupGit(t, remote, "init", "--quiet", "--bare", "--initial-branch="+branch)
	standaloneBranchCleanupGit(t, repo, "remote", "add", "origin", remote)
	standaloneBranchCleanupGit(t, repo, "push", "--quiet", "origin", branch)
	standaloneBranchCleanupGit(t, repo, "fetch", "--quiet", "origin")
	standaloneBranchCleanupGit(t, repo, "remote", "set-head", "origin", branch)
}

func standaloneBranchCleanupGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", repo}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
