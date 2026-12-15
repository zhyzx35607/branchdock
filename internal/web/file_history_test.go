package web_test

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestFileHistoryAPITracksRenamesAndReturnsCommitDiff(t *testing.T) {
	fixture := newFileHistoryWebFixture(t)
	repo, err := gitrepo.Open(fixture.repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	query := url.Values{
		"path":  {fixture.repoPath},
		"file":  {fixture.renamedPath},
		"limit": {"50"},
	}
	response, err := server.Client().Get(server.URL + "/api/worktrees/file-history?" + query.Encode())
	if err != nil {
		t.Fatalf("GET file history: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read file-history response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET file history returned %d: %s", response.StatusCode, body)
	}
	var result struct {
		Entries []struct {
			Hash         string `json:"hash"`
			Subject      string `json:"subject"`
			Author       string `json:"author"`
			Date         string `json:"date"`
			Path         string `json:"path"`
			PreviousPath string `json:"previous_path"`
			Status       string `json:"status"`
		} `json:"entries"`
		Untracked  bool `json:"untracked"`
		HasHistory bool `json:"has_history"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode file-history response %q: %v", body, err)
	}
	if result.Untracked || !result.HasHistory {
		t.Fatalf("file-history flags = untracked %t, has_history %t", result.Untracked, result.HasHistory)
	}
	byHash := make(map[string]struct {
		path         string
		previousPath string
		status       string
		subject      string
		author       string
		date         string
	}, len(result.Entries))
	for _, entry := range result.Entries {
		byHash[entry.Hash] = struct {
			path         string
			previousPath string
			status       string
			subject      string
			author       string
			date         string
		}{entry.Path, entry.PreviousPath, entry.Status, entry.Subject, entry.Author, entry.Date}
	}
	latest, ok := byHash[fixture.latestHash]
	if !ok || latest.path != fixture.renamedPath || latest.subject != "修改重命名后的文件" || latest.author == "" || latest.date == "" {
		t.Fatalf("latest file-history entry = %+v, want the latest commit for %q", latest, fixture.renamedPath)
	}
	rename, ok := byHash[fixture.renameHash]
	if !ok || rename.path != fixture.renamedPath || rename.previousPath != fixture.originalPath || rename.status == "" {
		t.Fatalf("rename file-history entry = %+v, want %q renamed to %q", rename, fixture.originalPath, fixture.renamedPath)
	}
	if _, ok := byHash[fixture.originalHash]; !ok {
		t.Fatalf("history does not include the original file commit %s: %+v", fixture.originalHash, result.Entries)
	}
	for _, entry := range result.Entries {
		if entry.Subject == "同名的无关文件" {
			t.Fatalf("history for %q included an unrelated same-basename file: %+v", fixture.renamedPath, entry)
		}
	}

	diffQuery := url.Values{
		"path":   {fixture.repoPath},
		"commit": {fixture.latestHash},
		"file":   {fixture.renamedPath},
	}
	diffResponse, err := server.Client().Get(server.URL + "/api/worktrees/file-history/diff?" + diffQuery.Encode())
	if err != nil {
		t.Fatalf("GET file-history commit diff: %v", err)
	}
	diffBody, err := io.ReadAll(diffResponse.Body)
	diffResponse.Body.Close()
	if err != nil {
		t.Fatalf("read commit diff response: %v", err)
	}
	if diffResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET file-history commit diff returned %d: %s", diffResponse.StatusCode, diffBody)
	}
	var diff gitrepo.Diff
	if err := json.Unmarshal(diffBody, &diff); err != nil {
		t.Fatalf("decode commit diff response %q: %v", diffBody, err)
	}
	if diff.Path != fixture.renamedPath || diff.Binary || !strings.Contains(diff.Text, "latest committed content") {
		t.Fatalf("commit diff = %+v, want text diff for latest file content", diff)
	}
}

func TestFileHistoryDownloadReturnsHistoricalBytesAndSafeFilename(t *testing.T) {
	fixture := newFileHistoryWebFixture(t)
	repo, err := gitrepo.Open(fixture.repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	tests := []struct {
		name     string
		commit   string
		file     string
		wantData []byte
		wantName string
	}{
		{name: "renamed current path", commit: fixture.latestHash, file: fixture.renamedPath, wantData: []byte("latest committed content\n"), wantName: "使用 指南.txt"},
		{name: "original historical path", commit: fixture.originalHash, file: fixture.originalPath, wantData: []byte("initial content\n"), wantName: "guide.txt"},
		{name: "binary bytes", commit: fixture.binaryHash, file: fixture.binaryPath, wantData: fixture.binaryData, wantName: "图像 文件.bin"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			query := url.Values{"path": {fixture.repoPath}, "commit": {test.commit}, "file": {test.file}}
			response, err := server.Client().Get(server.URL + "/api/worktrees/file-history/download?" + query.Encode())
			if err != nil {
				t.Fatalf("GET historical file: %v", err)
			}
			defer response.Body.Close()
			data, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatalf("read historical file: %v", err)
			}
			if response.StatusCode != http.StatusOK {
				t.Fatalf("GET historical file returned %d: %s", response.StatusCode, data)
			}
			if string(data) != string(test.wantData) {
				t.Errorf("historical bytes = %v, want %v", data, test.wantData)
			}
			if got := response.Header.Get("Content-Type"); got != "application/octet-stream" {
				t.Errorf("Content-Type = %q, want application/octet-stream", got)
			}
			if got := response.Header.Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			if got := response.Header.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
			}
			disposition, parameters, err := mime.ParseMediaType(response.Header.Get("Content-Disposition"))
			if err != nil {
				t.Fatalf("parse Content-Disposition: %v", err)
			}
			if disposition != "attachment" || parameters["filename"] != test.wantName {
				t.Errorf("Content-Disposition = %q with params %v, want attachment filename %q", disposition, parameters, test.wantName)
			}
		})
	}
}

func TestFileHistoryDownloadRejectsInvalidPathsAndMethods(t *testing.T) {
	fixture := newFileHistoryWebFixture(t)
	repo, err := gitrepo.Open(fixture.repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	invalidQuery := url.Values{"path": {fixture.repoPath}, "commit": {fixture.latestHash}, "file": {fixture.originalPath}}
	response, err := server.Client().Get(server.URL + "/api/worktrees/file-history/download?" + invalidQuery.Encode())
	if err != nil {
		t.Fatalf("GET missing historical path: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatalf("read missing historical path response: %v", err)
	}
	if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "不存在") {
		t.Errorf("GET missing historical path returned %d: %s", response.StatusCode, body)
	}

	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/worktrees/file-history/download", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err = server.Client().Do(request)
	if err != nil {
		t.Fatalf("POST historical download: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed || response.Header.Get("Allow") != http.MethodGet {
		t.Errorf("POST historical download returned %d with Allow %q, want 405 and GET", response.StatusCode, response.Header.Get("Allow"))
	}
}

func TestFileHistoryAPIReportsUntrackedFilesAndRejectsInvalidRequests(t *testing.T) {
	fixture := newFileHistoryWebFixture(t)
	untrackedPath := "新文件.txt"
	if err := os.WriteFile(filepath.Join(fixture.repoPath, untrackedPath), []byte("本地未跟踪\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo, err := gitrepo.Open(fixture.repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	query := url.Values{"path": {fixture.repoPath}, "file": {untrackedPath}}
	response, err := server.Client().Get(server.URL + "/api/worktrees/file-history?" + query.Encode())
	if err != nil {
		t.Fatalf("GET untracked file history: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatalf("read untracked history response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET untracked file history returned %d: %s", response.StatusCode, body)
	}
	var untracked struct {
		Entries    []json.RawMessage `json:"entries"`
		Untracked  bool              `json:"untracked"`
		HasHistory bool              `json:"has_history"`
	}
	if err := json.Unmarshal(body, &untracked); err != nil {
		t.Fatalf("decode untracked history response %q: %v", body, err)
	}
	if !untracked.Untracked || untracked.HasHistory || len(untracked.Entries) != 0 {
		t.Fatalf("untracked history response = %+v, want untracked=true, has_history=false, no entries", untracked)
	}

	invalidQueries := []url.Values{
		{"file": {fixture.renamedPath}},
		{"path": {fixture.repoPath}},
		{"path": {t.TempDir()}, "file": {fixture.renamedPath}},
		{"path": {fixture.repoPath}, "file": {"../outside.txt"}},
	}
	for _, invalidQuery := range invalidQueries {
		response, err := server.Client().Get(server.URL + "/api/worktrees/file-history?" + invalidQuery.Encode())
		if err != nil {
			t.Fatalf("GET file history with query %v: %v", invalidQuery, err)
		}
		body, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil {
			t.Fatalf("read invalid history response: %v", readErr)
		}
		if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"error"`) {
			t.Errorf("GET file history with query %v returned %d: %s", invalidQuery, response.StatusCode, body)
		}
	}

	invalidDiff := []url.Values{
		{"path": {fixture.repoPath}, "commit": {"HEAD"}, "file": {fixture.renamedPath}},
		{"path": {fixture.repoPath}, "commit": {"bad"}, "file": {fixture.renamedPath}},
		{"path": {fixture.repoPath}, "commit": {fixture.latestHash}},
	}
	for _, invalidQuery := range invalidDiff {
		response, err := server.Client().Get(server.URL + "/api/worktrees/file-history/diff?" + invalidQuery.Encode())
		if err != nil {
			t.Fatalf("GET commit diff with query %v: %v", invalidQuery, err)
		}
		body, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil {
			t.Fatalf("read invalid diff response: %v", readErr)
		}
		if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"error"`) {
			t.Errorf("GET commit diff with query %v returned %d: %s", invalidQuery, response.StatusCode, body)
		}
	}

	for _, endpoint := range []string{"/api/worktrees/file-history", "/api/worktrees/file-history/diff"} {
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

func TestFileHistoryUIOffersHistoryLookupAndDiffPreview(t *testing.T) {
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
		"id=\"file-history-section\"",
		"文件历史",
		"/api/worktrees/file-history?' + new URLSearchParams",
		"/api/worktrees/file-history/diff?' + new URLSearchParams",
		"/api/worktrees/file-history/download?' + downloadQuery",
		"downloadResponse.arrayBuffer()",
		"new TextDecoder().decode(historicalBytes)",
		"escapeHTML(new TextDecoder().decode(historicalBytes))",
		"file-history/download",
		"previous_path",
		"untracked",
		"escapeHTML(entry.path)",
		"escapeHTML(entry.subject)",
		"escapeHTML(diff.text)",
		"diff.binary ? '<p class=\"muted\">这是二进制文件，无法显示文本内容。</p>'",
	} {
		if !strings.Contains(string(page), expected) {
			t.Errorf("file-history page is missing %q", expected)
		}
	}
}

func TestFileHistoryAPIsDoNotRefreshWorktreeIndex(t *testing.T) {
	fixture := newFileHistoryWebFixture(t)
	repo, err := gitrepo.Open(fixture.repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	indexPath := fileHistoryGit(t, fixture.repoPath, "rev-parse", "--git-path", "index")
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(fixture.repoPath, indexPath)
	}
	staleTime := time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(indexPath, staleTime, staleTime); err != nil {
		t.Fatal(err)
	}
	beforeContents, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	requests := []url.Values{
		{"path": {fixture.repoPath}, "file": {fixture.renamedPath}},
		{"path": {fixture.repoPath}, "commit": {fixture.latestHash}, "file": {fixture.renamedPath}},
		{"path": {fixture.repoPath}, "commit": {fixture.originalHash}, "file": {fixture.originalPath}},
	}
	beforeWorktree, err := os.ReadFile(filepath.Join(fixture.repoPath, fixture.renamedPath))
	if err != nil {
		t.Fatal(err)
	}
	beforeHead := fileHistoryGit(t, fixture.repoPath, "rev-parse", "HEAD")
	for index, query := range requests {
		endpoint := "/api/worktrees/file-history"
		if index == 1 {
			endpoint += "/diff"
		} else if index == 2 {
			endpoint += "/download"
		}
		response, err := server.Client().Get(server.URL + endpoint + "?" + query.Encode())
		if err != nil {
			t.Fatalf("GET %s: %v", endpoint, err)
		}
		body, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil {
			t.Fatalf("read %s response: %v", endpoint, readErr)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET %s returned %d: %s", endpoint, response.StatusCode, body)
		}
		afterContents, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatal(err)
		}
		afterInfo, err := os.Stat(indexPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(afterContents) != string(beforeContents) || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
			t.Fatalf("GET %s changed the index (mtime %s -> %s)", endpoint, beforeInfo.ModTime(), afterInfo.ModTime())
		}
		afterWorktree, err := os.ReadFile(filepath.Join(fixture.repoPath, fixture.renamedPath))
		if err != nil {
			t.Fatal(err)
		}
		if string(afterWorktree) != string(beforeWorktree) || fileHistoryGit(t, fixture.repoPath, "rev-parse", "HEAD") != beforeHead {
			t.Fatalf("GET %s changed the worktree or HEAD", endpoint)
		}
	}
}

type fileHistoryWebFixture struct {
	repoPath     string
	originalPath string
	renamedPath  string
	originalHash string
	renameHash   string
	latestHash   string
	binaryPath   string
	binaryHash   string
	binaryData   []byte
}

func newFileHistoryWebFixture(t *testing.T) fileHistoryWebFixture {
	t.Helper()
	repoPath := filepath.Join(t.TempDir(), "repository with spaces")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	fileHistoryGit(t, repoPath, "init", "--quiet", "--initial-branch=main")
	fileHistoryGit(t, repoPath, "config", "user.name", "File History Web Test")
	fileHistoryGit(t, repoPath, "config", "user.email", "file-history-web-test@example.invalid")
	fileHistoryGit(t, repoPath, "config", "commit.gpgsign", "false")
	originalPath := "docs/guide.txt"
	renamedPath := "文档/使用 指南.txt"
	fileHistoryWrite(t, repoPath, originalPath, "initial content\n")
	fileHistoryGit(t, repoPath, "add", originalPath)
	fileHistoryGit(t, repoPath, "commit", "--quiet", "-m", "创建指南")
	originalHash := fileHistoryGit(t, repoPath, "rev-parse", "HEAD")
	fileHistoryWrite(t, repoPath, originalPath, "second content\n")
	fileHistoryGit(t, repoPath, "commit", "--quiet", "-am", "更新指南")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(repoPath, renamedPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	fileHistoryGit(t, repoPath, "mv", originalPath, renamedPath)
	fileHistoryGit(t, repoPath, "commit", "--quiet", "-m", "重命名指南")
	renameHash := fileHistoryGit(t, repoPath, "rev-parse", "HEAD")
	fileHistoryWrite(t, repoPath, renamedPath, "latest committed content\n")
	fileHistoryGit(t, repoPath, "commit", "--quiet", "-am", "修改重命名后的文件")
	latestHash := fileHistoryGit(t, repoPath, "rev-parse", "HEAD")
	fileHistoryWrite(t, repoPath, "other/使用 指南.txt", "unrelated matching basename\n")
	fileHistoryGit(t, repoPath, "add", "other/使用 指南.txt")
	fileHistoryGit(t, repoPath, "commit", "--quiet", "-m", "同名的无关文件")
	binaryPath := "媒体/图像 文件.bin"
	binaryData := []byte{0x00, 0xff, 0x10, 0x80, 0x00}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(repoPath, binaryPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoPath, binaryPath), binaryData, 0o644); err != nil {
		t.Fatal(err)
	}
	fileHistoryGit(t, repoPath, "add", binaryPath)
	fileHistoryGit(t, repoPath, "commit", "--quiet", "-m", "添加二进制媒体文件")
	binaryHash := fileHistoryGit(t, repoPath, "rev-parse", "HEAD")
	return fileHistoryWebFixture{
		repoPath: repoPath, originalPath: originalPath, renamedPath: renamedPath,
		originalHash: originalHash, renameHash: renameHash, latestHash: latestHash,
		binaryPath: binaryPath, binaryHash: binaryHash, binaryData: binaryData,
	}
}

func fileHistoryGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func fileHistoryWrite(t *testing.T, repoPath, name, contents string) {
	t.Helper()
	path := filepath.Join(repoPath, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}
