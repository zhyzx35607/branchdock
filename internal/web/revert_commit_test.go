package web_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/revert_commit"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestRevertCommitWebAPIProvidesPreviewStatusAndApply(t *testing.T) {
	fixture := newFileHistoryWebFixture(t)
	repo, err := gitrepo.Open(fixture.repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	query := url.Values{"path": {fixture.repoPath}, "hash": {fixture.latestHash}}
	response, err := server.Client().Get(server.URL + "/api/worktrees/revert/preview?" + query.Encode())
	if err != nil {
		t.Fatalf("GET revert preview: %v", err)
	}
	body, err := readRevertWebResponse(t, response)
	if err != nil {
		t.Fatalf("read revert preview response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET revert preview returned %d: %s", response.StatusCode, body)
	}
	var preview revert_commit.Commit
	if err := json.Unmarshal(body, &preview); err != nil {
		t.Fatalf("decode revert preview response %q: %v", body, err)
	}
	if preview.Hash != fixture.latestHash || preview.Subject != "修改重命名后的文件" || preview.Author == "" || preview.Date == "" {
		t.Fatalf("revert preview metadata = %+v, want selected commit metadata", preview)
	}
	if len(preview.Files) != 1 || preview.Files[0].Path != fixture.renamedPath || preview.Files[0].Status != "M" {
		t.Fatalf("revert preview files = %+v, want the reverted file", preview.Files)
	}
	if !strings.Contains(preview.Diff, "+second content") || !strings.Contains(preview.Diff, "-latest committed content") {
		t.Fatalf("revert preview diff does not show the inverse change: %q", preview.Diff)
	}

	statusQuery := url.Values{"path": {fixture.repoPath}}
	response, err = server.Client().Get(server.URL + "/api/worktrees/revert/status?" + statusQuery.Encode())
	if err != nil {
		t.Fatalf("GET revert status: %v", err)
	}
	body, err = readRevertWebResponse(t, response)
	if err != nil {
		t.Fatalf("read initial revert status response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET initial revert status returned %d: %s", response.StatusCode, body)
	}
	var status revert_commit.Result
	if err := json.Unmarshal(body, &status); err != nil {
		t.Fatalf("decode initial revert status %q: %v", body, err)
	}
	if status.Pending {
		t.Fatalf("initial revert status = %+v, want no pending operation", status)
	}

	response, err = postRevertWebJSON(server, "/api/worktrees/revert/apply", map[string]string{
		"path": fixture.repoPath,
		"hash": fixture.latestHash,
	})
	if err != nil {
		t.Fatalf("POST revert apply: %v", err)
	}
	body, err = readRevertWebResponse(t, response)
	if err != nil {
		t.Fatalf("read revert apply response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("POST revert apply returned %d: %s", response.StatusCode, body)
	}
	var applied revert_commit.Result
	if err := json.Unmarshal(body, &applied); err != nil {
		t.Fatalf("decode revert apply response %q: %v", body, err)
	}
	if !applied.Applied || applied.Pending || applied.Conflict {
		t.Fatalf("revert apply result = %+v, want completed revert", applied)
	}
	contents, err := os.ReadFile(filepath.Join(fixture.repoPath, fixture.renamedPath))
	if err != nil {
		t.Fatalf("read reverted file: %v", err)
	}
	if string(contents) != "second content\n" {
		t.Fatalf("reverted file contents = %q, want prior committed content", contents)
	}
}

func TestRevertCommitWebAPIReportsConflictsAndAllowsRecovery(t *testing.T) {
	repoPath := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	fileHistoryGit(t, repoPath, "init", "--quiet", "--initial-branch=main")
	fileHistoryGit(t, repoPath, "config", "user.name", "Revert Web Test")
	fileHistoryGit(t, repoPath, "config", "user.email", "revert-web-test@example.invalid")
	fileHistoryWrite(t, repoPath, "shared.txt", "base line\n")
	fileHistoryGit(t, repoPath, "add", "shared.txt")
	fileHistoryGit(t, repoPath, "commit", "--quiet", "-m", "base")
	fileHistoryWrite(t, repoPath, "shared.txt", "target line\n")
	fileHistoryGit(t, repoPath, "commit", "--quiet", "-am", "target change")
	targetHash := fileHistoryGit(t, repoPath, "rev-parse", "HEAD")
	fileHistoryWrite(t, repoPath, "shared.txt", "later line\n")
	fileHistoryGit(t, repoPath, "commit", "--quiet", "-am", "later conflicting change")

	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	response, err := postRevertWebJSON(server, "/api/worktrees/revert/apply", map[string]string{
		"path": repoPath,
		"hash": targetHash,
	})
	if err != nil {
		t.Fatalf("POST conflicting revert apply: %v", err)
	}
	body, err := readRevertWebResponse(t, response)
	if err != nil {
		t.Fatalf("read conflicting revert response: %v", err)
	}
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("POST conflicting revert returned %d, want %d: %s", response.StatusCode, http.StatusConflict, body)
	}
	var conflict revert_commit.Result
	if err := json.Unmarshal(body, &conflict); err != nil {
		t.Fatalf("decode conflicting revert response %q: %v", body, err)
	}
	if !conflict.Pending || !conflict.Conflict || len(conflict.ConflictFiles) != 1 || conflict.ConflictFiles[0] != "shared.txt" {
		t.Fatalf("conflicting revert result = %+v, want pending conflict in shared.txt", conflict)
	}

	statusQuery := url.Values{"path": {repoPath}}
	response, err = server.Client().Get(server.URL + "/api/worktrees/revert/status?" + statusQuery.Encode())
	if err != nil {
		t.Fatalf("GET conflicting revert status: %v", err)
	}
	body, err = readRevertWebResponse(t, response)
	if err != nil {
		t.Fatalf("read conflicting revert status response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET conflicting revert status returned %d: %s", response.StatusCode, body)
	}
	var status revert_commit.Result
	if err := json.Unmarshal(body, &status); err != nil {
		t.Fatalf("decode conflicting revert status %q: %v", body, err)
	}
	if !status.Pending || !status.Conflict || len(status.ConflictFiles) != 1 || status.ConflictFiles[0] != "shared.txt" {
		t.Fatalf("conflicting revert status = %+v, want shared.txt conflict", status)
	}

	response, err = postRevertWebJSON(server, "/api/worktrees/revert/continue", map[string]string{"path": repoPath})
	if err != nil {
		t.Fatalf("POST revert continue with unresolved conflict: %v", err)
	}
	body, err = readRevertWebResponse(t, response)
	if err != nil {
		t.Fatalf("read continue response: %v", err)
	}
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("POST revert continue with unresolved conflict returned %d, want %d: %s", response.StatusCode, http.StatusConflict, body)
	}

	response, err = postRevertWebJSON(server, "/api/worktrees/revert/abort", map[string]string{"path": repoPath})
	if err != nil {
		t.Fatalf("POST revert abort: %v", err)
	}
	body, err = readRevertWebResponse(t, response)
	if err != nil {
		t.Fatalf("read revert abort response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("POST revert abort returned %d: %s", response.StatusCode, body)
	}
	var aborted revert_commit.Result
	if err := json.Unmarshal(body, &aborted); err != nil {
		t.Fatalf("decode revert abort response %q: %v", body, err)
	}
	if !aborted.Aborted || aborted.Pending {
		t.Fatalf("revert abort result = %+v, want completed abort", aborted)
	}
}

func TestFileHistoryUIOffersExplicitRevertPreviewAndRecoveryControls(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	web.New(nil).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read page response: %v", err)
	}
	page := string(body)
	for _, expected := range []string{
		"data-file-history-revert-preview=\"' + escapeHTML(entry.hash) + '\"",
		"/api/worktrees/revert/status?' + new URLSearchParams({path})",
		"/api/worktrees/revert/preview?' + new URLSearchParams({path, hash})",
		"window.confirm('确认在此工作区撤销提交 '",
		"data-file-history-revert-action=\"apply\"",
		"data-file-history-revert-action=\"continue\"",
		"data-file-history-revert-action=\"abort\"",
		"冲突文件：",
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("file-history page is missing %q", expected)
		}
	}
}

func postRevertWebJSON(server *httptest.Server, endpoint string, request any) (*http.Response, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	return server.Client().Post(server.URL+endpoint, "application/json", strings.NewReader(string(body)))
}

func readRevertWebResponse(t *testing.T, response *http.Response) ([]byte, error) {
	t.Helper()
	defer response.Body.Close()
	return io.ReadAll(response.Body)
}
