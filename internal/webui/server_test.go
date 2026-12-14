package webui

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
)

func TestServeUsesConfiguredHandler(t *testing.T) {
	server := &Server{}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()

	client := &http.Client{Timeout: time.Second}
	response, err := client.Get("http://" + listener.Addr().String() + "/")
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	page, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "工作区") {
		t.Fatal("GET / did not return the embedded workspace page")
	}

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-serveDone:
	case <-time.After(time.Second):
		t.Fatal("Serve did not stop after its listener closed")
	}
}

func TestBranchDiffHandlersAndMarkdownDownload(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	httpServer := httptest.NewServer(server.handler())
	t.Cleanup(httpServer.Close)

	branchesResponse, err := http.Get(httpServer.URL + "/api/worktrees/branches")
	if err != nil {
		t.Fatalf("GET branches: %v", err)
	}
	var branches []string
	if err := json.NewDecoder(branchesResponse.Body).Decode(&branches); err != nil {
		branchesResponse.Body.Close()
		t.Fatalf("decode branches: %v", err)
	}
	branchesResponse.Body.Close()
	if branchesResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET branches returned %d", branchesResponse.StatusCode)
	}
	if strings.Join(branches, ",") != "feature,main" {
		t.Fatalf("branches = %v, want [feature main]", branches)
	}

	query := url.Values{"base": {"main"}, "target": {"feature"}}
	diffResponse, err := http.Get(httpServer.URL + "/api/worktrees/branch-diff?" + query.Encode())
	if err != nil {
		t.Fatalf("GET branch diff: %v", err)
	}
	var result branch_diff.Result
	if err := json.NewDecoder(diffResponse.Body).Decode(&result); err != nil {
		diffResponse.Body.Close()
		t.Fatalf("decode branch diff: %v", err)
	}
	diffResponse.Body.Close()
	if diffResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET branch diff returned %d", diffResponse.StatusCode)
	}
	if len(result.BaseCommits) != 1 || result.BaseCommits[0].Subject != "base-side commit" {
		t.Errorf("base-side commits = %+v, want the base-side commit", result.BaseCommits)
	}
	if len(result.TargetCommits) != 2 || result.TargetCommits[0].Subject != "first target commit" || result.TargetCommits[1].Subject != "second target commit" {
		t.Errorf("target-side commits = %+v, want both target commits in order", result.TargetCommits)
	}
	if len(result.Files) != 2 || result.Files[0].Path != "target-a.txt" || result.Files[1].Path != "target-b.txt" {
		t.Fatalf("target files = %+v, want both target files in order", result.Files)
	}
	for _, expected := range []string{"diff --git a/target-a.txt b/target-a.txt", "+target a", "diff --git a/target-b.txt b/target-b.txt", "+target b"} {
		if !strings.Contains(result.Patch, expected) {
			t.Errorf("branch diff patch is missing %q", expected)
		}
	}

	markdownResponse, err := http.Get(httpServer.URL + "/api/worktrees/branch-diff/markdown?" + query.Encode())
	if err != nil {
		t.Fatalf("GET branch diff Markdown: %v", err)
	}
	markdown, err := io.ReadAll(markdownResponse.Body)
	markdownResponse.Body.Close()
	if err != nil {
		t.Fatalf("read branch diff Markdown: %v", err)
	}
	if markdownResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET branch diff Markdown returned %d: %s", markdownResponse.StatusCode, markdown)
	}
	if got := markdownResponse.Header.Get("Content-Type"); got != "text/markdown; charset=utf-8" {
		t.Errorf("Markdown content type = %q", got)
	}
	if got := markdownResponse.Header.Get("Content-Disposition"); got != `attachment; filename="branch-diff.md"` {
		t.Errorf("Markdown content disposition = %q", got)
	}
	if got := markdownResponse.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Markdown cache-control = %q", got)
	}
	if got, want := string(markdown), branch_diff.Markdown(result); got != want {
		t.Errorf("downloaded Markdown does not match comparison report\n got: %q\nwant: %q", got, want)
	}
}

func TestBranchDiffPageWiresSelectorsAndMarkdownDownload(t *testing.T) {
	response := httptest.NewRecorder()
	(&Server{}).handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	page := response.Body.String()
	for _, expected := range []string{
		"<form id=\"branch-diff-form\"",
		"<select name=\"base\" required>",
		"<select name=\"target\" required>",
		"fetch('/api/worktrees/branches')",
		"fetch('/api/worktrees/branch-diff?' + query)",
		"/api/worktrees/branch-diff/markdown?' + query",
		"result.base_commits",
		"result.target_commits",
		"result.patch || ''",
		"id=\"branch-diff-markdown\"",
		"download=\"branch-diff.md\"",
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("branch-diff page is missing %q", expected)
		}
	}
}

func newUIBranchDiffFixture(t *testing.T) string {
	t.Helper()
	repoPath := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForUIBranchDiffTest(t, repoPath, "init", "--quiet", "--initial-branch=main")
	gitForUIBranchDiffTest(t, repoPath, "config", "user.name", "Branch Diff UI Test")
	gitForUIBranchDiffTest(t, repoPath, "config", "user.email", "branch-diff-ui-test@example.invalid")
	writeUIBranchDiffTestFile(t, repoPath, "shared.txt", "common base\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "shared.txt")
	gitForUIBranchDiffTest(t, repoPath, "commit", "--quiet", "-m", "common commit")
	gitForUIBranchDiffTest(t, repoPath, "switch", "--quiet", "--create", "feature")
	writeUIBranchDiffTestFile(t, repoPath, "target-a.txt", "target a\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "target-a.txt")
	gitForUIBranchDiffTest(t, repoPath, "commit", "--quiet", "-m", "first target commit")
	writeUIBranchDiffTestFile(t, repoPath, "target-b.txt", "target b\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "target-b.txt")
	gitForUIBranchDiffTest(t, repoPath, "commit", "--quiet", "-m", "second target commit")
	gitForUIBranchDiffTest(t, repoPath, "switch", "--quiet", "main")
	writeUIBranchDiffTestFile(t, repoPath, "base.txt", "base side\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "base.txt")
	gitForUIBranchDiffTest(t, repoPath, "commit", "--quiet", "-m", "base-side commit")
	return repoPath
}

func gitForUIBranchDiffTest(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func writeUIBranchDiffTestFile(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
