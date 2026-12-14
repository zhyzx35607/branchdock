package web_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestBranchDiffAPIAndPatchDownload(t *testing.T) {
	repoPath := newBranchDiffWebFixture(t)
	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	query := url.Values{"path": {repoPath}, "base": {"main"}, "target": {"feature"}}
	response, err := http.Get(server.URL + "/api/worktrees/branch-diff?" + query.Encode())
	if err != nil {
		t.Fatalf("GET branch diff: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatalf("read branch-diff response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET branch diff returned %d: %s", response.StatusCode, body)
	}
	var result branch_diff.Result
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode branch-diff response %q: %v", body, err)
	}
	if result.Base != "main" || result.Target != "feature" || result.MergeBase == "" {
		t.Fatalf("branch-diff refs = %+v, want main/feature with a merge base", result)
	}
	if result.Commits != 1 || result.Empty || result.Insertions != 2 || result.Deletions != 0 {
		t.Fatalf("branch-diff summary = %+v, want one non-empty commit with two insertions", result)
	}
	if len(result.Files) != 1 || result.Files[0].Path != "feature.txt" || result.Files[0].Status != "新增" {
		t.Fatalf("branch-diff files = %+v, want feature.txt added", result.Files)
	}
	if !strings.Contains(result.Patch, "+feature line") {
		t.Fatalf("branch-diff patch does not include target content: %q", result.Patch)
	}

	patchResponse, err := http.Get(server.URL + "/api/worktrees/branch-diff/patch?" + query.Encode())
	if err != nil {
		t.Fatalf("GET branch-diff patch: %v", err)
	}
	patch, err := io.ReadAll(patchResponse.Body)
	patchResponse.Body.Close()
	if err != nil {
		t.Fatalf("read branch-diff patch response: %v", err)
	}
	if patchResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET branch-diff patch returned %d: %s", patchResponse.StatusCode, patch)
	}
	if got := patchResponse.Header.Get("Content-Type"); got != "text/x-patch; charset=utf-8" {
		t.Errorf("patch content type = %q, want text/x-patch; charset=utf-8", got)
	}
	if got := patchResponse.Header.Get("Content-Disposition"); got != `attachment; filename="branch-diff.patch"` {
		t.Errorf("patch content disposition = %q", got)
	}
	if got := patchResponse.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("patch cache-control = %q, want no-store", got)
	}
	if string(patch) != result.Patch {
		t.Errorf("downloaded patch differs from JSON patch\nJSON: %q\nDownload: %q", result.Patch, patch)
	}
}

func TestBranchDiffAPIRejectsInvalidInputsAndMethods(t *testing.T) {
	repoPath := newBranchDiffWebFixture(t)
	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	invalidQueries := []url.Values{
		{"base": {"main"}, "target": {"feature"}},
		{"path": {t.TempDir()}, "base": {"main"}, "target": {"feature"}},
		{"path": {repoPath}, "target": {"feature"}},
		{"path": {repoPath}, "base": {"main"}},
		{"path": {repoPath}, "base": {"main"}, "target": {"missing"}},
	}
	for _, query := range invalidQueries {
		for _, endpoint := range []string{"/api/worktrees/branch-diff", "/api/worktrees/branch-diff/patch"} {
			response, err := http.Get(server.URL + endpoint + "?" + query.Encode())
			if err != nil {
				t.Fatalf("GET %s with query %v: %v", endpoint, query, err)
			}
			body, readErr := io.ReadAll(response.Body)
			response.Body.Close()
			if readErr != nil {
				t.Fatalf("read %s error response: %v", endpoint, readErr)
			}
			if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"error"`) {
				t.Errorf("GET %s with query %v returned %d: %s", endpoint, query, response.StatusCode, body)
			}
		}
	}

	for _, endpoint := range []string{"/api/worktrees/branch-diff", "/api/worktrees/branch-diff/patch"} {
		request, err := http.NewRequest(http.MethodPost, server.URL+endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatalf("POST %s: %v", endpoint, err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s returned %d, want %d", endpoint, response.StatusCode, http.StatusMethodNotAllowed)
		}
	}
}

func TestBranchDiffUIOffersSelectorsAndPatchDownload(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	web.New(nil).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	page, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read page: %v", err)
	}
	for _, expected := range []string{
		"<form id=\"branch-diff-form\">",
		"基准分支<select name=\"base\"",
		"目标分支<select name=\"target\"",
		"/api/worktrees/branch-diff?' + query",
		"/api/worktrees/branch-diff/patch?' + query",
		"function renderBranchDiff(result, resultEl)",
		"result.merge_base",
		"<summary>查看统一差异</summary>",
		"escapeHTML(patch)",
		"id=\"branch-diff-download\"",
		"download=\"branch-diff.patch\"",
		"共同基线（merge-base）",
	} {
		if !strings.Contains(string(page), expected) {
			t.Errorf("branch-diff page is missing %q", expected)
		}
	}
}

func newBranchDiffWebFixture(t *testing.T) string {
	t.Helper()
	repoPath := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForBranchDiffWebTest(t, repoPath, "init", "--quiet", "--initial-branch=main")
	gitForBranchDiffWebTest(t, repoPath, "config", "user.name", "Branch Diff Web Test")
	gitForBranchDiffWebTest(t, repoPath, "config", "user.email", "branch-diff-web-test@example.invalid")
	writeBranchDiffWebTestFile(t, repoPath, "base.txt", "base line\n")
	gitForBranchDiffWebTest(t, repoPath, "add", "base.txt")
	gitForBranchDiffWebTest(t, repoPath, "commit", "--quiet", "-m", "基准提交")
	gitForBranchDiffWebTest(t, repoPath, "switch", "--quiet", "--create", "feature")
	writeBranchDiffWebTestFile(t, repoPath, "feature.txt", "feature line\nsecond feature line\n")
	gitForBranchDiffWebTest(t, repoPath, "add", "feature.txt")
	gitForBranchDiffWebTest(t, repoPath, "commit", "--quiet", "-m", "功能分支变更")
	gitForBranchDiffWebTest(t, repoPath, "switch", "--quiet", "main")
	return repoPath
}

func gitForBranchDiffWebTest(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func writeBranchDiffWebTestFile(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
