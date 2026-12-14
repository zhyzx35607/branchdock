package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileHistoryCommandListsCommitsAndPrintsCommitDiff(t *testing.T) {
	repo, commit := newLightFileHistoryRepo(t)

	var stdout, stderr bytes.Buffer
	err := run([]string{"file-history", "--root", repo, "--file", "source file.txt", "--json"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("file-history failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	var entries []struct {
		Hash    string `json:"hash"`
		Subject string `json:"subject"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &entries); err != nil {
		t.Fatalf("decode history JSON: %v; output=%s", err, stdout.String())
	}
	if len(entries) != 2 || entries[0].Hash != commit || entries[0].Subject != "第二次修改" {
		t.Fatalf("history entries = %+v, want newest-first file history", entries)
	}

	stdout.Reset()
	stderr.Reset()
	err = run([]string{"file-history", "--root", repo, "--file", "source file.txt", "--commit", commit}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("file-history commit diff failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "diff --git") || !strings.Contains(stdout.String(), "+第二版") {
		t.Errorf("commit diff omitted patch: %s", stdout.String())
	}
}

func TestFileHistoryCommandHelpAndValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"file-history", "--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("file-history help failed: %v", err)
	}
	for _, expected := range []string{"--root", "--file", "--commit", "--json", "文件提交历史"} {
		if !strings.Contains(stdout.String()+stderr.String(), expected) {
			t.Errorf("help omitted %q: stdout=%s stderr=%s", expected, stdout.String(), stderr.String())
		}
	}
	if err := run([]string{"file-history", "--root", "."}, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "请通过 --file") {
		t.Errorf("missing file path error = %v, want a localized --file error", err)
	}
}

func newLightFileHistoryRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	lightFileHistoryGit(t, repo, "init", "--quiet", "--initial-branch=main")
	lightFileHistoryGit(t, repo, "config", "user.name", "Branchdock Test")
	lightFileHistoryGit(t, repo, "config", "user.email", "branchdock-test@example.invalid")
	path := filepath.Join(repo, "source file.txt")
	if err := os.WriteFile(path, []byte("第一版\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lightFileHistoryGit(t, repo, "add", "source file.txt")
	lightFileHistoryGit(t, repo, "commit", "--quiet", "-m", "第一次提交")
	if err := os.WriteFile(path, []byte("第二版\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lightFileHistoryGit(t, repo, "add", "source file.txt")
	lightFileHistoryGit(t, repo, "commit", "--quiet", "-m", "第二次修改")
	commit := strings.TrimSpace(lightFileHistoryGit(t, repo, "rev-parse", "HEAD"))
	return repo, commit
}

func lightFileHistoryGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
