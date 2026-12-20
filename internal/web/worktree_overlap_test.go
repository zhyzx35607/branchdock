package web_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestOverlappingWorktreesAPI(t *testing.T) {
	repoPath := newBranchDiffWebFixture(t)
	featurePath := filepath.Join(t.TempDir(), "feature-worktree")
	gitForBranchDiffWebTest(t, repoPath, "worktree", "add", "--quiet", featurePath, "feature")
	writeBranchDiffWebTestFile(t, repoPath, "base.txt", "main worktree change\n")
	writeBranchDiffWebTestFile(t, featurePath, "base.txt", "feature worktree change\n")
	gitForBranchDiffWebTest(t, featurePath, "add", "base.txt")

	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	response, err := http.Get(server.URL + "/api/worktrees/overlaps")
	if err != nil {
		t.Fatalf("GET worktree overlaps: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read worktree overlap response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET worktree overlaps returned %d: %s", response.StatusCode, body)
	}
	var overlaps []gitrepo.OverlappingWorktreeFile
	if err := json.Unmarshal(body, &overlaps); err != nil {
		t.Fatalf("decode worktree overlap response %q: %v", body, err)
	}
	for _, overlap := range overlaps {
		if overlap.Path != "base.txt" {
			continue
		}
		if len(overlap.Worktrees) != 2 {
			t.Fatalf("base.txt overlap worktrees = %+v, want both worktrees", overlap.Worktrees)
		}
		foundMainUnstaged, foundFeatureStaged := false, false
		for _, item := range overlap.Worktrees {
			if item.WorktreePath == repoPath && item.Unstaged {
				foundMainUnstaged = true
			}
			if item.WorktreePath == featurePath && item.Branch == "feature" && item.Staged {
				foundFeatureStaged = true
			}
		}
		if !foundMainUnstaged || !foundFeatureStaged {
			t.Fatalf("base.txt overlap did not preserve worktree areas: %+v", overlap.Worktrees)
		}
		return
	}
	t.Fatalf("overlap response omitted shared changed path base.txt: %+v", overlaps)
}

func TestWorktreeFileDiffAPIUsesRequestedWorktreeAndArea(t *testing.T) {
	repoPath := newBranchDiffWebFixture(t)
	writeBranchDiffWebTestFile(t, repoPath, "base.txt", "staged content\n")
	gitForBranchDiffWebTest(t, repoPath, "add", "base.txt")
	writeBranchDiffWebTestFile(t, repoPath, "base.txt", "unstaged content\n")
	writeBranchDiffWebTestFile(t, repoPath, "untracked.txt", "untracked content\n")

	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	for _, test := range []struct {
		area string
		file string
		want string
	}{
		{area: "staged", file: "base.txt", want: "+staged content"},
		{area: "unstaged", file: "base.txt", want: "+unstaged content"},
		{area: "untracked", file: "untracked.txt", want: "+untracked content"},
	} {
		t.Run(test.area, func(t *testing.T) {
			query := url.Values{"path": {repoPath}, "file": {test.file}, "area": {test.area}}
			response, err := http.Get(server.URL + "/api/worktrees/file-diff?" + query.Encode())
			if err != nil {
				t.Fatalf("GET worktree file diff: %v", err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatalf("read worktree file diff response: %v", err)
			}
			if response.StatusCode != http.StatusOK {
				t.Fatalf("GET worktree file diff returned %d: %s", response.StatusCode, body)
			}
			var result gitrepo.WorktreeFileDiff
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("decode worktree file diff response %q: %v", body, err)
			}
			if result.Area != test.area || !strings.Contains(result.Diff, test.want) {
				t.Fatalf("file diff = %+v, want area %q and content %q", result, test.area, test.want)
			}
		})
	}

	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/worktrees/file-diff", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("POST worktree file diff: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST worktree file diff returned %d, want %d", response.StatusCode, http.StatusMethodNotAllowed)
	}
}

func TestWorktreeOverlapPanelExplainsItsScope(t *testing.T) {
	response := httptest.NewRecorder()
	web.New(nil).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}

	page := response.Body.String()
	for _, expected := range []string{
		"/api/worktrees/overlaps",
		"/api/worktrees/file-diff?",
		"未提交改动路径重叠",
		"不代表 Git 合并冲突预测",
		"查看实际差异",
		"data-overlap-file-index",
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("worktree overlap UI is missing %q", expected)
		}
	}
}

func TestWorktreeOverlapsAPIRejectsNonGet(t *testing.T) {
	response := httptest.NewRecorder()
	web.New(nil).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/worktrees/overlaps", nil))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/worktrees/overlaps returned %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
	if got := response.Header().Get("Allow"); got != http.MethodGet {
		t.Errorf("Allow header = %q, want %q", got, http.MethodGet)
	}
}

func TestWorktreeFileDiffAPIRequiresQueryParameters(t *testing.T) {
	response := httptest.NewRecorder()
	web.New(nil).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/worktrees/file-diff", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/worktrees/file-diff returned %d, want %d", response.Code, http.StatusBadRequest)
	}
}
