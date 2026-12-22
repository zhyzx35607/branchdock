package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
)

func TestCommitRangeHandlers(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	wantCommits, err := branch_diff.ListCommitRangeCommits(repoPath, "main")
	if err != nil {
		t.Fatalf("list commit range commits: %v", err)
	}
	commitsResponse := httptest.NewRecorder()
	handler.ServeHTTP(commitsResponse, httptest.NewRequest(http.MethodGet, "/api/worktrees/commit-range/commits?ref=main", nil))
	if commitsResponse.Code != http.StatusOK {
		t.Fatalf("GET commit range commits returned %d: %s", commitsResponse.Code, commitsResponse.Body.String())
	}
	if got := commitsResponse.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("commit list content type = %q, want JSON", got)
	}
	var gotCommits []branch_diff.Commit
	if err := json.NewDecoder(commitsResponse.Body).Decode(&gotCommits); err != nil {
		t.Fatalf("decode commit range commits response: %v", err)
	}
	if !reflect.DeepEqual(gotCommits, wantCommits) {
		t.Errorf("commit range commits = %+v, want %+v", gotCommits, wantCommits)
	}

	featureCommits, err := branch_diff.ListCommitRangeCommits(repoPath, "feature")
	if err != nil {
		t.Fatalf("list feature commit range commits: %v", err)
	}
	startRef := featureCommits[1].Hash
	endRef := featureCommits[0].Hash
	wantResult, err := branch_diff.CompareCommitRange(repoPath, startRef, endRef)
	if err != nil {
		t.Fatalf("compare commit range: %v", err)
	}
	rangeQuery := url.Values{"start": {startRef}, "end": {endRef}}
	rangeResponse := httptest.NewRecorder()
	handler.ServeHTTP(rangeResponse, httptest.NewRequest(http.MethodGet, "/api/worktrees/commit-range?"+rangeQuery.Encode(), nil))
	if rangeResponse.Code != http.StatusOK {
		t.Fatalf("GET commit range returned %d: %s", rangeResponse.Code, rangeResponse.Body.String())
	}
	if got := rangeResponse.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("commit range content type = %q, want JSON", got)
	}
	var gotResult map[string]json.RawMessage
	if err := json.NewDecoder(rangeResponse.Body).Decode(&gotResult); err != nil {
		t.Fatalf("decode commit range response: %v", err)
	}
	if gotResult == nil {
		t.Fatal("commit range response is not a JSON object")
	}
	wantJSON, err := json.Marshal(wantResult)
	if err != nil {
		t.Fatalf("encode expected commit range response: %v", err)
	}
	var wantPayload map[string]json.RawMessage
	if err := json.Unmarshal(wantJSON, &wantPayload); err != nil {
		t.Fatalf("decode expected commit range response: %v", err)
	}
	if !reflect.DeepEqual(gotResult, wantPayload) {
		t.Errorf("commit range result = %+v, want %+v", gotResult, wantResult)
	}
}

func TestCommitRangeHandlersValidateRequest(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	for _, testCase := range []struct {
		name        string
		method      string
		path        string
		wantStatus  int
		wantAllow   string
		wantChinese bool
	}{
		{name: "missing commit list ref", method: http.MethodGet, path: "/api/worktrees/commit-range/commits", wantStatus: http.StatusBadRequest, wantChinese: true},
		{name: "missing start ref", method: http.MethodGet, path: "/api/worktrees/commit-range?end=feature", wantStatus: http.StatusBadRequest, wantChinese: true},
		{name: "missing end ref", method: http.MethodGet, path: "/api/worktrees/commit-range?start=main", wantStatus: http.StatusBadRequest, wantChinese: true},
		{name: "invalid commit list ref", method: http.MethodGet, path: "/api/worktrees/commit-range/commits?ref=missing", wantStatus: http.StatusBadRequest},
		{name: "invalid range refs", method: http.MethodGet, path: "/api/worktrees/commit-range?start=main&end=missing", wantStatus: http.StatusBadRequest},
		{name: "unsupported commit list method", method: http.MethodPost, path: "/api/worktrees/commit-range/commits?ref=main", wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodGet},
		{name: "unsupported range method", method: http.MethodPost, path: "/api/worktrees/commit-range?start=main&end=feature", wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodGet},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(testCase.method, testCase.path, nil))
			if response.Code != testCase.wantStatus {
				t.Fatalf("%s %s returned %d, want %d: %s", testCase.method, testCase.path, response.Code, testCase.wantStatus, response.Body.String())
			}
			if testCase.wantAllow != "" && response.Header().Get("Allow") != testCase.wantAllow {
				t.Errorf("Allow = %q, want %q", response.Header().Get("Allow"), testCase.wantAllow)
			}
			if testCase.wantChinese {
				var body struct {
					Error string `json:"error"`
				}
				if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
					t.Fatalf("decode validation error: %v", err)
				}
				if body.Error == "" || !strings.Contains(body.Error, "请选择") {
					t.Errorf("validation error = %q, want a Chinese missing-ref message", body.Error)
				}
			}
		})
	}
}
