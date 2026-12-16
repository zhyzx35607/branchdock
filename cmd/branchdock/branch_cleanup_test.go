package main

import (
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

	var stdout, stderr bytes.Buffer
	if err := run([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("top-level help failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "branch-cleanup <list|delete>") {
		t.Fatalf("top-level help omitted branch-cleanup: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"branch-cleanup", "list", "--repo", repo, "--target", "main"}, &stdout, &stderr); err != nil {
		t.Fatalf("branch-cleanup list failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	for _, expected := range []string{"目标分支：main", "feature/merged", "可删除", "feature/open", "分支有未合并到目标分支的提交"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("branch-cleanup list omitted %q: %s", expected, stdout.String())
		}
	}
	if got := strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "branch", "--list", "feature/merged")); got != "feature/merged" {
		t.Fatalf("read-only list preview changed branch state: %q", got)
	}
}

func TestBranchCleanupStandaloneCLIHelpDescribesPreviewAndBatchDelete(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("top-level help failed: %v", err)
	}
	for _, expected := range []string{"只读预览本地分支的合并状态和删除资格", "批量删除安全候选分支"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("top-level help omitted %q: %s", expected, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"branch-cleanup", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("branch-cleanup help failed: %v", err)
	}
	for _, expected := range []string{"只读预览", "删除前展示检查结果", "--all"} {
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
	if !strings.Contains(stdout.String(), "准备检查以下分支：") {
		t.Fatalf("delete --all omitted its pre-delete preview: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "跳过：feature/protected（受保护分支已设置为跳过）") {
		t.Fatalf("delete --all omitted protected branch: %s", stdout.String())
	}
	if got := strings.TrimSpace(standaloneBranchCleanupGit(t, repo, "branch", "--list", "feature/merged")); got != "" {
		t.Fatalf("deleted branch still exists: %q", got)
	}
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

func standaloneBranchCleanupGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", repo}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
