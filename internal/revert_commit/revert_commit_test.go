package revert_commit

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewReturnsInverseDiffWithoutChangingWorktree(t *testing.T) {
	repo := newRevertRepo(t)
	writeRevertFile(t, repo, "story.txt", "before\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "基础提交")
	writeRevertFile(t, repo, "story.txt", "after\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "目标更新")
	commitHash := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD"))

	writeRevertFile(t, repo, "staged.txt", "staged\n")
	gitRevertTest(t, repo, "add", "staged.txt")
	writeRevertFile(t, repo, "story.txt", "local edit\n")
	writeRevertFile(t, repo, "untracked.txt", "untracked\n")
	t.Setenv("GIT_OPTIONAL_LOCKS", "0")

	headBefore := gitRevertTest(t, repo, "rev-parse", "HEAD")
	branchBefore := gitRevertTest(t, repo, "symbolic-ref", "HEAD")
	statusBefore := gitRevertTest(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	indexPath := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "--git-path", "index"))
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(repo, indexPath)
	}
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	storyBefore, err := os.ReadFile(filepath.Join(repo, "story.txt"))
	if err != nil {
		t.Fatal(err)
	}

	preview, err := Preview(repo, commitHash)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Hash != strings.TrimSpace(commitHash) || preview.Branch != "main" || preview.Subject != "目标更新" || preview.Author != "测试用户" {
		t.Fatalf("提交元信息不正确：%+v", preview)
	}
	if len(preview.Files) != 1 || preview.Files[0] != (File{Path: "story.txt", Status: "M"}) {
		t.Fatalf("撤销文件列表不正确：%+v", preview.Files)
	}
	if preview.Diff == "" || preview.Patch != preview.Diff || !strings.Contains(preview.Diff, "-after") || !strings.Contains(preview.Diff, "+before") {
		t.Fatalf("撤销 diff 不是目标提交的逆向补丁：%q", preview.Diff)
	}
	if got := gitRevertTest(t, repo, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("预览更改了 HEAD：之前 %q，之后 %q", headBefore, got)
	}
	if got := gitRevertTest(t, repo, "symbolic-ref", "HEAD"); got != branchBefore {
		t.Fatalf("预览更改了当前分支：之前 %q，之后 %q", branchBefore, got)
	}
	if got := gitRevertTest(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all"); got != statusBefore {
		t.Fatalf("预览更改了工作区状态：之前 %q，之后 %q", statusBefore, got)
	}
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexAfter, indexBefore) {
		t.Fatal("预览更改了 Git 索引")
	}
	storyAfter, err := os.ReadFile(filepath.Join(repo, "story.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storyAfter, storyBefore) {
		t.Fatalf("预览更改了工作区文件：之前 %q，之后 %q", storyBefore, storyAfter)
	}
}

func TestApplyRevertsCommit(t *testing.T) {
	repo := newRevertRepo(t)
	writeRevertFile(t, repo, "story.txt", "before\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "基础提交")
	writeRevertFile(t, repo, "story.txt", "after\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "目标更新")
	commitHash := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD"))

	result, err := Apply(repo, commitHash)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied || result.Pending || result.Conflict {
		t.Fatalf("撤销未成功完成：%+v", result)
	}
	if got, err := os.ReadFile(filepath.Join(repo, "story.txt")); err != nil || string(got) != "before\n" {
		t.Fatalf("撤销后的文件内容错误：内容=%q 错误=%v", got, err)
	}
	if got := strings.TrimSpace(gitRevertTest(t, repo, "log", "-1", "--format=%s")); got != "撤销提交："+commitHash[:12] {
		t.Fatalf("撤销提交说明错误：%q", got)
	}
	if got := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD^")); got != commitHash {
		t.Fatalf("撤销提交未保留原提交作为父级：预期 %q，实际 %q", commitHash, got)
	}
}

func TestApplyRejectsDirtyWorktree(t *testing.T) {
	repo := newRevertRepo(t)
	writeRevertFile(t, repo, "story.txt", "before\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "基础提交")
	writeRevertFile(t, repo, "story.txt", "after\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "目标更新")
	commitHash := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD"))
	writeRevertFile(t, repo, "local.txt", "local edit\n")
	headBefore := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD"))

	if _, err := Apply(repo, commitHash); err == nil {
		t.Fatal("Apply 接受了存在未提交改动的工作区")
	}
	if got := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD")); got != headBefore {
		t.Fatalf("拒绝脏工作区后 HEAD 改变：之前 %q，之后 %q", headBefore, got)
	}
	if got, err := os.ReadFile(filepath.Join(repo, "local.txt")); err != nil || string(got) != "local edit\n" {
		t.Fatalf("拒绝脏工作区后本地改动丢失：内容=%q 错误=%v", got, err)
	}
}

func TestApplyCommitHookFailureCanContinue(t *testing.T) {
	repo := newRevertRepo(t)
	writeRevertFile(t, repo, "story.txt", "before\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "基础提交")
	writeRevertFile(t, repo, "story.txt", "after\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "目标更新")
	commitHash := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD"))

	hookPath := filepath.Join(repo, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hookPath, []byte("#!/bin/sh\necho blocked-by-hook >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	result, err := Apply(repo, commitHash)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Pending || result.Operation != "revert" || result.Applied {
		t.Fatalf("提交钩子失败后未保留可恢复的撤销状态：%+v", result)
	}
	if got := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD")); got != commitHash {
		t.Fatalf("提交钩子失败后 HEAD 不应改变：预期 %q，实际 %q", commitHash, got)
	}
	if got := strings.TrimSpace(gitRevertTest(t, repo, "diff", "--cached", "--", "story.txt")); got == "" {
		t.Fatal("提交钩子失败后未保留暂存的反向改动")
	}

	if err := os.Remove(hookPath); err != nil {
		t.Fatal(err)
	}
	continued, err := Continue(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !continued.Applied || continued.Pending {
		t.Fatalf("移除故障钩子后无法继续完成撤销：%+v", continued)
	}
	if got := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD^")); got != commitHash {
		t.Fatalf("继续后的撤销提交未保留原提交作为父级：预期 %q，实际 %q", commitHash, got)
	}
	if got := strings.TrimSpace(gitRevertTest(t, repo, "log", "-1", "--format=%s")); got != "撤销提交："+commitHash[:12] {
		t.Fatalf("继续后的撤销提交说明错误：%q", got)
	}
	if got, err := os.ReadFile(filepath.Join(repo, "story.txt")); err != nil || string(got) != "before\n" {
		t.Fatalf("继续后的文件内容错误：内容=%q 错误=%v", got, err)
	}
}

func TestApplyConflictCanContinueOrAbort(t *testing.T) {
	t.Run("继续", func(t *testing.T) {
		repo, commitHash := newRevertConflictRepo(t)
		result, err := Apply(repo, commitHash)
		if err != nil {
			t.Fatal(err)
		}
		if !result.Conflict || !result.Pending || result.Operation != "revert" || len(result.ConflictFiles) != 1 || result.ConflictFiles[0] != "story.txt" {
			t.Fatalf("未报告真实撤销冲突：%+v", result)
		}
		status, err := Status(repo)
		if err != nil {
			t.Fatal(err)
		}
		if !status.Conflict || !status.Pending || status.Operation != "revert" || len(status.ConflictFiles) != 1 || status.ConflictFiles[0] != "story.txt" {
			t.Fatalf("冲突状态报告不正确：%+v", status)
		}
		writeRevertFile(t, repo, "story.txt", "resolved\n")
		gitRevertTest(t, repo, "add", "story.txt")
		continued, err := Continue(repo)
		if err != nil {
			t.Fatal(err)
		}
		if !continued.Applied || continued.Pending {
			t.Fatalf("继续 revert 失败：%+v", continued)
		}
		if got := strings.TrimSpace(gitRevertTest(t, repo, "status", "--porcelain")); got != "" {
			t.Fatalf("继续后工作区应干净，实际状态：%s", got)
		}
		if got, err := os.ReadFile(filepath.Join(repo, "story.txt")); err != nil || string(got) != "resolved\n" {
			t.Fatalf("继续后冲突解决内容丢失：内容=%q 错误=%v", got, err)
		}
		if got := strings.TrimSpace(gitRevertTest(t, repo, "log", "-1", "--format=%s")); got != "撤销提交："+commitHash[:12] {
			t.Fatalf("继续后撤销提交说明错误：%q", got)
		}
	})

	t.Run("放弃", func(t *testing.T) {
		repo, commitHash := newRevertConflictRepo(t)
		result, err := Apply(repo, commitHash)
		if err != nil || !result.Conflict {
			t.Fatalf("应产生撤销冲突，结果=%+v 错误=%v", result, err)
		}
		aborted, err := Abort(repo)
		if err != nil {
			t.Fatal(err)
		}
		if !aborted.Aborted || aborted.Pending {
			t.Fatalf("放弃 revert 失败：%+v", aborted)
		}
		if got := strings.TrimSpace(gitRevertTest(t, repo, "status", "--porcelain")); got != "" {
			t.Fatalf("放弃后工作区应干净，实际状态：%s", got)
		}
		if got, err := os.ReadFile(filepath.Join(repo, "story.txt")); err != nil || string(got) != "later\n" {
			t.Fatalf("放弃后原文件未恢复：内容=%q 错误=%v", got, err)
		}
	})
}

func TestApplySupportsRootCommit(t *testing.T) {
	repo := newRevertRepo(t)
	writeRevertFile(t, repo, "root.txt", "root content\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "根提交")
	rootHash := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD"))

	preview, err := Preview(repo, rootHash)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Files) != 1 || preview.Files[0] != (File{Path: "root.txt", Status: "D"}) {
		t.Fatalf("根提交的逆向文件列表错误：%+v", preview.Files)
	}
	result, err := Apply(repo, rootHash)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied {
		t.Fatalf("根提交未成功撤销：%+v", result)
	}
	if _, err := os.Stat(filepath.Join(repo, "root.txt")); !os.IsNotExist(err) {
		t.Fatalf("根提交撤销后文件仍存在，Stat 错误：%v", err)
	}
}

func TestPreviewAndApplyRejectMergeCommit(t *testing.T) {
	repo := newRevertRepo(t)
	writeRevertFile(t, repo, "base.txt", "base\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "基础提交")
	gitRevertTest(t, repo, "switch", "-c", "feature")
	writeRevertFile(t, repo, "feature.txt", "feature\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "功能提交")
	gitRevertTest(t, repo, "switch", "main")
	writeRevertFile(t, repo, "main.txt", "main\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "主线提交")
	gitRevertTest(t, repo, "merge", "--no-ff", "feature", "-m", "合并提交")
	mergeHash := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD"))

	if _, err := Preview(repo, mergeHash); err == nil {
		t.Fatal("Preview 接受了合并提交")
	}
	if _, err := Apply(repo, mergeHash); err == nil {
		t.Fatal("Apply 接受了合并提交")
	}
}

func newRevertConflictRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := newRevertRepo(t)
	writeRevertFile(t, repo, "story.txt", "base\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "基础提交")
	writeRevertFile(t, repo, "story.txt", "updated\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "目标更新")
	targetHash := strings.TrimSpace(gitRevertTest(t, repo, "rev-parse", "HEAD"))
	writeRevertFile(t, repo, "story.txt", "later\n")
	gitRevertTest(t, repo, "add", ".")
	gitRevertTest(t, repo, "commit", "-m", "后续更新")
	return repo, targetHash
}

func newRevertRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRevertTest(t, repo, "init", "-b", "main")
	gitRevertTest(t, repo, "config", "user.name", "测试用户")
	gitRevertTest(t, repo, "config", "user.email", "test@example.invalid")
	return repo
}

func writeRevertFile(t *testing.T, repo, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitRevertTest(t *testing.T, repo string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = repo
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s 失败：%v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}
