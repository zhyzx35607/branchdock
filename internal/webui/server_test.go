package webui

import (
	"encoding/base64"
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
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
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
	gitForUIBranchDiffTest(t, repoPath, "remote", "add", "origin", "git@github.com:octo/project.git")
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
	var result struct {
		branch_diff.Result
		CompareURL   string  `json:"compare_url"`
		CompareError *string `json:"compare_error"`
	}
	if err := json.NewDecoder(diffResponse.Body).Decode(&result); err != nil {
		diffResponse.Body.Close()
		t.Fatalf("decode branch diff: %v", err)
	}
	diffResponse.Body.Close()
	if diffResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET branch diff returned %d", diffResponse.StatusCode)
	}
	if result.CompareURL != "https://github.com/octo/project/compare/main...feature" {
		t.Errorf("compare URL = %q, want GitHub Compare URL for main...feature", result.CompareURL)
	}
	if result.CompareError != nil {
		t.Errorf("compare error = %q, want field omitted", *result.CompareError)
	}
	if result.ComparisonRange != "main...feature" {
		t.Errorf("comparison range = %q, want main...feature", result.ComparisonRange)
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
	for _, file := range result.Files {
		if file.Status != "新增" {
			t.Errorf("file %q status = %q, want 新增", file.Path, file.Status)
		}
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
	if got, want := string(markdown), branch_diff.Markdown(result.Result); got != want {
		t.Errorf("downloaded Markdown does not match comparison report\n got: %q\nwant: %q", got, want)
	}
}

func TestBranchDiffHandlerKeepsComparisonWhenCompareURLUnavailable(t *testing.T) {
	for _, test := range []struct {
		name             string
		remote           string
		wantCompareError string
	}{
		{name: "no remote", wantCompareError: "仓库未配置远程仓库，无法生成 GitHub Compare 链接"},
		{name: "non-GitHub remote", remote: "https://gitlab.com/octo/project.git", wantCompareError: "当前远程仓库不是 GitHub，无法生成 Compare 链接"},
	} {
		t.Run(test.name, func(t *testing.T) {
			repoPath := newUIBranchDiffFixture(t)
			if test.remote != "" {
				gitForUIBranchDiffTest(t, repoPath, "remote", "add", "origin", test.remote)
			}
			server, err := New(repoPath)
			if err != nil {
				t.Fatalf("create webui server: %v", err)
			}
			response := httptest.NewRecorder()
			server.handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/worktrees/branch-diff?base=main&target=feature", nil))
			if response.Code != http.StatusOK {
				t.Fatalf("GET branch diff returned %d: %s", response.Code, response.Body)
			}
			var result struct {
				branch_diff.Result
				CompareURL   *string `json:"compare_url"`
				CompareError string  `json:"compare_error"`
			}
			if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
				t.Fatalf("decode branch diff: %v", err)
			}
			if result.CompareURL == nil || *result.CompareURL != "" {
				t.Errorf("compare URL = %v, want an empty compare_url field", result.CompareURL)
			}
			if result.CompareError != test.wantCompareError {
				t.Errorf("compare error = %q, want %q", result.CompareError, test.wantCompareError)
			}
			if result.ComparisonRange != "main...feature" || len(result.Files) != 2 || result.Patch == "" {
				t.Errorf("branch diff = %+v, want a complete comparison", result.Result)
			}
		})
	}
}

func TestUnmergedWorktreeCommitsHandler(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	featureWorktree := filepath.Join(filepath.Dir(repoPath), "feature-worktree")
	gitForUIBranchDiffTest(t, repoPath, "worktree", "add", "--quiet", featureWorktree, "feature")
	writeUIBranchDiffTestFile(t, featureWorktree, "untracked-note.txt", "local note\n")

	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	httpServer := httptest.NewServer(server.handler())
	t.Cleanup(httpServer.Close)

	response, err := http.Get(httpServer.URL + "/api/worktrees/unmerged-commits?base=main")
	if err != nil {
		t.Fatalf("GET unmerged commits: %v", err)
	}
	var worktrees []gitrepo.Worktree
	if err := json.NewDecoder(response.Body).Decode(&worktrees); err != nil {
		response.Body.Close()
		t.Fatalf("decode unmerged commits: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET unmerged commits returned %d", response.StatusCode)
	}
	if len(worktrees) != 2 {
		t.Fatalf("unmerged commits returned %d worktrees, want 2", len(worktrees))
	}
	var feature *gitrepo.Worktree
	for index := range worktrees {
		if worktrees[index].Branch == "feature" {
			feature = &worktrees[index]
			break
		}
	}
	if feature == nil {
		t.Fatal("unmerged commits omitted the feature worktree")
	}
	if feature.BaseRef != "main" || feature.Ahead != 2 || feature.Behind != 1 {
		t.Errorf("feature comparison = base %q, ahead %d, behind %d; want main, 2, 1", feature.BaseRef, feature.Ahead, feature.Behind)
	}
	if len(feature.AheadCommits) != 2 || feature.AheadCommits[0].Subject != "second target commit" || feature.AheadCommits[1].Subject != "first target commit" {
		t.Errorf("feature ahead commits = %+v, want both commits newest first", feature.AheadCommits)
	}
	if len(feature.UncommittedFiles) != 1 || feature.UncommittedFiles[0].Path != "untracked-note.txt" {
		t.Errorf("feature uncommitted files = %+v, want the untracked note", feature.UncommittedFiles)
	}
}

func TestUnmergedWorktreeCommitsHandlerValidatesRequest(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()
	for _, testCase := range []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantAllow  string
	}{
		{name: "missing base", method: http.MethodGet, path: "/api/worktrees/unmerged-commits", wantStatus: http.StatusBadRequest},
		{name: "unknown base", method: http.MethodGet, path: "/api/worktrees/unmerged-commits?base=missing", wantStatus: http.StatusBadRequest},
		{name: "unsupported method", method: http.MethodPost, path: "/api/worktrees/unmerged-commits?base=main", wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodGet},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(testCase.method, testCase.path, nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != testCase.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, testCase.wantStatus, response.Body.String())
			}
			if testCase.wantAllow != "" && response.Header().Get("Allow") != testCase.wantAllow {
				t.Errorf("Allow = %q, want %q", response.Header().Get("Allow"), testCase.wantAllow)
			}
		})
	}
}

func TestBranchDiffHandlersReturnChineseErrors(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	gitForUIBranchDiffTest(t, repoPath, "switch", "--orphan", "unrelated")
	gitForUIBranchDiffTest(t, repoPath, "commit", "--allow-empty", "--quiet", "-m", "unrelated root commit")
	gitForUIBranchDiffTest(t, repoPath, "switch", "main")

	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()
	endpoints := []string{
		"/api/worktrees/branch-diff",
		"/api/worktrees/branch-diff/markdown",
	}
	cases := []struct {
		name        string
		base        string
		target      string
		wantMessage string
	}{
		{name: "missing branches", base: "", target: "", wantMessage: "请选择基准分支和目标分支"},
		{name: "missing base branch", base: "missing", target: "feature", wantMessage: "基准分支不存在或无效，请刷新分支列表后重试。"},
		{name: "missing target branch", base: "main", target: "missing", wantMessage: "目标分支不存在或无效，请刷新分支列表后重试。"},
		{name: "no common ancestor", base: "main", target: "unrelated", wantMessage: "两个分支没有共同基线，无法生成差异"},
	}
	for _, endpoint := range endpoints {
		for _, test := range cases {
			t.Run(strings.TrimPrefix(endpoint, "/api/worktrees/")+"/"+test.name, func(t *testing.T) {
				query := url.Values{"base": {test.base}, "target": {test.target}}
				request := httptest.NewRequest(http.MethodGet, endpoint+"?"+query.Encode(), nil)
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				if response.Code != http.StatusBadRequest {
					t.Fatalf("GET %s status = %d, want %d", endpoint, response.Code, http.StatusBadRequest)
				}
				var body struct {
					Error string `json:"error"`
				}
				if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
					t.Fatalf("decode error response: %v", err)
				}
				if body.Error != test.wantMessage {
					t.Errorf("error = %q, want %q", body.Error, test.wantMessage)
				}
			})
		}
	}
}

func TestBranchStatusHandler(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/branches/status?target=main", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET branch status returned %d: %s", response.Code, response.Body)
	}
	var statuses []struct {
		Branch            string `json:"branch"`
		Target            string `json:"target"`
		Ahead             int    `json:"ahead"`
		Behind            int    `json:"behind"`
		Changes           int    `json:"changes"`
		Dirty             bool   `json:"dirty"`
		LastCommit        string `json:"last_commit"`
		LastCommitMessage string `json:"last_commit_message"`
		LastCommitTime    string `json:"last_commit_time"`
	}
	if err := json.NewDecoder(response.Body).Decode(&statuses); err != nil {
		t.Fatalf("decode branch statuses: %v", err)
	}
	if len(statuses) != 2 {
		t.Fatalf("branch statuses = %+v, want feature and main", statuses)
	}
	byBranch := make(map[string]struct {
		Target            string
		Ahead             int
		Behind            int
		Changes           int
		Dirty             bool
		LastCommit        string
		LastCommitMessage string
		LastCommitTime    string
	}, len(statuses))
	for _, status := range statuses {
		byBranch[status.Branch] = struct {
			Target            string
			Ahead             int
			Behind            int
			Changes           int
			Dirty             bool
			LastCommit        string
			LastCommitMessage string
			LastCommitTime    string
		}{status.Target, status.Ahead, status.Behind, status.Changes, status.Dirty, status.LastCommit, status.LastCommitMessage, status.LastCommitTime}
	}
	feature := byBranch["feature"]
	if feature.Target != "main" || feature.Ahead != 2 || feature.Behind != 1 {
		t.Errorf("feature status = %+v, want target main, ahead 2, behind 1", feature)
	}
	if feature.LastCommitMessage != "second target commit" || feature.LastCommit == "" || feature.LastCommitTime == "" {
		t.Errorf("feature commit metadata = %+v, want latest commit details", feature)
	}
	main := byBranch["main"]
	if main.Target != "main" || main.Ahead != 0 || main.Behind != 0 || main.Changes != 0 || main.Dirty {
		t.Errorf("main status = %+v, want clean and equal to target", main)
	}

	for _, test := range []struct {
		name string
		path string
	}{
		{name: "missing target", path: "/api/branches/status"},
		{name: "invalid target", path: "/api/branches/status?target=missing"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("GET %s status = %d, want %d", test.path, response.Code, http.StatusBadRequest)
			}
			var body struct {
				Error string `json:"error"`
			}
			if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if body.Error == "" {
				t.Fatal("error response has an empty message")
			}
			if test.name == "missing target" && body.Error != "请选择比较目标分支" {
				t.Errorf("missing target error = %q, want %q", body.Error, "请选择比较目标分支")
			}
		})
	}

	methodResponse := httptest.NewRecorder()
	handler.ServeHTTP(methodResponse, httptest.NewRequest(http.MethodPost, "/api/branches/status?target=main", nil))
	if methodResponse.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST branch status returned %d, want %d", methodResponse.Code, http.StatusMethodNotAllowed)
	}
	if got := methodResponse.Header().Get("Allow"); got != http.MethodGet {
		t.Errorf("Allow header = %q, want %q", got, http.MethodGet)
	}
}

func TestWorktreeFileHandlers(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	writeUIBranchDiffTestFile(t, repoPath, "shared.txt", "staged change\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "shared.txt")
	writeUIBranchDiffTestFile(t, repoPath, "shared.txt", "unstaged change\n")
	writeUIBranchDiffTestFile(t, repoPath, "untracked.txt", "untracked content\n")
	binaryContents := []byte{0, 0xff, 0x80, 'b', 'i', 'n', 'a', 'r', 'y'}
	if err := os.WriteFile(filepath.Join(repoPath, "untracked.bin"), binaryContents, 0o644); err != nil {
		t.Fatalf("write untracked binary file: %v", err)
	}
	if err := os.Remove(filepath.Join(repoPath, "base.txt")); err != nil {
		t.Fatalf("remove tracked file: %v", err)
	}
	gitForUIBranchDiffTest(t, repoPath, "add", "-u", "--", "base.txt")

	indexPath := filepath.Join(repoPath, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read index before file diff requests: %v", err)
	}
	sharedBefore, err := os.ReadFile(filepath.Join(repoPath, "shared.txt"))
	if err != nil {
		t.Fatalf("read shared file before file diff requests: %v", err)
	}

	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	query := url.Values{"path": {repoPath}}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/worktrees/files?"+query.Encode(), nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET worktree files returned %d: %s", response.Code, response.Body)
	}
	var status gitrepo.Status
	if err := json.NewDecoder(response.Body).Decode(&status); err != nil {
		t.Fatalf("decode worktree status: %v", err)
	}
	if len(status.Files) != 4 {
		t.Fatalf("worktree files = %+v, want shared.txt, base.txt, untracked.txt, and untracked.bin", status.Files)
	}
	files := make(map[string]gitrepo.FileChange, len(status.Files))
	for _, file := range status.Files {
		files[file.Path] = file
	}
	if file := files["shared.txt"]; !file.Staged || !file.Unstaged || file.Untracked {
		t.Errorf("shared.txt status = %+v, want staged and unstaged", file)
	}
	if file := files["untracked.txt"]; !file.Untracked || file.Staged || !file.Unstaged {
		t.Errorf("untracked.txt status = %+v, want untracked with existing Unstaged semantics", file)
	}
	if file := files["base.txt"]; !file.Staged || file.Unstaged || file.Untracked {
		t.Errorf("base.txt status = %+v, want staged deletion", file)
	}
	if file := files["untracked.bin"]; !file.Untracked || file.Staged || !file.Unstaged {
		t.Errorf("untracked.bin status = %+v, want untracked with existing Unstaged semantics", file)
	}

	checks := []struct {
		name        string
		file        string
		area        string
		wantStatus  string
		wantDeleted bool
		wantBinary  bool
		contains    string
		excludes    string
	}{
		{name: "staged side", file: "shared.txt", area: "staged", wantStatus: "M", contains: "+staged change", excludes: "+unstaged change"},
		{name: "unstaged side", file: "shared.txt", area: "unstaged", wantStatus: "M", contains: "+unstaged change", excludes: "+staged change"},
		{name: "staged deletion", file: "base.txt", area: "staged", wantStatus: "D", wantDeleted: true, contains: "-base side"},
		{name: "untracked text", file: "untracked.txt", area: "untracked", wantStatus: "A", contains: "+untracked content"},
		{name: "untracked binary", file: "untracked.bin", area: "untracked", wantStatus: "A", wantBinary: true},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			query := url.Values{"path": {repoPath}, "file": {check.file}, "area": {check.area}}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/worktrees/file-diff?"+query.Encode(), nil))
			if response.Code != http.StatusOK {
				t.Fatalf("GET worktree file diff (%s) returned %d: %s", check.name, response.Code, response.Body)
			}
			var result gitrepo.WorktreeFileDiff
			if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
				t.Fatalf("decode %s worktree file diff: %v", check.name, err)
			}
			if result.Path != check.file || result.Area != check.area || result.Status != check.wantStatus {
				t.Errorf("worktree file diff metadata = %+v, want path %q, area %q, status %q", result, check.file, check.area, check.wantStatus)
			}
			if result.Deleted != check.wantDeleted || result.Binary != check.wantBinary {
				t.Errorf("worktree file diff flags = {deleted:%t binary:%t}, want {deleted:%t binary:%t}", result.Deleted, result.Binary, check.wantDeleted, check.wantBinary)
			}
			if check.contains != "" && !strings.Contains(result.Diff, check.contains) {
				t.Errorf("worktree file diff = %q, want it to contain %q", result.Diff, check.contains)
			}
			if check.excludes != "" && strings.Contains(result.Diff, check.excludes) {
				t.Errorf("worktree file diff = %q, must not contain %q", result.Diff, check.excludes)
			}
		})
	}

	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read index after file diff requests: %v", err)
	}
	if string(indexAfter) != string(indexBefore) {
		t.Error("worktree file diff requests changed the Git index")
	}
	sharedAfter, err := os.ReadFile(filepath.Join(repoPath, "shared.txt"))
	if err != nil {
		t.Fatalf("read shared file after file diff requests: %v", err)
	}
	if string(sharedAfter) != string(sharedBefore) {
		t.Errorf("worktree file diff requests changed shared.txt from %q to %q", sharedBefore, sharedAfter)
	}
	if got, err := os.ReadFile(filepath.Join(repoPath, "untracked.txt")); err != nil || string(got) != "untracked content\n" {
		t.Errorf("worktree file diff requests changed untracked.txt: contents %q, error %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(repoPath, "untracked.bin")); err != nil || string(got) != string(binaryContents) {
		t.Errorf("worktree file diff requests changed untracked.bin: contents %q, error %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(repoPath, "base.txt")); !os.IsNotExist(err) {
		t.Errorf("worktree file diff requests restored deleted file: lstat error %v", err)
	}
}

func TestWorktreeFileHandlersRejectInvalidRequests(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	tests := []struct {
		name   string
		method string
		path   string
		want   int
	}{
		{name: "files missing path", method: http.MethodGet, path: "/api/worktrees/files", want: http.StatusBadRequest},
		{name: "files relative path", method: http.MethodGet, path: "/api/worktrees/files?path=relative", want: http.StatusBadRequest},
		{name: "files unregistered path", method: http.MethodGet, path: "/api/worktrees/files?path=" + url.QueryEscape(filepath.Join(t.TempDir(), "not-a-worktree")), want: http.StatusBadRequest},
		{name: "files non GET", method: http.MethodPost, path: "/api/worktrees/files?path=" + url.QueryEscape(repoPath), want: http.StatusMethodNotAllowed},
		{name: "diff missing path", method: http.MethodGet, path: "/api/worktrees/file-diff?file=shared.txt&area=staged", want: http.StatusBadRequest},
		{name: "diff unregistered path", method: http.MethodGet, path: "/api/worktrees/file-diff?path=" + url.QueryEscape(filepath.Join(t.TempDir(), "not-a-worktree")) + "&file=shared.txt&area=staged", want: http.StatusBadRequest},
		{name: "diff file escapes worktree", method: http.MethodGet, path: "/api/worktrees/file-diff?path=" + url.QueryEscape(repoPath) + "&file=" + url.QueryEscape("../outside.txt") + "&area=staged", want: http.StatusBadRequest},
		{name: "diff missing file", method: http.MethodGet, path: "/api/worktrees/file-diff?path=" + url.QueryEscape(repoPath) + "&area=staged", want: http.StatusBadRequest},
		{name: "diff missing area", method: http.MethodGet, path: "/api/worktrees/file-diff?path=" + url.QueryEscape(repoPath) + "&file=shared.txt", want: http.StatusBadRequest},
		{name: "diff invalid area", method: http.MethodGet, path: "/api/worktrees/file-diff?path=" + url.QueryEscape(repoPath) + "&file=shared.txt&area=all", want: http.StatusBadRequest},
		{name: "diff non GET", method: http.MethodPost, path: "/api/worktrees/file-diff?path=" + url.QueryEscape(repoPath) + "&file=shared.txt&area=staged", want: http.StatusMethodNotAllowed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
			if response.Code != test.want {
				t.Fatalf("%s %s status = %d, want %d: %s", test.method, test.path, response.Code, test.want, response.Body)
			}
		})
	}
}

func TestWorkingTreePatchHandlers(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	writeUIBranchDiffTestFile(t, repoPath, "shared.txt", "staged version\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "shared.txt")
	writeUIBranchDiffTestFile(t, repoPath, "shared.txt", "unstaged version\n")
	writeUIBranchDiffTestFile(t, repoPath, "base.txt", "unstaged base version\n")
	writeUIBranchDiffTestFile(t, repoPath, "untracked.txt", "untracked content\n")

	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	statusResponse := httptest.NewRecorder()
	handler.ServeHTTP(statusResponse, httptest.NewRequest(http.MethodGet, "/api/working-tree-patch", nil))
	if statusResponse.Code != http.StatusOK {
		t.Fatalf("GET working-tree-patch returned %d: %s", statusResponse.Code, statusResponse.Body)
	}
	var status struct {
		Files []struct {
			Path      string `json:"path"`
			Staged    bool   `json:"staged"`
			Unstaged  bool   `json:"unstaged"`
			Untracked bool   `json:"untracked"`
		} `json:"files"`
	}
	if err := json.NewDecoder(statusResponse.Body).Decode(&status); err != nil {
		t.Fatalf("decode working-tree-patch status: %v", err)
	}
	statusFiles := make(map[string]struct {
		staged    bool
		unstaged  bool
		untracked bool
	}, len(status.Files))
	for _, file := range status.Files {
		statusFiles[file.Path] = struct {
			staged    bool
			unstaged  bool
			untracked bool
		}{file.Staged, file.Unstaged, file.Untracked}
	}
	if got := statusFiles["shared.txt"]; got.staged != true || got.unstaged != true || got.untracked {
		t.Errorf("shared.txt status = %+v, want staged and unstaged", got)
	}
	if got := statusFiles["base.txt"]; got.staged || got.unstaged != true || got.untracked {
		t.Errorf("base.txt status = %+v, want unstaged only", got)
	}
	if got := statusFiles["untracked.txt"]; got.staged || !got.unstaged || !got.untracked {
		t.Errorf("untracked.txt status = %+v, want unstaged and untracked", got)
	}

	type patchResponse struct {
		Source string `json:"source"`
		Files  []struct {
			Path string `json:"path"`
		} `json:"files"`
		Patch          string   `json:"patch"`
		UntrackedFiles []string `json:"untracked_files"`
	}
	postPreview := func(source string, files []string) patchResponse {
		t.Helper()
		body, err := json.Marshal(map[string]any{"source": source, "files": files})
		if err != nil {
			t.Fatalf("encode working-tree-patch request: %v", err)
		}
		request := httptest.NewRequest(http.MethodPost, "/api/working-tree-patch", strings.NewReader(string(body)))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("POST working-tree-patch returned %d: %s", response.Code, response.Body)
		}
		var result patchResponse
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatalf("decode working-tree-patch preview: %v", err)
		}
		return result
	}

	selectedFiles := []string{"shared.txt", "base.txt", "untracked.txt"}
	staged := postPreview("staged", selectedFiles)
	if staged.Source != "staged" || len(staged.Files) != 1 || staged.Files[0].Path != "shared.txt" {
		t.Errorf("staged preview files = %+v, source = %q; want only shared.txt from staged source", staged.Files, staged.Source)
	}
	if !strings.Contains(staged.Patch, "+staged version") || strings.Contains(staged.Patch, "unstaged version") || strings.Contains(staged.Patch, "unstaged base version") {
		t.Errorf("staged preview has unexpected patch content: %q", staged.Patch)
	}
	if len(staged.UntrackedFiles) != 1 || staged.UntrackedFiles[0] != "untracked.txt" {
		t.Errorf("staged preview untracked files = %v, want [untracked.txt]", staged.UntrackedFiles)
	}

	unstaged := postPreview("unstaged", selectedFiles)
	if unstaged.Source != "unstaged" || len(unstaged.Files) != 2 || unstaged.Files[0].Path != "base.txt" || unstaged.Files[1].Path != "shared.txt" {
		t.Errorf("unstaged preview files = %+v, source = %q; want base.txt and shared.txt", unstaged.Files, unstaged.Source)
	}
	if !strings.Contains(unstaged.Patch, "+unstaged version") || !strings.Contains(unstaged.Patch, "+unstaged base version") || strings.Contains(unstaged.Patch, "+staged version") {
		t.Errorf("unstaged preview has unexpected patch content: %q", unstaged.Patch)
	}
	if len(unstaged.UntrackedFiles) != 1 || unstaged.UntrackedFiles[0] != "untracked.txt" {
		t.Errorf("unstaged preview untracked files = %v, want [untracked.txt]", unstaged.UntrackedFiles)
	}

	query := url.Values{"source": {"unstaged"}}
	for _, file := range selectedFiles {
		query.Add("file", file)
	}
	downloadResponse := httptest.NewRecorder()
	handler.ServeHTTP(downloadResponse, httptest.NewRequest(http.MethodGet, "/api/working-tree-patch/download?"+query.Encode(), nil))
	if downloadResponse.Code != http.StatusOK {
		t.Fatalf("GET working-tree-patch download returned %d: %s", downloadResponse.Code, downloadResponse.Body)
	}
	if got := downloadResponse.Header().Get("Content-Type"); got != "text/x-diff; charset=utf-8" {
		t.Errorf("patch content type = %q", got)
	}
	if got := downloadResponse.Header().Get("Content-Disposition"); got != `attachment; filename="working-tree-unstaged.patch"` {
		t.Errorf("patch content disposition = %q", got)
	}
	if got := downloadResponse.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("patch cache-control = %q", got)
	}
	if got := downloadResponse.Body.String(); got != unstaged.Patch {
		t.Errorf("downloaded patch does not match preview\n got: %q\nwant: %q", got, unstaged.Patch)
	}

	invalidSourceBody := `{"source":"invalid","files":["shared.txt"]}`
	invalidSourceResponse := httptest.NewRecorder()
	handler.ServeHTTP(invalidSourceResponse, httptest.NewRequest(http.MethodPost, "/api/working-tree-patch", strings.NewReader(invalidSourceBody)))
	if invalidSourceResponse.Code != http.StatusBadRequest {
		t.Errorf("POST working-tree-patch with invalid source returned %d, want %d", invalidSourceResponse.Code, http.StatusBadRequest)
	}

	invalidDownloadQuery := url.Values{"source": {"invalid"}, "file": {"shared.txt"}}
	invalidDownloadResponse := httptest.NewRecorder()
	handler.ServeHTTP(invalidDownloadResponse, httptest.NewRequest(http.MethodGet, "/api/working-tree-patch/download?"+invalidDownloadQuery.Encode(), nil))
	if invalidDownloadResponse.Code != http.StatusBadRequest {
		t.Errorf("GET working-tree-patch download with invalid source returned %d, want %d", invalidDownloadResponse.Code, http.StatusBadRequest)
	}

	methodCases := []struct {
		method string
		path   string
		allow  string
	}{
		{method: http.MethodDelete, path: "/api/working-tree-patch", allow: "GET, POST"},
		{method: http.MethodPost, path: "/api/working-tree-patch/download", allow: http.MethodGet},
	}
	for _, test := range methodCases {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
		if response.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s status = %d, want %d", test.method, test.path, response.Code, http.StatusMethodNotAllowed)
		}
		if got := response.Header().Get("Allow"); got != test.allow {
			t.Errorf("%s %s Allow = %q, want %q", test.method, test.path, got, test.allow)
		}
	}
}

func TestWorkingTreePatchHandlersRejectEmptySelection(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	t.Run("preview", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/working-tree-patch", strings.NewReader(`{"source":"staged","files":[]}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("POST working-tree-patch with empty selection returned %d, want %d", response.Code, http.StatusBadRequest)
		}
		var body struct {
			Error string `json:"error"`
		}
		if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
			t.Fatalf("decode empty preview error: %v", err)
		}
		if body.Error != "请至少选择一个文件" {
			t.Errorf("empty preview error = %q, want a clear selection error", body.Error)
		}
	})

	t.Run("download", func(t *testing.T) {
		query := url.Values{"source": {"staged"}}
		request := httptest.NewRequest(http.MethodGet, "/api/working-tree-patch/download?"+query.Encode(), nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("GET working-tree-patch download with empty selection returned %d, want %d", response.Code, http.StatusBadRequest)
		}
		var body struct {
			Error string `json:"error"`
		}
		if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
			t.Fatalf("decode empty download error: %v", err)
		}
		if body.Error != "请至少选择一个文件" {
			t.Errorf("empty download error = %q, want a clear selection error", body.Error)
		}
	})
}

func TestWorktreeOverviewHandlerReportsRealWorktrees(t *testing.T) {
	fixturePath := t.TempDir()
	mainPath := filepath.Join(fixturePath, "main")
	linkedPath := filepath.Join(fixturePath, "linked")
	if err := os.MkdirAll(mainPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForUIBranchDiffTest(t, mainPath, "init", "--quiet", "--initial-branch=main")
	gitForUIBranchDiffTest(t, mainPath, "config", "user.name", "Worktree Overview UI Test")
	gitForUIBranchDiffTest(t, mainPath, "config", "user.email", "worktree-overview-ui-test@example.invalid")
	writeUIBranchDiffTestFile(t, mainPath, "tracked.txt", "committed content\n")
	gitForUIBranchDiffTest(t, mainPath, "add", "tracked.txt")
	gitForUIBranchDiffTest(t, mainPath, "commit", "--quiet", "-m", "创建工作区概览测试基础提交")
	gitForUIBranchDiffTest(t, mainPath, "worktree", "add", "--quiet", "-b", "feature", linkedPath)
	writeUIBranchDiffTestFile(t, mainPath, "tracked.txt", "modified main worktree\n")
	writeUIBranchDiffTestFile(t, linkedPath, "untracked.txt", "untracked linked worktree\n")

	server, err := New(mainPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	httpServer := httptest.NewServer(server.handler())
	t.Cleanup(httpServer.Close)

	response, err := http.Get(httpServer.URL + "/api/worktree-overview")
	if err != nil {
		t.Fatalf("GET worktree overview: %v", err)
	}
	var worktrees []gitrepo.Worktree
	if err := json.NewDecoder(response.Body).Decode(&worktrees); err != nil {
		response.Body.Close()
		t.Fatalf("decode worktree overview: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET worktree overview returned %d", response.StatusCode)
	}
	if len(worktrees) != 2 {
		t.Fatalf("worktree overview returned %d entries, want 2: %+v", len(worktrees), worktrees)
	}
	actual := make(map[string]gitrepo.Worktree, len(worktrees))
	for _, worktree := range worktrees {
		actual[worktree.Path] = worktree
	}
	for _, expected := range []struct {
		path          string
		branch        string
		dirty         bool
		main          bool
		current       bool
		summaryStatus string
		changedFiles  int
	}{
		{path: mainPath, branch: "main", dirty: true, main: true, current: true, summaryStatus: "ready", changedFiles: 1},
		{path: linkedPath, branch: "feature", dirty: true, summaryStatus: "ready", changedFiles: 1},
	} {
		worktree, ok := actual[expected.path]
		if !ok {
			t.Errorf("worktree overview omitted path %q", expected.path)
			continue
		}
		if worktree.Branch != expected.branch || worktree.Dirty != expected.dirty || worktree.Main != expected.main || worktree.Current != expected.current {
			t.Errorf("worktree overview entry for %q = {branch:%q dirty:%t main:%t current:%t}, want {branch:%q dirty:%t main:%t current:%t}",
				expected.path, worktree.Branch, worktree.Dirty, worktree.Main, worktree.Current,
				expected.branch, expected.dirty, expected.main, expected.current)
		}
		if worktree.SummaryStatus != expected.summaryStatus || worktree.ChangedFiles != expected.changedFiles {
			t.Errorf("worktree overview summary for %q = {status:%q files:%d}, want {status:%q files:%d}",
				expected.path, worktree.SummaryStatus, worktree.ChangedFiles, expected.summaryStatus, expected.changedFiles)
		}
	}

	legacyResponse, err := http.Get(httpServer.URL + "/api/worktrees")
	if err != nil {
		t.Fatalf("GET legacy worktrees endpoint: %v", err)
	}
	var legacyWorktrees []gitrepo.Worktree
	if err := json.NewDecoder(legacyResponse.Body).Decode(&legacyWorktrees); err != nil {
		legacyResponse.Body.Close()
		t.Fatalf("decode legacy worktrees: %v", err)
	}
	legacyResponse.Body.Close()
	if legacyResponse.StatusCode != http.StatusOK || len(legacyWorktrees) != 2 {
		t.Errorf("GET /api/worktrees returned status %d with %d entries, want status %d and 2 entries", legacyResponse.StatusCode, len(legacyWorktrees), http.StatusOK)
	}

	methodResponse := httptest.NewRecorder()
	server.handler().ServeHTTP(methodResponse, httptest.NewRequest(http.MethodPost, "/api/worktree-overview", nil))
	if methodResponse.Code != http.StatusMethodNotAllowed || methodResponse.Header().Get("Allow") != http.MethodGet {
		t.Errorf("POST worktree overview returned status %d and Allow %q, want 405 and GET", methodResponse.Code, methodResponse.Header().Get("Allow"))
	}
}

func TestWorktreeOverviewPreservesPathsWithoutOpenURLs(t *testing.T) {
	repoPath := filepath.Join(t.TempDir(), "repo with #query? marker")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForUIBranchDiffTest(t, repoPath, "init", "--quiet", "--initial-branch=main")
	gitForUIBranchDiffTest(t, repoPath, "config", "user.name", "Worktree Open Test")
	gitForUIBranchDiffTest(t, repoPath, "config", "user.email", "worktree-open-test@example.invalid")
	writeUIBranchDiffTestFile(t, repoPath, "tracked.txt", "content\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "tracked.txt")
	gitForUIBranchDiffTest(t, repoPath, "commit", "--quiet", "-m", "建立工作区打开 URL 测试提交")

	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	response := httptest.NewRecorder()
	server.handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/worktree-overview", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET worktree overview returned %d: %s", response.Code, response.Body)
	}
	var worktrees []gitrepo.Worktree
	if err := json.NewDecoder(response.Body).Decode(&worktrees); err != nil {
		t.Fatalf("decode worktree overview: %v", err)
	}
	if len(worktrees) != 1 {
		t.Fatalf("worktree overview returned %d entries, want 1", len(worktrees))
	}
	if worktrees[0].Path != repoPath {
		t.Errorf("worktree path = %q, want exact path %q", worktrees[0].Path, repoPath)
	}
	if strings.Contains(response.Body.String(), `"open_url"`) || strings.Contains(response.Body.String(), `file://`) {
		t.Errorf("worktree overview unexpectedly includes a client-open URL: %s", response.Body)
	}
}

func TestOpenWorktreeEndpointOnlyOpensExactRegisteredPathsFromSameOriginLoopback(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	var openedPaths []string
	server.openDirectory = func(path string) error {
		openedPaths = append(openedPaths, path)
		return nil
	}
	handler := server.handler()

	requestOpen := func(path, remoteAddr, host, origin string) *httptest.ResponseRecorder {
		encoded, err := json.Marshal(map[string]string{"path": path})
		if err != nil {
			t.Fatalf("encode open worktree request: %v", err)
		}
		request := httptest.NewRequest(http.MethodPost, "http://"+host+"/api/worktrees/open", strings.NewReader(string(encoded)))
		request.RemoteAddr = remoteAddr
		request.Host = host
		request.Header.Set("Origin", origin)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	const host = "localhost"
	const origin = "http://localhost"
	response := requestOpen(repoPath, "127.0.0.1:12345", host, origin)
	if response.Code != http.StatusOK {
		t.Fatalf("POST open registered worktree returned %d: %s", response.Code, response.Body)
	}
	var success struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(response.Body).Decode(&success); err != nil {
		t.Fatalf("decode open worktree response: %v", err)
	}
	if !success.OK {
		t.Fatal("POST open registered worktree returned ok=false")
	}
	if len(openedPaths) != 1 || openedPaths[0] != repoPath {
		t.Fatalf("opener received paths %q, want exact registered path %q", openedPaths, repoPath)
	}

	// A syntactically different path can resolve to the registered directory,
	// but the endpoint only accepts the exact path returned by Git.
	notExactPath := repoPath + string(os.PathSeparator)
	cases := []struct {
		name       string
		path       string
		remoteAddr string
		host       string
		origin     string
		wantStatus int
	}{
		{name: "path not exactly registered", path: notExactPath, remoteAddr: "127.0.0.1:12345", host: host, origin: origin, wantStatus: http.StatusBadRequest},
		{name: "cross origin", path: repoPath, remoteAddr: "127.0.0.1:12345", host: host, origin: "http://attacker.example", wantStatus: http.StatusForbidden},
		{name: "non loopback remote address", path: repoPath, remoteAddr: "192.0.2.10:12345", host: host, origin: origin, wantStatus: http.StatusForbidden},
		{name: "non loopback host", path: repoPath, remoteAddr: "127.0.0.1:12345", host: "attacker.example", origin: "http://attacker.example", wantStatus: http.StatusForbidden},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			response := requestOpen(test.path, test.remoteAddr, test.host, test.origin)
			if response.Code != test.wantStatus {
				t.Errorf("POST open worktree returned %d: %s, want %d", response.Code, response.Body, test.wantStatus)
			}
		})
	}
	if len(openedPaths) != 1 {
		t.Errorf("opener was called %d times after rejected requests, want only once", len(openedPaths))
	}
}

func TestWorktreeCreateListRemoveEndpoints(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	linkedPath := filepath.Join(t.TempDir(), "linked")
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	httpServer := httptest.NewServer(server.handler())
	t.Cleanup(httpServer.Close)
	postJSON := func(endpoint string, body any) (*http.Response, error) {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		return http.Post(httpServer.URL+endpoint, "application/json", strings.NewReader(string(encoded)))
	}

	createResponse, err := postJSON("/api/worktrees", map[string]any{
		"branch": "feature",
		"path":   linkedPath,
	})
	if err != nil {
		t.Fatalf("POST create worktree: %v", err)
	}
	var created struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(createResponse.Body).Decode(&created); err != nil {
		createResponse.Body.Close()
		t.Fatalf("decode create worktree response: %v", err)
	}
	createResponse.Body.Close()
	if createResponse.StatusCode != http.StatusCreated || created.Path != linkedPath {
		t.Fatalf("POST create worktree returned status %d and path %q, want %d and %q", createResponse.StatusCode, created.Path, http.StatusCreated, linkedPath)
	}

	listResponse, err := http.Get(httpServer.URL + "/api/worktrees")
	if err != nil {
		t.Fatalf("GET worktrees: %v", err)
	}
	var worktrees []gitrepo.Worktree
	if err := json.NewDecoder(listResponse.Body).Decode(&worktrees); err != nil {
		listResponse.Body.Close()
		t.Fatalf("decode worktrees: %v", err)
	}
	listResponse.Body.Close()
	if listResponse.StatusCode != http.StatusOK || len(worktrees) != 2 {
		t.Fatalf("GET worktrees returned status %d with %d entries, want %d and 2 entries", listResponse.StatusCode, len(worktrees), http.StatusOK)
	}

	removeResponse, err := postJSON("/api/worktrees/remove", map[string]any{
		"path":      linkedPath,
		"confirmed": true,
	})
	if err != nil {
		t.Fatalf("POST remove worktree: %v", err)
	}
	var removed struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(removeResponse.Body).Decode(&removed); err != nil {
		removeResponse.Body.Close()
		t.Fatalf("decode remove worktree response: %v", err)
	}
	removeResponse.Body.Close()
	if removeResponse.StatusCode != http.StatusOK || !removed.OK {
		t.Fatalf("POST remove worktree returned status %d and ok %t, want %d and true", removeResponse.StatusCode, removed.OK, http.StatusOK)
	}
	if _, err := os.Stat(linkedPath); !os.IsNotExist(err) {
		t.Errorf("removed worktree path still exists or could not be checked: %v", err)
	}
	gitForUIBranchDiffTest(t, repoPath, "show-ref", "--verify", "--quiet", "refs/heads/feature")

	listResponse, err = http.Get(httpServer.URL + "/api/worktrees")
	if err != nil {
		t.Fatalf("GET worktrees after removal: %v", err)
	}
	worktrees = nil
	if err := json.NewDecoder(listResponse.Body).Decode(&worktrees); err != nil {
		listResponse.Body.Close()
		t.Fatalf("decode worktrees after removal: %v", err)
	}
	listResponse.Body.Close()
	if listResponse.StatusCode != http.StatusOK || len(worktrees) != 1 || worktrees[0].Path != repoPath {
		t.Errorf("GET worktrees after removal returned status %d and entries %+v, want only main worktree %q", listResponse.StatusCode, worktrees, repoPath)
	}
}

func TestWorktreeRemovalEndpointReturnsChineseSafetyReasons(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	linkedPath := filepath.Join(t.TempDir(), "linked")
	gitForUIBranchDiffTest(t, repoPath, "worktree", "add", "--quiet", linkedPath, "feature")
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	httpServer := httptest.NewServer(server.handler())
	t.Cleanup(httpServer.Close)
	postJSON := func(body any) (*http.Response, error) {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		return http.Post(httpServer.URL+"/api/worktrees/remove", "application/json", strings.NewReader(string(encoded)))
	}
	cases := []struct {
		name        string
		path        string
		confirmed   bool
		wantMessage string
	}{
		{name: "requires confirmation", path: linkedPath, wantMessage: "未移除工作区：需要明确确认"},
		{name: "protects main worktree", path: repoPath, confirmed: true, wantMessage: "未移除工作区：不能移除主工作区"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			response, err := postJSON(map[string]any{"path": test.path, "confirmed": test.confirmed})
			if err != nil {
				t.Fatalf("POST remove worktree: %v", err)
			}
			defer response.Body.Close()
			var body struct {
				Error string `json:"error"`
			}
			if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if response.StatusCode != http.StatusBadRequest || !strings.HasPrefix(body.Error, test.wantMessage) {
				t.Errorf("POST remove worktree returned status %d and error %q, want %d and prefix %q", response.StatusCode, body.Error, http.StatusBadRequest, test.wantMessage)
			}
		})
	}

	writeUIBranchDiffTestFile(t, linkedPath, "uncommitted.txt", "local changes\n")
	response, err := postJSON(map[string]any{"path": linkedPath, "confirmed": true})
	if err != nil {
		t.Fatalf("POST remove dirty worktree: %v", err)
	}
	defer response.Body.Close()
	var body struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode dirty worktree error response: %v", err)
	}
	const wantDirtyReason = "未移除工作区：仍有 1 个文件存在未提交改动"
	if response.StatusCode != http.StatusBadRequest || !strings.HasPrefix(body.Error, wantDirtyReason) {
		t.Errorf("POST remove dirty worktree returned status %d and error %q, want %d and prefix %q", response.StatusCode, body.Error, http.StatusBadRequest, wantDirtyReason)
	}
}

func TestWorktreeOverviewPageWiresRemovalAction(t *testing.T) {
	response := httptest.NewRecorder()
	(&Server{}).handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	page := response.Body.String()
	for _, expected := range []string{
		`<th scope="col">操作</th>`,
		`<th scope="col">提交与文件差异</th>`,
		`点击“打开工作区”可在本机文件管理器中打开该目录。`,
		`仓库中没有可用工作区。`,
		`emptyCell.colSpan = 7;`,
		`按提交图可达性比较，不表示文件内容等价，也不判断改动能否安全合并。`,
		`fetch('/api/worktrees/unmerged-commits?' + query);`,
		`详情（${aheadCommits.length} 个基准分支不可达的提交，${uncommittedFiles.length} 个未提交文件）`,
		`make('strong', '', '基准分支不可达的提交')`,
		`没有基准分支不可达的提交。`,
		`summaryCell.textContent = worktreeChangeSummary(worktree);`,
		`function worktreeChangeSummary(worktree) {`,
		`领先 ${worktree.ahead} · 落后 ${worktree.behind} · ${worktree.changed_files} 个变更文件 · +${worktree.insertions} / -${worktree.deletions} 行`,
		`worktree.summary_status === 'clean' ? '与目标分支一致，无提交或文件差异。' : '变更摘要不可用。'`,
		`const open = make('button', 'open', '打开工作区');`,
		`fetch('/api/worktrees/open', {`,
		`body: JSON.stringify({path: worktree.path})`,
		`已在文件管理器中打开工作区`,
		`await navigator.clipboard.writeText(worktree.path);`,
		`const copyPath = make('button', 'copy', '复制路径');`,
		`const compareBranch = make('button', 'compare', '比较分支');`,
		`compareBranch.addEventListener('click', () => compareWorktreeBranch(worktree));`,
		`function compareWorktreeBranch(worktree) {`,
		`游离 HEAD 没有可比较的本地分支。`,
		`const branches = Array.from(baseSelect.options, option => option.value);`,
		`至少需要两个本地分支才能比较。`,
		`baseSelect.value = baseBranch;`,
		`targetSelect.value = worktree.branch;`,
		`branchDiffForm.requestSubmit();`,
		`branchDiffForm.scrollIntoView({behavior: 'smooth', block: 'start'});`,
		`if (worktree.current)`,
		`当前工作区不可移除`,
		`remove.addEventListener('click', () => removeWorktree(worktree));`,
		`fetch('/api/worktrees/remove'`,
		`window.confirm(`,
		`有未提交改动或被忽略的本地内容时将拒绝移除`,
		`不会删除分支`,
		`worktreeOverviewStatus.textContent = error.message;`,
		`throw error;`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("worktree overview page is missing %q", expected)
		}
	}
	if strings.Contains(page, `open_url`) || strings.Contains(page, `file://`) {
		t.Error("worktree overview page still contains an open URL")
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
		`<section class="result worktree-overview"`,
		"仓库工作区概览",
		"fetch('/api/worktree-overview')",
		"主工作区",
		"当前工作区",
		"有未提交改动",
		"干净",
		"<form id=\"branch-diff-form\"",
		"<select name=\"base\" required>",
		"<select name=\"target\" required>",
		"<button type=\"submit\" disabled>比较分支</button>",
		"compareButton.disabled = branches.length < 2;",
		"fetch('/api/worktrees/branches')",
		"fetch('/api/worktrees/branch-diff?' + query)",
		"/api/worktrees/branch-diff/markdown?' + query",
		"renderBranchDiff(body);",
		"result.base_commits",
		"result.target_commits",
		"`比较范围：${result.comparison_range}`",
		"result.patch || ''",
		"const path = file.old_path ? `${file.old_path} → ${file.path}` : file.path;",
		"二进制文件，没有可显示的文本差异。",
		"没有可显示的文件差异。",
		"id=\"branch-diff-markdown\"",
		"download=\"branch-diff.md\"",
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("branch-diff page is missing %q", expected)
		}
	}
}

func TestBranchStatusPageWiresSelectorAndRefresh(t *testing.T) {
	response := httptest.NewRecorder()
	(&Server{}).handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	page := response.Body.String()
	for _, expected := range []string{
		`<section class="result branch-status"`,
		`<th scope="col">操作</th>`,
		`id="branch-status-target"`,
		`id="branch-status-refresh"`,
		`id="branch-status-rows"`,
		`领先目标`,
		`落后目标`,
		`最近提交`,
		`fetch('/api/branches/status?' + query)`,
		`fetch('/api/worktree-overview')`,
		`branchStatusTarget.addEventListener('change', loadBranchStatuses);`,
		`document.querySelector('#branch-status-refresh').addEventListener('click', loadBranchStatuses);`,
		`else if (branches.includes('main')) branchStatusTarget.value = 'main';`,
		`else if (branches.includes('master')) branchStatusTarget.value = 'master';`,
		`未检出工作区`,
		`make('button', 'copy', '查看改动')`,
		`branchDiffForm.elements.base.value = branchStatusTarget.value;`,
		`branchDiffForm.elements.target.value = status.branch;`,
		`branchDiffForm.requestSubmit();`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("branch-status page is missing %q", expected)
		}
	}
}

func TestMergedBranchCleanupHandlers(t *testing.T) {
	repoPath := newUIMergedBranchCleanupFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	query := url.Values{
		"target":         {"main"},
		"skip_current":   {"true"},
		"skip_protected": {"true"},
	}
	preview := httptest.NewRecorder()
	handler.ServeHTTP(preview, httptest.NewRequest(http.MethodGet, "/api/branches/merged?"+query.Encode(), nil))
	if preview.Code != http.StatusOK {
		t.Fatalf("GET merged branches returned %d: %s", preview.Code, preview.Body)
	}
	var branches []struct {
		Name      string `json:"name"`
		CanDelete bool   `json:"can_delete"`
		Current   bool   `json:"current"`
		Reason    string `json:"reason"`
	}
	if err := json.NewDecoder(preview.Body).Decode(&branches); err != nil {
		t.Fatalf("decode merged branches: %v", err)
	}
	previewByName := make(map[string]struct {
		canDelete bool
		current   bool
		reason    string
	}, len(branches))
	for _, branch := range branches {
		previewByName[branch.Name] = struct {
			canDelete bool
			current   bool
			reason    string
		}{branch.CanDelete, branch.Current, branch.Reason}
	}
	if got := previewByName["feature/merged"]; !got.canDelete {
		t.Errorf("merged branch preview = %+v, want deletable", got)
	}
	if got := previewByName["feature/open"]; got.canDelete || got.reason == "" {
		t.Errorf("unmerged branch preview = %+v, want safely skipped with a reason", got)
	}
	if got := previewByName["main"]; got.canDelete || !got.current {
		t.Errorf("current target preview = %+v, want retained current branch", got)
	}
	if branchExistsInUIFixture(t, repoPath, "feature/merged") != true {
		t.Fatal("GET preview deleted the merged branch")
	}

	body, err := json.Marshal(map[string]any{
		"target":         "main",
		"branches":       []string{"feature/merged", "feature/open", "main"},
		"skip_current":   true,
		"skip_protected": true,
	})
	if err != nil {
		t.Fatalf("encode delete request: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/branches/merged", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	deleted := httptest.NewRecorder()
	handler.ServeHTTP(deleted, request)
	if deleted.Code != http.StatusOK {
		t.Fatalf("POST merged branches returned %d: %s", deleted.Code, deleted.Body)
	}
	var result struct {
		Deleted []string `json:"deleted"`
		Skipped []struct {
			Name   string `json:"name"`
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.NewDecoder(deleted.Body).Decode(&result); err != nil {
		t.Fatalf("decode delete result: %v", err)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "feature/merged" {
		t.Errorf("deleted branches = %v, want [feature/merged]", result.Deleted)
	}
	skippedByName := make(map[string]string, len(result.Skipped))
	for _, skipped := range result.Skipped {
		skippedByName[skipped.Name] = skipped.Reason
	}
	for _, name := range []string{"feature/open", "main"} {
		if skippedByName[name] == "" {
			t.Errorf("delete result did not explain why %q was skipped: %+v", name, result.Skipped)
		}
	}
	if branchExistsInUIFixture(t, repoPath, "feature/merged") {
		t.Fatal("POST delete retained selected merged branch")
	}
	for _, name := range []string{"feature/open", "main"} {
		if !branchExistsInUIFixture(t, repoPath, name) {
			t.Errorf("POST delete removed unsafe branch %q", name)
		}
	}
}

func TestMergedBranchCleanupPageWiresPreviewAndConfirmation(t *testing.T) {
	response := httptest.NewRecorder()
	(&Server{}).handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	page := response.Body.String()
	for _, expected := range []string{
		`<h2>已合并分支清理</h2>`,
		`id="merged-cleanup-target"`,
		`id="merged-cleanup-preview"`,
		`id="merged-cleanup-delete"`,
		`fetch('/api/branches/merged?' + query)`,
		`fetch('/api/branches/merged', {`,
		`branch.can_delete`,
		`branch.current`,
		`branch.default`,
		`branch.protected`,
		`当前分支`,
		`默认分支`,
		`受保护`,
		`make('button', 'remove', '删除此分支')`,
		`deleteButton.addEventListener('click', () => deleteMergedBranch(branch))`,
		`async function deleteMergedBranch(branch)`,
		`[branch.name]`,
		`确认删除已合并分支`,
		`window.confirm(`,
		`result.deleted`,
		`result.skipped`,
		`skip_current: String(mergedCleanupSkipCurrent.checked)`,
		`skip_protected: String(mergedCleanupSkipProtected.checked)`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("merged-branch cleanup page is missing %q", expected)
		}
	}
}

func TestWorkingTreePatchPageWiresSelectionPreviewAndDownload(t *testing.T) {
	response := httptest.NewRecorder()
	(&Server{}).handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	page := response.Body.String()
	for _, expected := range []string{
		`<h2>工作树补丁</h2>`,
		`id="working-tree-patch-source"`,
		`<option value="staged">`,
		`<option value="unstaged">`,
		`id="working-tree-patch-files"`,
		`id="working-tree-patch-untracked"`,
		`id="working-tree-patch-result"`,
		`filter(file => source === 'staged' ? file.staged : file.unstaged && !file.untracked)`,
		`fetch('/api/working-tree-patch')`,
		`fetch('/api/working-tree-patch', {`,
		`'/api/working-tree-patch/download?' + query`,
		`预览所选补丁`,
		`不会修改源仓库、暂存区或工作区`,
		`未跟踪文件不会进入补丁`,
		`workingTreePatchStatus.textContent = '预览完成；源仓库未被修改。';`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("working-tree-patch page is missing %q", expected)
		}
	}
	const sourceChangeListener = `workingTreePatchSource.addEventListener('change', renderWorkingTreePatchFiles);`
	if count := strings.Count(page, sourceChangeListener); count != 1 {
		t.Errorf("working-tree-patch source change listener appears %d times, want once", count)
	}
}

func TestWorktreeNetPatchPageWiresSelectedWorktreeDownload(t *testing.T) {
	response := httptest.NewRecorder()
	(&Server{}).handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	page := response.Body.String()
	for _, expected := range []string{
		`id="worktree-net-patch-export"`,
		`id="worktree-net-patch-result"`,
		`下载补丁（相对 HEAD 净差异）`,
		`new URLSearchParams({path: workspacePath})`,
		`'/api/worktrees/patch?' + query.toString()`,
		`X-Branchdock-Net-Patch-Metadata`,
		`完整 HEAD：${metadata.head}`,
		`比较范围：${metadata.comparison}`,
		`未跟踪文件不会进入 Git 补丁`,
		`link.download = 'worktree-net.patch'`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("selected-worktree net-patch export is missing %q", expected)
		}
	}
}

func TestWorktreeNetPatchHandlerDownloadsNetDiffAndMetadata(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	writeUIBranchDiffTestFile(t, repoPath, "shared.txt", "staged version\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "shared.txt")
	writeUIBranchDiffTestFile(t, repoPath, "shared.txt", "unstaged version\n")
	writeUIBranchDiffTestFile(t, repoPath, "base.txt", "unstaged base version\n")
	writeUIBranchDiffTestFile(t, repoPath, "untracked.txt", "untracked content\n")
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	query := url.Values{"path": {repoPath}}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/worktrees/patch?"+query.Encode(), nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET worktree net patch returned %d: %s", response.Code, response.Body)
	}
	if got := response.Header().Get("Content-Type"); got != "text/x-diff; charset=utf-8" {
		t.Errorf("patch content type = %q", got)
	}
	if got := response.Header().Get("Content-Disposition"); got != `attachment; filename="worktree-net.patch"` {
		t.Errorf("patch content disposition = %q", got)
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("patch cache-control = %q", got)
	}
	for _, expected := range []string{"+unstaged version", "+unstaged base version"} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("net patch is missing %q: %s", expected, response.Body)
		}
	}
	if strings.Contains(response.Body.String(), "untracked content") {
		t.Errorf("net patch unexpectedly contains untracked content: %s", response.Body)
	}
	encodedMetadata := response.Header().Get("X-Branchdock-Net-Patch-Metadata")
	if encodedMetadata == "" {
		t.Fatal("net patch response is missing metadata header")
	}
	metadataJSON, err := base64.RawURLEncoding.DecodeString(encodedMetadata)
	if err != nil {
		t.Fatalf("decode net patch metadata header: %v", err)
	}
	var metadata struct {
		Path          string `json:"path"`
		Head          string `json:"head"`
		Comparison    string `json:"comparison"`
		IncludedScope string `json:"included_scope"`
		Files         []struct {
			Path string `json:"path"`
		} `json:"files"`
		UntrackedFiles []string `json:"untracked_files"`
		Empty          bool     `json:"empty"`
	}
	if err := json.Unmarshal(metadataJSON, &metadata); err != nil {
		t.Fatalf("decode net patch metadata: %v", err)
	}
	if metadata.Path != repoPath || len(metadata.Head) != 40 || metadata.Empty {
		t.Errorf("net patch metadata identity = %+v", metadata)
	}
	if metadata.Comparison != "HEAD ("+metadata.Head+") → 工作树" || !strings.Contains(metadata.IncludedScope, "已暂存和未暂存") {
		t.Errorf("net patch metadata comparison/scope = %q / %q", metadata.Comparison, metadata.IncludedScope)
	}
	filePaths := make(map[string]bool, len(metadata.Files))
	for _, file := range metadata.Files {
		filePaths[file.Path] = true
	}
	if !filePaths["base.txt"] || !filePaths["shared.txt"] || filePaths["untracked.txt"] {
		t.Errorf("net patch metadata files = %+v", metadata.Files)
	}
	if len(metadata.UntrackedFiles) != 1 || metadata.UntrackedFiles[0] != "untracked.txt" {
		t.Errorf("net patch metadata untracked files = %v", metadata.UntrackedFiles)
	}
}

func TestWorktreeNetPatchHandlerEmptyAndRejectsInvalidRequests(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	query := url.Values{"path": {repoPath}}
	emptyResponse := httptest.NewRecorder()
	handler.ServeHTTP(emptyResponse, httptest.NewRequest(http.MethodGet, "/api/worktrees/patch?"+query.Encode(), nil))
	if emptyResponse.Code != http.StatusOK {
		t.Fatalf("GET empty worktree net patch returned %d: %s", emptyResponse.Code, emptyResponse.Body)
	}
	if got := emptyResponse.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Errorf("empty response content type = %q, want JSON", got)
	}
	if got := emptyResponse.Header().Get("Content-Disposition"); got != "" {
		t.Errorf("empty response unexpectedly has content disposition %q", got)
	}
	if got := emptyResponse.Header().Get("X-Branchdock-Net-Patch-Metadata"); got != "" {
		t.Errorf("empty response unexpectedly has metadata header %q", got)
	}
	var emptyMetadata struct {
		Path  string `json:"path"`
		Head  string `json:"head"`
		Empty bool   `json:"empty"`
		Files []any  `json:"files"`
	}
	if err := json.NewDecoder(emptyResponse.Body).Decode(&emptyMetadata); err != nil {
		t.Fatalf("decode empty net patch response: %v", err)
	}
	if emptyMetadata.Path != repoPath || len(emptyMetadata.Head) != 40 || !emptyMetadata.Empty || len(emptyMetadata.Files) != 0 {
		t.Errorf("empty net patch metadata = %+v", emptyMetadata)
	}

	invalidCases := []struct {
		name   string
		method string
		path   string
		want   int
	}{
		{name: "missing path", method: http.MethodGet, path: "/api/worktrees/patch", want: http.StatusBadRequest},
		{name: "relative path", method: http.MethodGet, path: "/api/worktrees/patch?path=relative", want: http.StatusBadRequest},
		{name: "unregistered path", method: http.MethodGet, path: "/api/worktrees/patch?path=" + url.QueryEscape(filepath.Join(t.TempDir(), "not-a-worktree")), want: http.StatusBadRequest},
		{name: "non GET", method: http.MethodPost, path: "/api/worktrees/patch?" + query.Encode(), want: http.StatusMethodNotAllowed},
	}
	for _, test := range invalidCases {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
			if response.Code != test.want {
				t.Fatalf("%s %s returned %d, want %d: %s", test.method, test.path, response.Code, test.want, response.Body)
			}
			if test.name == "non GET" && response.Header().Get("Allow") != http.MethodGet {
				t.Errorf("non-GET Allow header = %q, want %q", response.Header().Get("Allow"), http.MethodGet)
			}
		})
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

func newUIMergedBranchCleanupFixture(t *testing.T) string {
	t.Helper()
	repoPath := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForUIBranchDiffTest(t, repoPath, "init", "--quiet", "--initial-branch=main")
	gitForUIBranchDiffTest(t, repoPath, "config", "user.name", "Merged Branch UI Test")
	gitForUIBranchDiffTest(t, repoPath, "config", "user.email", "merged-branch-ui-test@example.invalid")
	writeUIBranchDiffTestFile(t, repoPath, "base.txt", "base\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "base.txt")
	gitForUIBranchDiffTest(t, repoPath, "commit", "--quiet", "-m", "建立基线")
	gitForUIBranchDiffTest(t, repoPath, "switch", "--quiet", "--create", "feature/merged")
	writeUIBranchDiffTestFile(t, repoPath, "merged.txt", "merged\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "merged.txt")
	gitForUIBranchDiffTest(t, repoPath, "commit", "--quiet", "-m", "建立已合并功能分支")
	gitForUIBranchDiffTest(t, repoPath, "switch", "--quiet", "main")
	gitForUIBranchDiffTest(t, repoPath, "merge", "--quiet", "--no-ff", "feature/merged", "-m", "合并功能分支")
	gitForUIBranchDiffTest(t, repoPath, "switch", "--quiet", "--create", "feature/open")
	writeUIBranchDiffTestFile(t, repoPath, "open.txt", "open\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "open.txt")
	gitForUIBranchDiffTest(t, repoPath, "commit", "--quiet", "-m", "建立未合并功能分支")
	gitForUIBranchDiffTest(t, repoPath, "switch", "--quiet", "main")
	return repoPath
}

func branchExistsInUIFixture(t *testing.T, repoPath, branch string) bool {
	t.Helper()
	command := exec.Command("git", "-C", repoPath, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if err := command.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return false
		}
		t.Fatalf("check branch %q: %v", branch, err)
	}
	return true
}

func writeUIBranchDiffTestFile(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
