package git

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestExportCommitPatchCanBeAppliedWithGitAM(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "source")
	initCommitPatchRepo(t, repo)
	writeCommitPatchFile(t, repo, "change file.txt", "before\n")
	writeCommitPatchFile(t, repo, "old name.txt", "rename me\n")
	commitPatchGit(t, repo, "add", "-A")
	commitPatchGit(t, repo, "commit", "-m", "base")

	destination := filepath.Join(t.TempDir(), "destination")
	commitPatchGit(t, filepath.Dir(repo), "clone", "-q", repo, destination)
	commitPatchGit(t, repo, "config", "user.name", "Patch Test")
	commitPatchGit(t, repo, "config", "user.email", "patch@example.com")
	commitPatchGit(t, destination, "config", "user.name", "Patch Test")
	commitPatchGit(t, destination, "config", "user.email", "patch@example.com")

	writeCommitPatchFile(t, repo, "change file.txt", "after\n")
	if err := os.Rename(filepath.Join(repo, "old name.txt"), filepath.Join(repo, "新 名称.txt")); err != nil {
		t.Fatal(err)
	}
	writeCommitPatchFile(t, repo, "新增 文件.txt", "new file\n")
	commitPatchGit(t, repo, "add", "-A")
	commitPatchGit(t, repo, "commit", "-m", "更新 核心", "-m", "第一段", "-m", "第二段")

	patch, err := ExportCommitPatch(repo, "HEAD")
	if err != nil {
		t.Fatalf("ExportCommitPatch() error = %v", err)
	}
	if patch.Subject != "更新 核心" {
		t.Errorf("Subject = %q, want %q", patch.Subject, "更新 核心")
	}
	if patch.Message != "第一段\n\n第二段\n" {
		t.Errorf("Message = %q, want multiline body", patch.Message)
	}
	if !bytes.HasPrefix(patch.Patch, []byte("From "+patch.Hash+" ")) {
		t.Errorf("Patch does not start with format-patch mbox header: %q", patch.Patch[:min(len(patch.Patch), 80)])
	}

	files := make(map[string]CommitPatchFile, len(patch.Files))
	for _, file := range patch.Files {
		files[file.Path] = file
	}
	if file, ok := files["新 名称.txt"]; !ok || file.OldPath != "old name.txt" || !strings.HasPrefix(file.Status, "R") {
		t.Errorf("rename file = %#v, present = %v", file, ok)
	}
	if _, ok := files["新增 文件.txt"]; !ok {
		t.Errorf("new Unicode path missing from files: %#v", patch.Files)
	}
	if _, ok := files["change file.txt"]; !ok {
		t.Errorf("path containing spaces missing from files: %#v", patch.Files)
	}

	command := exec.Command("git", "-C", destination, "am")
	command.Stdin = bytes.NewReader(patch.Patch)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git am failed: %v\n%s", err, output)
	}
	sourceTree := commitPatchGit(t, repo, "rev-parse", "HEAD^{tree}")
	destinationTree := commitPatchGit(t, destination, "rev-parse", "HEAD^{tree}")
	if strings.TrimSpace(sourceTree) != strings.TrimSpace(destinationTree) {
		t.Errorf("applied tree = %q, want source tree %q", destinationTree, sourceTree)
	}
}

func TestExportCommitPatchSupportsRootCommit(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "root")
	initCommitPatchRepo(t, repo)
	writeCommitPatchFile(t, repo, "根 文件.txt", "root content\n")
	commitPatchGit(t, repo, "add", "-A")
	commitPatchGit(t, repo, "commit", "-m", "根提交")

	patch, err := ExportCommitPatch(repo, "HEAD")
	if err != nil {
		t.Fatalf("ExportCommitPatch() error = %v", err)
	}
	if patch.Subject != "根提交" {
		t.Errorf("Subject = %q, want %q", patch.Subject, "根提交")
	}
	if len(patch.Files) != 1 || patch.Files[0].Path != "根 文件.txt" || patch.Files[0].Status != "A" {
		t.Errorf("Files = %#v, want one added Unicode path", patch.Files)
	}

	destination := filepath.Join(t.TempDir(), "empty")
	initCommitPatchRepo(t, destination)
	command := exec.Command("git", "-C", destination, "am")
	command.Stdin = bytes.NewReader(patch.Patch)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git am failed for root commit: %v\n%s", err, output)
	}
	if content, err := os.ReadFile(filepath.Join(destination, "根 文件.txt")); err != nil || string(content) != "root content\n" {
		t.Errorf("applied root file content = %q, error = %v", content, err)
	}
}

func TestExportCommitPatchPreservesRepositoryState(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "state")
	initCommitPatchRepo(t, repo)
	writeCommitPatchFile(t, repo, "tracked.txt", "base\n")
	commitPatchGit(t, repo, "add", "-A")
	commitPatchGit(t, repo, "commit", "-m", "base")

	writeCommitPatchFile(t, repo, "tracked.txt", "committed change\n")
	commitPatchGit(t, repo, "add", "tracked.txt")
	commitPatchGit(t, repo, "commit", "-m", "target")

	writeCommitPatchFile(t, repo, "staged.txt", "staged content\n")
	commitPatchGit(t, repo, "add", "staged.txt")
	writeCommitPatchFile(t, repo, "tracked.txt", "unstaged content\n")
	writeCommitPatchFile(t, repo, "untracked.txt", "untracked content\n")
	before := snapshotCommitPatchRepoState(t, repo)
	if before.stagedDiff == "" || before.worktreeDiff == "" || before.untrackedContent == "" {
		t.Fatal("test fixture must include staged, unstaged, and untracked content")
	}

	if _, err := ExportCommitPatch(repo, "HEAD"); err != nil {
		t.Fatalf("ExportCommitPatch() error = %v", err)
	}

	after := snapshotCommitPatchRepoState(t, repo)
	if !reflect.DeepEqual(after, before) {
		t.Errorf("repository state changed during export\nbefore: %#v\nafter:  %#v", before, after)
	}
}

func TestExportCommitPatchDoesNotRunExternalDiff(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "external-diff")
	initCommitPatchRepo(t, repo)
	writeCommitPatchFile(t, repo, "tracked.txt", "base\n")
	commitPatchGit(t, repo, "add", "-A")
	commitPatchGit(t, repo, "commit", "-m", "base")
	writeCommitPatchFile(t, repo, "tracked.txt", "changed\n")
	commitPatchGit(t, repo, "add", "-A")
	commitPatchGit(t, repo, "commit", "-m", "target")

	marker := filepath.Join(t.TempDir(), "external-diff-ran")
	helper := filepath.Join(t.TempDir(), "external-diff-helper")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	commitPatchGit(t, repo, "config", "diff.external", helper)

	patch, err := ExportCommitPatch(repo, "HEAD")
	if err != nil {
		t.Fatalf("ExportCommitPatch() error = %v", err)
	}
	if !bytes.Contains(patch.Patch, []byte("+changed")) {
		t.Errorf("patch omitted commit content when an external diff is configured: %q", patch.Patch)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("external diff helper ran during export, stat error = %v", err)
	}
}

func TestExportCommitPatchRejectsMergeCommitInChinese(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "merge")
	initCommitPatchRepo(t, repo)
	writeCommitPatchFile(t, repo, "base.txt", "base\n")
	commitPatchGit(t, repo, "add", "-A")
	commitPatchGit(t, repo, "commit", "-m", "base")

	commitPatchGit(t, repo, "checkout", "-b", "side")
	writeCommitPatchFile(t, repo, "side.txt", "side\n")
	commitPatchGit(t, repo, "add", "-A")
	commitPatchGit(t, repo, "commit", "-m", "side")
	commitPatchGit(t, repo, "checkout", "-b", "mainline", "HEAD~1")
	writeCommitPatchFile(t, repo, "main.txt", "main\n")
	commitPatchGit(t, repo, "add", "-A")
	commitPatchGit(t, repo, "commit", "-m", "main")
	commitPatchGit(t, repo, "merge", "--no-ff", "side", "-m", "merge")

	_, err := ExportCommitPatch(repo, "HEAD")
	if err == nil || !strings.Contains(err.Error(), "合并提交") {
		t.Fatalf("ExportCommitPatch() error = %v, want Chinese merge-commit error", err)
	}
}

func initCommitPatchRepo(t *testing.T, repo string) {
	t.Helper()
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	commitPatchGit(t, repo, "init", "-q")
	commitPatchGit(t, repo, "config", "user.name", "Patch Test")
	commitPatchGit(t, repo, "config", "user.email", "patch@example.com")
}

func writeCommitPatchFile(t *testing.T, repo, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitPatchGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	commandArgs := append([]string{"-C", repo}, args...)
	command := exec.Command("git", commandArgs...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}

type commitPatchRepoState struct {
	head             string
	headRef          string
	refs             string
	status           string
	indexTree        string
	stagedDiff       string
	worktreeDiff     string
	untrackedContent string
}

func snapshotCommitPatchRepoState(t *testing.T, repo string) commitPatchRepoState {
	t.Helper()
	return commitPatchRepoState{
		head:             strings.TrimSpace(commitPatchGit(t, repo, "rev-parse", "HEAD")),
		headRef:          strings.TrimSpace(commitPatchGit(t, repo, "symbolic-ref", "-q", "HEAD")),
		refs:             commitPatchGit(t, repo, "for-each-ref", "--format=%(refname) %(objectname)"),
		status:           commitPatchGit(t, repo, "status", "--porcelain=v2", "--untracked-files=all"),
		indexTree:        strings.TrimSpace(commitPatchGit(t, repo, "write-tree")),
		stagedDiff:       commitPatchGit(t, repo, "diff", "--cached", "--binary"),
		worktreeDiff:     commitPatchGit(t, repo, "diff", "--binary"),
		untrackedContent: string(readCommitPatchFile(t, repo, "untracked.txt")),
	}
}

func readCommitPatchFile(t *testing.T, repo, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(repo, name))
	if err != nil {
		t.Fatal(err)
	}
	return content
}
