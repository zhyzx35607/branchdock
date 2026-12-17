package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeCreateEndpointCreatesNewBranchFromBase(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	gitForUIBranchDiffTest(t, repoPath, "switch", "--quiet", "feature")
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	httpServer := httptest.NewServer(server.handler())
	t.Cleanup(httpServer.Close)

	worktreePath := filepath.Join(t.TempDir(), "new worktree")
	response := postWorktreeCreateRequest(t, httpServer.URL, map[string]any{
		"branch":     "ui/api-created",
		"base":       "main",
		"path":       worktreePath,
		"new_branch": true,
	})
	defer response.Body.Close()

	var body struct {
		Path  string `json:"path"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode create worktree response: %v", err)
	}
	if response.StatusCode != http.StatusCreated || body.Path != worktreePath {
		t.Fatalf("POST create worktree returned status %d, path %q, error %q; want %d and %q", response.StatusCode, body.Path, body.Error, http.StatusCreated, worktreePath)
	}
	if got := gitForUIBranchDiffTest(t, worktreePath, "symbolic-ref", "--short", "HEAD"); got != "ui/api-created" {
		t.Errorf("created worktree branch = %q, want %q", got, "ui/api-created")
	}
	wantCommit := gitForUIBranchDiffTest(t, repoPath, "rev-parse", "main")
	if got := gitForUIBranchDiffTest(t, worktreePath, "rev-parse", "HEAD"); got != wantCommit {
		t.Errorf("created worktree HEAD = %q, want base commit %q", got, wantCommit)
	}
}

func TestWorktreeCreateEndpointReturnsClearConflictErrors(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	tests := []struct {
		name           string
		request        func(*testing.T, string) map[string]any
		wantErrorParts []string
	}{
		{
			name: "branch already exists",
			request: func(test *testing.T, repoPath string) map[string]any {
				return map[string]any{
					"branch":     "feature",
					"base":       "main",
					"path":       filepath.Join(test.TempDir(), "branch-conflict"),
					"new_branch": true,
				}
			},
			wantErrorParts: []string{"feature", "已存在"},
		},
		{
			name: "branch already checked out",
			request: func(test *testing.T, repoPath string) map[string]any {
				return map[string]any{
					"branch": "main",
					"path":   filepath.Join(test.TempDir(), "checked-out-conflict"),
				}
			},
			wantErrorParts: []string{"main", "工作区", "检出"},
		},
		{
			name: "path already exists",
			request: func(test *testing.T, repoPath string) map[string]any {
				path := filepath.Join(test.TempDir(), "existing-path")
				if err := os.Mkdir(path, 0o755); err != nil {
					test.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "keep.txt"), []byte("keep\n"), 0o644); err != nil {
					test.Fatal(err)
				}
				return map[string]any{
					"branch":     "ui/api-path-conflict",
					"base":       "main",
					"path":       path,
					"new_branch": true,
				}
			},
			wantErrorParts: []string{"工作区目录已存在", "未覆盖"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repoPath := newUIBranchDiffFixture(t)
			server, err := New(repoPath)
			if err != nil {
				t.Fatalf("create webui server: %v", err)
			}
			httpServer := httptest.NewServer(server.handler())
			t.Cleanup(httpServer.Close)

			requestBody := test.request(t, repoPath)
			response := postWorktreeCreateRequest(t, httpServer.URL, requestBody)
			defer response.Body.Close()
			var body struct {
				Error string `json:"error"`
			}
			if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
				t.Fatalf("decode create worktree error response: %v", err)
			}
			if response.StatusCode != http.StatusBadRequest {
				t.Fatalf("POST create worktree returned status %d and error %q, want %d", response.StatusCode, body.Error, http.StatusBadRequest)
			}
			for _, part := range test.wantErrorParts {
				if !strings.Contains(body.Error, part) {
					t.Errorf("POST create worktree error %q does not explain conflict with %q", body.Error, part)
				}
			}
		})
	}
}

func postWorktreeCreateRequest(t *testing.T, serverURL string, body any) *http.Response {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode create worktree request: %v", err)
	}
	response, err := http.Post(serverURL+"/api/worktrees", "application/json", strings.NewReader(string(encoded)))
	if err != nil {
		t.Fatalf("POST create worktree: %v", err)
	}
	return response
}
