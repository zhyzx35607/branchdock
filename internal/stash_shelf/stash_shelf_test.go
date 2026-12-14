package stash_shelf

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStashSaveListApplyAndConflictKeepEntries(t *testing.T) {
	temp := t.TempDir()
	repoPath := filepath.Join(temp, "repo")
	targetPath := filepath.Join(temp, "target")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repoPath, "init", "-b", "main")
	gitTest(t, repoPath, "config", "user.name", "Branchdock Test")
	gitTest(t, repoPath, "config", "user.email", "branchdock-test")
	writeTestFile(t, repoPath, "note.txt", "base\n")
	gitTest(t, repoPath, "add", "note.txt")
	gitTest(t, repoPath, "commit", "-m", "初始化")
	gitTest(t, repoPath, "worktree", "add", targetPath, "-b", "target")

	writeTestFile(t, repoPath, "note.txt", "已暂存内容\n")
	gitTest(t, repoPath, "add", "note.txt")
	writeTestFile(t, repoPath, "note.txt", "最终内容\n")
	writeTestFile(t, repoPath, "draft.txt", "新增内容\n")
	preview, err := Preview(repoPath)
	if err != nil {
		t.Fatal(err)
	}
	var sawStaged, sawUnstaged, sawUntracked bool
	for _, file := range preview.Files {
		sawStaged = sawStaged || file.Path == "note.txt" && file.Staged && file.Unstaged
		sawUntracked = sawUntracked || file.Path == "draft.txt" && file.Untracked
		sawUnstaged = sawUnstaged || file.Path == "note.txt" && file.Unstaged
	}
	if !sawStaged || !sawUnstaged || !sawUntracked {
		t.Fatalf("预览未识别暂存、未暂存和未跟踪状态：%+v", preview.Files)
	}
	first, err := Save(repoPath, "稍后继续", false)
	if err != nil {
		t.Fatal(err)
	}
	if first.Branch != "main" || first.Message != "稍后继续" {
		t.Fatalf("暂存备注或来源分支错误：%+v", first)
	}
	if len(first.Files) != 1 || !containsStashFile(first.Files, "note.txt") || containsStashFile(first.Files, "draft.txt") {
		t.Fatalf("未勾选时应只保存 tracked 文件：%+v", first.Files)
	}
	if _, err := os.Stat(filepath.Join(repoPath, "draft.txt")); err != nil {
		t.Fatalf("未勾选未跟踪文件时，文件应留在工作区：%v", err)
	}

	entries, err := List(repoPath)
	if err != nil || len(entries) != 1 || entries[0].OID != first.OID {
		t.Fatalf("列出 Git 暂存失败：entries=%+v err=%v", entries, err)
	}
	result, err := Apply(repoPath, first.Ref, targetPath)
	if err != nil || !result.Applied || result.Conflict {
		t.Fatalf("恢复到第二工作区失败：result=%+v err=%v", result, err)
	}
	if got := readTestFile(t, targetPath, "note.txt"); got != "最终内容\n" {
		t.Fatalf("tracked 文件未恢复：%q", got)
	}
	if entries, err = List(repoPath); err != nil || len(entries) != 1 || entries[0].OID != first.OID {
		t.Fatalf("成功恢复后 Git 应保留原暂存：entries=%+v err=%v", entries, err)
	}

	gitTest(t, targetPath, "reset", "--hard", "HEAD")
	writeTestFile(t, repoPath, "note.txt", "第二份暂存内容\n")
	second, err := Save(repoPath, "包含新增文件", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Files) != 2 || !containsStashFile(second.Files, "note.txt") || !containsStashFile(second.Files, "draft.txt") {
		t.Fatalf("勾选后暂存未包含 tracked 与第三父提交中的未跟踪文件：%+v", second.Files)
	}
	if diff := stashFileDiff(second.Files, "draft.txt"); !strings.Contains(diff, "新增内容") {
		t.Fatalf("未跟踪文件差异缺少真实内容：%q", diff)
	}
	result, err = Apply(repoPath, second.Ref, targetPath)
	if err != nil || !result.Applied || result.Conflict {
		t.Fatalf("恢复包含未跟踪文件的暂存失败：result=%+v err=%v", result, err)
	}
	if got := readTestFile(t, targetPath, "note.txt"); got != "第二份暂存内容\n" {
		t.Fatalf("tracked 文件未恢复：%q", got)
	}
	if got := readTestFile(t, targetPath, "draft.txt"); got != "新增内容\n" {
		t.Fatalf("untracked 文件未恢复：%q", got)
	}
	if entries, err = List(repoPath); err != nil || len(entries) != 2 {
		t.Fatalf("成功恢复后 Git 应保留两份暂存：entries=%+v err=%v", entries, err)
	}

	gitTest(t, targetPath, "reset", "--hard", "HEAD")
	if err := os.Remove(filepath.Join(targetPath, "draft.txt")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, targetPath, "note.txt", "目标工作区的冲突内容\n")
	gitTest(t, targetPath, "add", "note.txt")
	gitTest(t, targetPath, "commit", "-m", "目标工作区修改")
	writeTestFile(t, repoPath, "note.txt", "暂存中的冲突内容\n")
	third, err := Save(repoPath, "冲突测试", true)
	if err != nil {
		t.Fatal(err)
	}
	result, err = Apply(repoPath, third.Ref, targetPath)
	if err != nil || !result.Conflict || result.Applied || !containsString(result.ConflictFiles, "note.txt") {
		t.Fatalf("冲突结果未包含 Git 的真实冲突文件：result=%+v err=%v", result, err)
	}
	if entries, err = List(repoPath); err != nil || len(entries) != 3 {
		t.Fatalf("冲突恢复后三份暂存都应保留：entries=%+v err=%v", entries, err)
	}
}

func TestSaveCleanWorktreeHasAccurateError(t *testing.T) {
	temp := t.TempDir()
	gitTest(t, temp, "init", "-b", "main")
	gitTest(t, temp, "config", "user.name", "Branchdock Test")
	gitTest(t, temp, "config", "user.email", "branchdock-test")
	writeTestFile(t, temp, "base.txt", "base\n")
	gitTest(t, temp, "add", "base.txt")
	gitTest(t, temp, "commit", "-m", "初始化")
	if _, err := Save(temp, "空工作区", false); err == nil || !strings.Contains(err.Error(), "没有可暂存") {
		t.Fatalf("干净工作区应报告没有改动：%v", err)
	}
}

func TestStashListIncludesChangesSavedOnlyInIndexParent(t *testing.T) {
	temp := t.TempDir()
	repoPath := filepath.Join(temp, "repo")
	targetPath := filepath.Join(temp, "target")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repoPath, "init", "-b", "main")
	gitTest(t, repoPath, "config", "user.name", "Branchdock Test")
	gitTest(t, repoPath, "config", "user.email", "branchdock-test")
	writeTestFile(t, repoPath, "note.txt", "base\n")
	gitTest(t, repoPath, "add", "note.txt")
	gitTest(t, repoPath, "commit", "-m", "初始化")
	gitTest(t, repoPath, "worktree", "add", targetPath, "-b", "target")

	writeTestFile(t, repoPath, "note.txt", "staged value\n")
	gitTest(t, repoPath, "add", "note.txt")
	writeTestFile(t, repoPath, "note.txt", "base\n")
	item, err := Save(repoPath, "仅暂存区有差异", false)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := List(repoPath)
	if err != nil || len(entries) != 1 || len(entries[0].Files) != 1 {
		t.Fatalf("仅存在于 index snapshot 的文件应出现在暂存列表：entries=%+v err=%v", entries, err)
	}
	if file := entries[0].Files[0]; file.Path != "note.txt" || !strings.Contains(file.Diff, "staged value") {
		t.Fatalf("index snapshot 的文件差异缺失：%+v", file)
	}
	result, err := Apply(repoPath, item.Ref, targetPath)
	if err != nil || !result.Applied {
		t.Fatalf("应用暂存失败：result=%+v err=%v", result, err)
	}
	if got := readTestFile(t, targetPath, "note.txt"); got != "base\n" {
		t.Fatalf("应用后工作树内容错误：%q", got)
	}
	if got := gitTest(t, targetPath, "show", ":note.txt"); got != "staged value\n" {
		t.Fatalf("应用后 index 内容错误：%q", got)
	}
	if entries, err = List(repoPath); err != nil || len(entries) != 1 || entries[0].OID != item.OID {
		t.Fatalf("应用后原暂存应保留：entries=%+v err=%v", entries, err)
	}
}

func TestStashListUsesLiteralPathspecForGlobCharacters(t *testing.T) {
	temp := t.TempDir()
	repoPath := filepath.Join(temp, "repo")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repoPath, "init", "-b", "main")
	gitTest(t, repoPath, "config", "user.name", "Branchdock Test")
	gitTest(t, repoPath, "config", "user.email", "branchdock-test")
	writeTestFile(t, repoPath, "glob*.txt", "base star\n")
	writeTestFile(t, repoPath, "globA.txt", "base sibling\n")
	gitTest(t, repoPath, "add", "-A")
	gitTest(t, repoPath, "commit", "-m", "base")
	writeTestFile(t, repoPath, "glob*.txt", "literal star payload\n")
	writeTestFile(t, repoPath, "globA.txt", "wildcard sibling payload\n")
	gitTest(t, repoPath, "add", "-A")
	gitTest(t, repoPath, "stash", "push", "-m", "glob pathspec")

	entries, err := List(repoPath)
	if err != nil || len(entries) != 1 {
		t.Fatalf("读取包含 glob 字符的暂存失败：entries=%+v err=%v", entries, err)
	}
	starDiff := stashFileDiff(entries[0].Files, "glob*.txt")
	if !strings.Contains(starDiff, "literal star payload") || strings.Contains(starDiff, "wildcard sibling payload") {
		t.Fatalf("星号文件差异应只包含对应路径：%q", starDiff)
	}
	siblingDiff := stashFileDiff(entries[0].Files, "globA.txt")
	if !strings.Contains(siblingDiff, "wildcard sibling payload") || strings.Contains(siblingDiff, "literal star payload") {
		t.Fatalf("相似文件差异应保持独立：%q", siblingDiff)
	}
}

func TestApplyRefusesPreexistingTargetConflicts(t *testing.T) {
	temp := t.TempDir()
	repoPath := filepath.Join(temp, "repo")
	targetPath := filepath.Join(temp, "target")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repoPath, "init", "-b", "main")
	gitTest(t, repoPath, "config", "user.name", "Branchdock Test")
	gitTest(t, repoPath, "config", "user.email", "branchdock-test")
	writeTestFile(t, repoPath, "note.txt", "base\n")
	gitTest(t, repoPath, "add", "note.txt")
	gitTest(t, repoPath, "commit", "-m", "base")
	gitTest(t, repoPath, "worktree", "add", targetPath, "-b", "target")

	writeTestFile(t, repoPath, "note.txt", "stashed value\n")
	stash, err := Save(repoPath, "apply after conflict", false)
	if err != nil {
		t.Fatal(err)
	}

	gitTest(t, repoPath, "switch", "-c", "conflict-source")
	writeTestFile(t, repoPath, "note.txt", "source branch value\n")
	gitTest(t, repoPath, "add", "note.txt")
	gitTest(t, repoPath, "commit", "-m", "source branch change")

	writeTestFile(t, targetPath, "note.txt", "target branch value\n")
	gitTest(t, targetPath, "add", "note.txt")
	gitTest(t, targetPath, "commit", "-m", "target branch change")
	if _, err := gitTestCommand(targetPath, "merge", "conflict-source"); err == nil {
		t.Fatal("expected target branch merge to create an unresolved conflict")
	}
	if unmerged := gitTest(t, targetPath, "ls-files", "-u"); unmerged == "" {
		t.Fatal("target worktree should have unresolved index entries before apply")
	}
	before := readTestFile(t, targetPath, "note.txt")

	result, err := Apply(repoPath, stash.Ref, targetPath)
	if err == nil || result.Applied || result.Conflict || !strings.Contains(err.Error(), "未应用暂存") {
		t.Fatalf("已有冲突应明确拒绝而非误报为本次应用冲突：result=%+v err=%v", result, err)
	}
	if got := readTestFile(t, targetPath, "note.txt"); got != before {
		t.Fatalf("拒绝应用时不得改动目标冲突文件：got=%q want=%q", got, before)
	}
	if entries, err := List(repoPath); err != nil || len(entries) != 1 || entries[0].OID != stash.OID {
		t.Fatalf("拒绝应用后原暂存应保留：entries=%+v err=%v", entries, err)
	}
}

func containsStashFile(files []StashFile, path string) bool {
	for _, file := range files {
		if file.Path == path {
			return true
		}
	}
	return false
}

func stashFileDiff(files []StashFile, path string) string {
	for _, file := range files {
		if file.Path == path {
			return file.Diff
		}
	}
	return ""
}

func containsString(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func writeTestFile(t *testing.T, root, path, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, root, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	output, err := gitTestCommand(dir, args...)
	if err != nil {
		t.Fatalf("git %s 失败：%v\n%s", strings.Join(args, " "), err, output)
	}
	return output
}

func gitTestCommand(dir string, args ...string) (string, error) {
	command := exec.Command("git", args...)
	command.Dir = dir
	output, err := command.CombinedOutput()
	return string(output), err
}
