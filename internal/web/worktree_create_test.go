package web_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestWorkbenchCreatesWorktrees(t *testing.T) {
	for _, test := range []struct {
		name      string
		branch    string
		newBranch bool
	}{
		{name: "new branch from selected base", branch: "workbench/new", newBranch: true},
		{name: "existing branch", branch: "feature"},
	} {
		t.Run(test.name, func(t *testing.T) {
			repoPath := newBranchDiffWebFixture(t)
			repo, err := gitrepo.Open(repoPath)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(web.New(repo))
			t.Cleanup(server.Close)
			worktreePath := filepath.Join(t.TempDir(), "selected worktree")
			payload, err := json.Marshal(map[string]any{
				"branch":     test.branch,
				"base":       "feature",
				"path":       worktreePath,
				"new_branch": test.newBranch,
			})
			if err != nil {
				t.Fatal(err)
			}
			response, err := http.Post(server.URL+"/api/worktrees", "application/json", bytes.NewReader(payload))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var result struct {
				Path   string `json:"path"`
				Branch string `json:"branch"`
				Error  string `json:"error"`
			}
			if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusCreated || result.Path != worktreePath || result.Branch != test.branch {
				t.Fatalf("create returned HTTP %d and %+v, want %s at %s", response.StatusCode, result, test.branch, worktreePath)
			}
			if got := gitForBranchDiffWebTest(t, worktreePath, "branch", "--show-current"); got != test.branch {
				t.Errorf("created branch = %q, want %q", got, test.branch)
			}
			wantCommit := gitForBranchDiffWebTest(t, repoPath, "rev-parse", "feature")
			if got := gitForBranchDiffWebTest(t, worktreePath, "rev-parse", "HEAD"); got != wantCommit {
				t.Errorf("created HEAD = %q, want selected base %q", got, wantCommit)
			}
			if got := gitForBranchDiffWebTest(t, repoPath, "branch", "--show-current"); got != "main" {
				t.Errorf("original branch changed to %q", got)
			}
			listResponse, err := http.Get(server.URL + "/api/worktrees")
			if err != nil {
				t.Fatal(err)
			}
			defer listResponse.Body.Close()
			var worktrees []gitrepo.Worktree
			if err := json.NewDecoder(listResponse.Body).Decode(&worktrees); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, worktree := range worktrees {
				if worktree.Path == worktreePath && worktree.Branch == test.branch {
					found = true
				}
			}
			if listResponse.StatusCode != http.StatusOK || !found {
				t.Fatalf("workbench list returned HTTP %d and %+v, missing new worktree", listResponse.StatusCode, worktrees)
			}
			statusResponse, err := http.Get(server.URL + "/api/worktrees/status?" + url.Values{"path": {worktreePath}}.Encode())
			if err != nil {
				t.Fatal(err)
			}
			defer statusResponse.Body.Close()
			if statusResponse.StatusCode != http.StatusOK {
				t.Errorf("new worktree status returned HTTP %d", statusResponse.StatusCode)
			}
		})
	}
}
