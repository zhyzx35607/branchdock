package webui

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestBranchStatusFiltersAndCSVExport(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	remotePath := filepath.Join(filepath.Dir(repoPath), "origin.git")
	gitForUIBranchDiffTest(t, filepath.Dir(repoPath), "init", "--bare", "--quiet", remotePath)
	gitForUIBranchDiffTest(t, repoPath, "remote", "add", "origin", remotePath)
	gitForUIBranchDiffTest(t, repoPath, "push", "--quiet", "origin", "feature:refs/heads/feature")
	gitForUIBranchDiffTest(t, repoPath, "fetch", "--quiet", "origin")
	gitForUIBranchDiffTest(t, repoPath, "branch", "--set-upstream-to=origin/feature", "feature")

	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	httpServer := httptest.NewServer(server.handler())
	t.Cleanup(httpServer.Close)

	for _, testCase := range []struct {
		name       string
		query      url.Values
		wantBranch string
	}{
		{name: "merged branches", query: url.Values{"target": {"main"}, "merged": {"merged"}}, wantBranch: "main"},
		{name: "unmerged branches", query: url.Values{"target": {"main"}, "merged": {"unmerged"}}, wantBranch: "feature"},
		{name: "tracked branches", query: url.Values{"target": {"main"}, "tracking": {"tracked"}}, wantBranch: "feature"},
		{name: "untracked branches", query: url.Values{"target": {"main"}, "tracking": {"untracked"}}, wantBranch: "main"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response, err := http.Get(httpServer.URL + "/api/branches/status?" + testCase.query.Encode())
			if err != nil {
				t.Fatalf("GET branch statuses: %v", err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("GET branch statuses returned %d", response.StatusCode)
			}
			var statuses []struct {
				Branch string `json:"branch"`
			}
			if err := json.NewDecoder(response.Body).Decode(&statuses); err != nil {
				t.Fatalf("decode branch statuses: %v", err)
			}
			if len(statuses) != 1 || statuses[0].Branch != testCase.wantBranch {
				t.Fatalf("branches = %+v, want only %q", statuses, testCase.wantBranch)
			}
		})
	}

	t.Run("CSV exports only filtered results", func(t *testing.T) {
		query := url.Values{
			"target":   {"main"},
			"merged":   {"unmerged"},
			"tracking": {"tracked"},
			"format":   {"csv"},
		}
		response, err := http.Get(httpServer.URL + "/api/branches/status?" + query.Encode())
		if err != nil {
			t.Fatalf("GET branch status CSV: %v", err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET branch status CSV returned %d", response.StatusCode)
		}
		if got := response.Header.Get("Content-Type"); got != "text/csv; charset=utf-8" {
			t.Errorf("Content-Type = %q, want text/csv; charset=utf-8", got)
		}
		if got := response.Header.Get("Content-Disposition"); got != `attachment; filename="branch-status.csv"` {
			t.Errorf("Content-Disposition = %q, want branch status attachment", got)
		}
		rows, err := csv.NewReader(response.Body).ReadAll()
		if err != nil {
			t.Fatalf("read branch status CSV: %v", err)
		}
		wantHeader := []string{"分支", "状态", "上游分支", "比较目标", "领先", "落后", "改动数", "工作区是否有改动", "最近提交", "最近提交说明", "最近提交时间"}
		if len(rows) != 2 || strings.Join(rows[0], "|") != strings.Join(wantHeader, "|") {
			t.Fatalf("CSV rows = %+v, want header and one filtered row", rows)
		}
		if rows[1][0] != "feature" || rows[1][1] != "未合并" || rows[1][2] != "origin/feature" || rows[1][3] != "main" {
			t.Errorf("CSV filtered row = %+v, want feature's unmerged tracked status", rows[1])
		}
		if rows[1][8] == "" || rows[1][9] != "second target commit" || rows[1][10] == "" {
			t.Errorf("CSV commit metadata = %+v, want hash, subject, and time", rows[1][8:])
		}
	})
}

func TestBranchStatusRejectsInvalidFiltersAndFormat(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()
	for _, testCase := range []struct {
		name  string
		query url.Values
	}{
		{name: "invalid merged filter", query: url.Values{"target": {"main"}, "merged": {"yes"}}},
		{name: "invalid tracking filter", query: url.Values{"target": {"main"}, "tracking": {"yes"}}},
		{name: "invalid format", query: url.Values{"target": {"main"}, "format": {"xml"}}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/branches/status?"+testCase.query.Encode(), nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("GET branch statuses returned %d, want %d: %s", response.Code, http.StatusBadRequest, response.Body.String())
			}
		})
	}
}
