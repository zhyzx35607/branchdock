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
	gitForBranchDiffWebTest(t, repoPath, "branch", "-m", "feature", "feature/compare")
	gitForBranchDiffWebTest(t, repoPath, "remote", "add", "origin", "git@github.com:example/project.git")
	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	query := url.Values{"path": {repoPath}, "base": {"refs/heads/main"}, "target": {"refs/heads/feature/compare"}}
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
	var payload struct {
		branch_diff.Result
		MarkdownReport string `json:"markdown_report"`
		CompareURL     string `json:"compare_url"`
		CompareError   string `json:"compare_error"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode branch-diff response %q: %v", body, err)
	}
	result := payload.Result
	if result.Base != "main" || result.Target != "feature/compare" || result.MergeBase == "" || result.ComparisonMode != branch_diff.ComparisonModeThreeDot {
		t.Fatalf("branch-diff refs = %+v, want main/feature/compare with a merge base", result)
	}
	if payload.CompareURL != "https://github.com/example/project/compare/main...feature%2Fcompare" || payload.CompareError != "" {
		t.Fatalf("branch-diff Compare metadata = url %q, error %q", payload.CompareURL, payload.CompareError)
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
	if payload.MarkdownReport != branch_diff.Markdown(result) {
		t.Fatalf("branch-diff markdown_report differs from the same comparison result")
	}
	if !strings.Contains(payload.MarkdownReport, "feature.txt") || !strings.Contains(payload.MarkdownReport, "+feature line") {
		t.Fatalf("branch-diff markdown_report is missing comparison details: %s", payload.MarkdownReport)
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

	markdownResponse, err := http.Get(server.URL + "/api/worktrees/branch-diff/markdown?" + query.Encode())
	if err != nil {
		t.Fatalf("GET branch-diff Markdown: %v", err)
	}
	markdown, err := io.ReadAll(markdownResponse.Body)
	markdownResponse.Body.Close()
	if err != nil {
		t.Fatalf("read branch-diff Markdown response: %v", err)
	}
	if markdownResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET branch-diff Markdown returned %d: %s", markdownResponse.StatusCode, markdown)
	}
	if got := markdownResponse.Header.Get("Content-Type"); got != "text/markdown; charset=utf-8" {
		t.Errorf("Markdown content type = %q, want text/markdown; charset=utf-8", got)
	}
	if got := markdownResponse.Header.Get("Content-Disposition"); got != `attachment; filename="branch-diff.md"` {
		t.Errorf("Markdown content disposition = %q", got)
	}
	if string(markdown) != payload.MarkdownReport {
		t.Errorf("downloaded Markdown differs from JSON markdown_report\nJSON: %q\nDownload: %q", payload.MarkdownReport, markdown)
	}
	if !strings.Contains(string(markdown), "共同祖先") || !strings.Contains(string(markdown), "feature.txt") {
		t.Errorf("three-dot Markdown report missing comparison details: %s", markdown)
	}
	if strings.Contains(string(markdown), "Compare 链接") || strings.Contains(string(markdown), "compare_url") {
		t.Errorf("three-dot Markdown report contains Compare metadata: %s", markdown)
	}
}

func TestBranchDiffAPIReportsCompareErrorsWithoutFailingDiff(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		remote     string
		compareErr string
	}{
		{
			name:       "no remote",
			compareErr: "仓库未配置远程仓库，无法生成 GitHub Compare 链接",
		},
		{
			name:       "non GitHub remote",
			remote:     "https://gitlab.com/example/project.git",
			compareErr: "当前远程仓库不是 GitHub，无法生成 Compare 链接",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			repoPath := newBranchDiffWebFixture(t)
			if testCase.remote != "" {
				gitForBranchDiffWebTest(t, repoPath, "remote", "add", "origin", testCase.remote)
			}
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
			var payload struct {
				branch_diff.Result
				MarkdownReport string `json:"markdown_report"`
				CompareURL     string `json:"compare_url"`
				CompareError   string `json:"compare_error"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatalf("decode branch-diff response %q: %v", body, err)
			}
			if payload.CompareURL != "" || payload.CompareError != testCase.compareErr {
				t.Fatalf("branch-diff Compare metadata = url %q, error %q", payload.CompareURL, payload.CompareError)
			}
			if payload.Empty || len(payload.Files) != 1 || payload.Files[0].Path != "feature.txt" {
				t.Fatalf("branch-diff result = %+v, want successful feature.txt diff", payload.Result)
			}
			if payload.MarkdownReport != branch_diff.Markdown(payload.Result) {
				t.Fatal("branch-diff markdown_report differs from the same comparison result")
			}
		})
	}
}

func TestBranchDiffSupportsCommitIshAndExactRange(t *testing.T) {
	repoPath := newBranchDiffWebFixture(t)
	gitForBranchDiffWebTest(t, repoPath, "remote", "add", "origin", "https://github.com/example/project.git")
	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	queries := []url.Values{
		{"path": {repoPath}, "base": {"HEAD"}, "target": {"feature"}},
		{"path": {repoPath}, "range": {"main..feature"}},
	}
	for _, query := range queries {
		response, err := http.Get(server.URL + "/api/worktrees/branch-diff?" + query.Encode())
		if err != nil {
			t.Fatalf("GET exact branch diff with query %v: %v", query, err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatalf("read exact branch-diff response: %v", err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET exact branch diff with query %v returned %d: %s", query, response.StatusCode, body)
		}
		var payload struct {
			branch_diff.Result
			MarkdownReport string `json:"markdown_report"`
			CompareURL     string `json:"compare_url"`
			CompareError   string `json:"compare_error"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("decode exact branch-diff response %q: %v", body, err)
		}
		result := payload.Result
		if payload.MarkdownReport != branch_diff.Markdown(result) {
			t.Error("exact comparison markdown_report differs from the same comparison result")
		}
		if result.ComparisonMode != branch_diff.ComparisonModeExactEndpoints || result.MergeBase != "" || len(result.BaseCommits) != 0 || len(result.TargetCommits) != 0 {
			t.Errorf("exact comparison metadata = %+v", result)
		}
		if payload.CompareURL != "" || payload.CompareError != "精确端点比较暂不支持 GitHub Compare 链接。" {
			t.Errorf("exact comparison Compare metadata = url %q, error %q", payload.CompareURL, payload.CompareError)
		}
		if result.Empty || len(result.Files) != 1 || result.Files[0].Path != "feature.txt" {
			t.Errorf("exact comparison files = %+v, want feature.txt", result.Files)
		}
		if query.Get("range") != "" && result.ComparisonRange != "main..feature" {
			t.Errorf("exact comparison range = %q, want main..feature", result.ComparisonRange)
		}

		markdownResponse, err := http.Get(server.URL + "/api/worktrees/branch-diff/markdown?" + query.Encode())
		if err != nil {
			t.Fatalf("GET exact branch-diff Markdown with query %v: %v", query, err)
		}
		markdown, err := io.ReadAll(markdownResponse.Body)
		markdownResponse.Body.Close()
		if err != nil {
			t.Fatalf("read exact Markdown response: %v", err)
		}
		if markdownResponse.StatusCode != http.StatusOK {
			t.Fatalf("GET exact Markdown returned %d: %s", markdownResponse.StatusCode, markdown)
		}
		if string(markdown) != payload.MarkdownReport {
			t.Errorf("exact Markdown download differs from JSON markdown_report\nJSON: %q\nDownload: %q", payload.MarkdownReport, markdown)
		}
		if !strings.Contains(string(markdown), "精确端点差异") || strings.Contains(string(markdown), "共同祖先") {
			t.Errorf("exact Markdown report has incorrect comparison details: %s", markdown)
		}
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
		{"path": {repoPath}, "range": {"main...feature"}},
		{"path": {repoPath}, "range": {"main..feature..main"}},
		{"path": {repoPath}, "range": {"main..feature"}, "base": {"main"}, "target": {"feature"}},
	}
	for _, query := range invalidQueries {
		for _, endpoint := range []string{"/api/worktrees/branch-diff", "/api/worktrees/branch-diff/patch", "/api/worktrees/branch-diff/markdown"} {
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

	for _, endpoint := range []string{"/api/worktrees/branch-diff", "/api/worktrees/branch-diff/patch", "/api/worktrees/branch-diff/markdown"} {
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

func TestBranchDiffUIOffersRefAndRangeInputsAndDownloads(t *testing.T) {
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
		"基准端点（分支 / tag / 提交）<input name=\"base\"",
		"目标端点（分支 / tag / 提交）<input name=\"target\"",
		"精确范围（可选；填写后优先使用）<input name=\"range\"",
		"/api/worktrees/branch-diff?' + query",
		"/api/worktrees/branch-diff/patch?' + query",
		"/api/worktrees/branch-diff/markdown?' + query",
		"query.set('range', comparisonRange)",
		"function renderBranchDiff(result, resultEl)",
		"result.comparison_mode",
		"file.old_path",
		"<summary>查看统一差异</summary>",
		"escapeHTML(patch)",
		"id=\"branch-diff-download\"",
		"download=\"branch-diff.patch\"",
		"download=\"branch-diff.md\"",
		".branch-diff-download[hidden] { display: none; }",
		"markdown_report",
		"id=\"branch-diff-note\" data-review-note",
		"评审备注",
		"仅在当前页的当前比较中保留，重新比较或刷新页面后清空。",
		"URL.createObjectURL(new Blob([report]",
		"URL.revokeObjectURL(objectURL)",
		"download.removeAttribute('href')",
		"markdownDownload.removeAttribute('href')",
		"markdownDownload.onclick = null",
		"markdownDownload.onclick = event =>",
		"event.preventDefault()",
		"resultEl.querySelector('#branch-diff-note').value",
		"const report = result.markdown_report",
		"## 评审备注",
		"base..target",
		"result.compare_url",
		"result.compare_error",
		"复制 Compare 链接",
		"navigator.clipboard.writeText(compareURL)",
		"aria-live=\"polite\"",
		"status.textContent = '已复制 Compare 链接。'",
		"status.textContent = '复制失败，请手动复制 Compare 链接：' + compareURL",
		"link.textContent = compareURL",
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
