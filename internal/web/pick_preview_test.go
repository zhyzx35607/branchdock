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

	"github.com/zhyzx35607/branchdock/internal/commit_pick"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestPickPreviewAPIReturnsCommitDiff(t *testing.T) {
	repoPath, targetPath, hash := newPickPreviewWebFixture(t)
	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	query := url.Values{"path": {targetPath}, "branch": {"source"}, "hash": {hash}}
	response, err := http.Get(server.URL + "/api/worktrees/pick/diff?" + query.Encode())
	if err != nil {
		t.Fatalf("GET pick diff: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatalf("read pick diff response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET pick diff returned %d: %s", response.StatusCode, body)
	}
	var result commit_pick.Commit
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode pick diff response %q: %v", body, err)
	}
	if result.Hash != hash || result.Subject != "来源更新" || result.Author != "挑选测试用户" || result.Date == "" {
		t.Fatalf("pick diff metadata = %+v, want source commit metadata", result)
	}
	if len(result.Files) != 1 || result.Files[0].Path != "source.txt" || result.Files[0].Status != "A" {
		t.Fatalf("pick diff files = %+v, want source.txt added", result.Files)
	}
	if result.Diff == "" || result.Patch != result.Diff || !strings.Contains(result.Diff, "+来源内容") {
		t.Fatalf("pick diff fields are empty, inconsistent, or missing source content: diff=%q patch=%q", result.Diff, result.Patch)
	}
}

func TestPickPreviewAPIRejectsInvalidInputsAndMethods(t *testing.T) {
	repoPath, targetPath, hash := newPickPreviewWebFixture(t)
	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	for _, query := range []url.Values{
		{"path": {targetPath}, "branch": {"source"}},
		{"path": {targetPath}, "branch": {"missing"}, "hash": {hash}},
		{"path": {targetPath}, "branch": {"source"}, "hash": {"not-a-hash"}},
		{"path": {filepath.Join(t.TempDir(), "missing")}, "branch": {"source"}, "hash": {hash}},
	} {
		response, err := http.Get(server.URL + "/api/worktrees/pick/diff?" + query.Encode())
		if err != nil {
			t.Fatalf("GET pick diff with query %v: %v", query, err)
		}
		body, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil {
			t.Fatalf("read pick diff error response: %v", readErr)
		}
		if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"error"`) {
			t.Errorf("GET pick diff with query %v returned %d: %s", query, response.StatusCode, body)
		}
	}

	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/worktrees/pick/diff", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("POST pick diff: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST pick diff returned %d, want %d", response.StatusCode, http.StatusMethodNotAllowed)
	}
}

func TestPickPreviewUIOffersReadOnlyDiffEntry(t *testing.T) {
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
		"挑选提交",
		"查看提交差异",
		"/api/worktrees/pick/diff",
	} {
		if !strings.Contains(string(page), expected) {
			t.Errorf("pick UI is missing %q", expected)
		}
	}
}

func newPickPreviewWebFixture(t *testing.T) (string, string, string) {
	t.Helper()
	base := t.TempDir()
	repoPath := filepath.Join(base, "repo")
	targetPath := filepath.Join(base, "target")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForPickPreviewWebTest(t, repoPath, "init", "--quiet", "--initial-branch=main")
	gitForPickPreviewWebTest(t, repoPath, "config", "user.name", "挑选测试用户")
	gitForPickPreviewWebTest(t, repoPath, "config", "user.email", "pick-preview@example.invalid")
	writePickPreviewWebTestFile(t, repoPath, "base.txt", "基础内容\n")
	gitForPickPreviewWebTest(t, repoPath, "add", "base.txt")
	gitForPickPreviewWebTest(t, repoPath, "commit", "--quiet", "-m", "基础提交")
	gitForPickPreviewWebTest(t, repoPath, "switch", "--quiet", "--create", "source")
	writePickPreviewWebTestFile(t, repoPath, "source.txt", "来源内容\n")
	gitForPickPreviewWebTest(t, repoPath, "add", "source.txt")
	gitForPickPreviewWebTest(t, repoPath, "commit", "--quiet", "-m", "来源更新")
	hash := gitForPickPreviewWebTest(t, repoPath, "rev-parse", "HEAD")
	gitForPickPreviewWebTest(t, repoPath, "switch", "--quiet", "main")
	gitForPickPreviewWebTest(t, repoPath, "worktree", "add", "--quiet", "-b", "target", targetPath, "main")
	return repoPath, targetPath, hash
}

func gitForPickPreviewWebTest(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func writePickPreviewWebTestFile(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
