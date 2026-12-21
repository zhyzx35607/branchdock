package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/merge_preview"
)

func TestWorktreeMergePreviewHandlerUsesCurrentWorktreeHeads(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	featureWorktree := filepath.Join(filepath.Dir(repoPath), "feature-worktree")
	gitForUIBranchDiffTest(t, repoPath, "worktree", "add", "--quiet", featureWorktree, "feature")

	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	query := url.Values{
		"source_path": {featureWorktree},
		"target_path": {repoPath},
	}
	response := httptest.NewRecorder()
	server.handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/worktrees/merge-preview-by-path?"+query.Encode(), nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET worktree merge preview returned %d: %s", response.Code, response.Body.String())
	}

	var result merge_preview.Result
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode worktree merge preview response: %v", err)
	}
	sourceHead := gitForUIBranchDiffTest(t, featureWorktree, "rev-parse", "HEAD")
	targetHead := gitForUIBranchDiffTest(t, repoPath, "rev-parse", "HEAD")
	if result.SourceBranch != "feature" || result.TargetBranch != "main" {
		t.Errorf("preview direction = %q into %q, want feature into main", result.SourceBranch, result.TargetBranch)
	}
	if result.SourceOID != sourceHead || result.TargetOID != targetHead {
		t.Errorf("preview OIDs = source %q, target %q; want source %q, target %q", result.SourceOID, result.TargetOID, sourceHead, targetHead)
	}
	if result.Status != merge_preview.StatusAutoMerge {
		t.Errorf("preview status = %q, want %q", result.Status, merge_preview.StatusAutoMerge)
	}
}

func TestWorktreeMergePreviewHandlerValidatesRequest(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	unknownPath := filepath.Join(t.TempDir(), "not-a-worktree")
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()
	validQuery := url.Values{"source_path": {repoPath}, "target_path": {repoPath}}

	for _, testCase := range []struct {
		name       string
		method     string
		query      url.Values
		wantStatus int
		wantAllow  string
	}{
		{name: "missing source path", method: http.MethodGet, query: url.Values{"target_path": {repoPath}}, wantStatus: http.StatusBadRequest},
		{name: "empty target path", method: http.MethodGet, query: url.Values{"source_path": {repoPath}, "target_path": {" "}}, wantStatus: http.StatusBadRequest},
		{name: "unregistered source path", method: http.MethodGet, query: url.Values{"source_path": {unknownPath}, "target_path": {repoPath}}, wantStatus: http.StatusBadRequest},
		{name: "unsupported method", method: http.MethodPost, query: validQuery, wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodGet},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(testCase.method, "/api/worktrees/merge-preview-by-path?"+testCase.query.Encode(), nil)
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

func TestCompareWorktreeCommitsHandler(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	featureWorktree := filepath.Join(filepath.Dir(repoPath), "feature-worktree")
	gitForUIBranchDiffTest(t, repoPath, "worktree", "add", "--quiet", featureWorktree, "feature")
	writeUIBranchDiffTestFile(t, repoPath, "main-note.txt", "main worktree note\n")
	writeUIBranchDiffTestFile(t, featureWorktree, "feature-note.txt", "feature worktree note\n")

	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	query := url.Values{
		"first":  {repoPath},
		"second": {featureWorktree},
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/worktrees/compare-commits?"+query.Encode(), nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET compare commits returned %d: %s", response.Code, response.Body.String())
	}
	var comparison gitrepo.WorktreeCommitComparison
	if err := json.NewDecoder(response.Body).Decode(&comparison); err != nil {
		t.Fatalf("decode compare commits response: %v", err)
	}
	if comparison.First.Path != repoPath || comparison.Second.Path != featureWorktree {
		t.Errorf("comparison paths = %q and %q, want %q and %q", comparison.First.Path, comparison.Second.Path, repoPath, featureWorktree)
	}
	if !comparison.HasCommonBase || comparison.MergeBase == "" || comparison.SameHead {
		t.Errorf("comparison ancestry = common base %t (%q), same head %t; want common base and different heads", comparison.HasCommonBase, comparison.MergeBase, comparison.SameHead)
	}
	if len(comparison.FirstOnly) != 1 || comparison.FirstOnly[0].Subject != "base-side commit" {
		t.Errorf("first-only commits = %+v, want the base-side commit", comparison.FirstOnly)
	}
	if len(comparison.SecondOnly) != 2 || comparison.SecondOnly[0].Subject != "second target commit" || comparison.SecondOnly[1].Subject != "first target commit" {
		t.Errorf("second-only commits = %+v, want both feature commits newest first", comparison.SecondOnly)
	}
	if len(comparison.FirstOnly) == 1 && (len(comparison.FirstOnly[0].Files) != 1 || comparison.FirstOnly[0].Files[0].Path != "base.txt") {
		t.Errorf("first-only commit files = %+v, want base.txt", comparison.FirstOnly[0].Files)
	}
	if len(comparison.First.DirtyFiles) != 1 || comparison.First.DirtyFiles[0].Path != "main-note.txt" {
		t.Errorf("first dirty files = %+v, want main-note.txt", comparison.First.DirtyFiles)
	}
	if len(comparison.Second.DirtyFiles) != 1 || comparison.Second.DirtyFiles[0].Path != "feature-note.txt" {
		t.Errorf("second dirty files = %+v, want feature-note.txt", comparison.Second.DirtyFiles)
	}
}

func TestCompareWorktreeCommitsHandlerValidatesRequest(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()
	unknownPath := filepath.Join(t.TempDir(), "not-a-worktree")
	validQuery := url.Values{"first": {repoPath}, "second": {repoPath}}

	for _, testCase := range []struct {
		name       string
		method     string
		query      url.Values
		wantStatus int
		wantAllow  string
	}{
		{name: "missing first path", method: http.MethodGet, query: url.Values{"second": {repoPath}}, wantStatus: http.StatusBadRequest},
		{name: "empty second path", method: http.MethodGet, query: url.Values{"first": {repoPath}, "second": {" "}}, wantStatus: http.StatusBadRequest},
		{name: "unregistered path", method: http.MethodGet, query: url.Values{"first": {unknownPath}, "second": {repoPath}}, wantStatus: http.StatusBadRequest},
		{name: "unsupported method", method: http.MethodPost, query: validQuery, wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodGet},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(testCase.method, "/api/worktrees/compare-commits?"+testCase.query.Encode(), nil)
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

func TestCompareWorktreeCommitsHandlerAllowsSameWorktree(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	query := url.Values{"first": {repoPath}, "second": {repoPath}}
	response := httptest.NewRecorder()
	server.handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/worktrees/compare-commits?"+query.Encode(), nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET same-worktree comparison returned %d: %s", response.Code, response.Body.String())
	}
	var comparison gitrepo.WorktreeCommitComparison
	if err := json.NewDecoder(response.Body).Decode(&comparison); err != nil {
		t.Fatalf("decode same-worktree comparison response: %v", err)
	}
	if comparison.First.Path != repoPath || comparison.Second.Path != repoPath || !comparison.SameHead {
		t.Errorf("same-worktree comparison = paths %q and %q, same head %t; want %q for both paths and same HEAD", comparison.First.Path, comparison.Second.Path, comparison.SameHead, repoPath)
	}
	if len(comparison.FirstOnly) != 0 || len(comparison.SecondOnly) != 0 {
		t.Errorf("same-worktree unique commits = first %+v, second %+v; want none", comparison.FirstOnly, comparison.SecondOnly)
	}
}

func TestWorktreeCommitComparisonPageMarkers(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	response := httptest.NewRecorder()
	server.handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d", response.Code)
	}
	page := response.Body.String()
	for _, marker := range []string{
		`id="worktree-commit-compare-form"`,
		`id="worktree-commit-compare-result"`,
		`id="worktree-merge-preview-button"`,
		`id="worktree-merge-preview-result"`,
		`来源工作区`,
		`目标工作区`,
		`暂存、未暂存和未跟踪改动均不参与`,
		`/api/worktrees/merge-preview-by-path?`,
		`placeholder.value = '';`,
		`worktreeCommitCompareButton.disabled = worktrees.length < 2;`,
		`/api/worktrees/compare-commits?`,
		`fetch('/api/worktrees')`,
	} {
		if !strings.Contains(page, marker) {
			t.Errorf("embedded page does not contain comparison marker %q", marker)
		}
	}
}
