package web_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_rename"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestBranchRenameAPIUpdatesSelectedWorktreeAndRejectsExistingName(t *testing.T) {
	temp := t.TempDir()
	repoPath := filepath.Join(temp, "repo")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForBranchRenameTest(t, repoPath, "init", "-q", "-b", "main")
	gitForBranchRenameTest(t, repoPath, "config", "user.name", "Branchdock Test")
	gitForBranchRenameTest(t, repoPath, "config", "user.email", "branchdock-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repoPath, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitForBranchRenameTest(t, repoPath, "add", "base.txt")
	gitForBranchRenameTest(t, repoPath, "commit", "-q", "-m", "base commit")
	gitForBranchRenameTest(t, repoPath, "branch", "already-there")

	selectedPath := filepath.Join(temp, "selected-worktree")
	gitForBranchRenameTest(t, repoPath, "worktree", "add", "-q", "-b", "feature/old", selectedPath, "main")

	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	status, body := postBranchRenameTest(t, server.URL, selectedPath, "feature/new")
	if status != http.StatusOK {
		t.Fatalf("POST branch rename returned %d: %s", status, body)
	}
	var result branch_rename.Result
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode branch-rename response %q: %v", body, err)
	}
	if result.OldBranch != "feature/old" || result.NewBranch != "feature/new" {
		t.Fatalf("branch-rename response = %+v", result)
	}
	if got := gitForBranchRenameTest(t, selectedPath, "branch", "--show-current"); got != "feature/new" {
		t.Fatalf("selected worktree branch = %q, want feature/new", got)
	}
	if got := gitForBranchRenameTest(t, repoPath, "branch", "--show-current"); got != "main" {
		t.Fatalf("other worktree branch changed to %q", got)
	}
	if branchExistsForRenameTest(t, repoPath, "feature/old") || !branchExistsForRenameTest(t, repoPath, "feature/new") {
		t.Fatal("local branch refs do not match the successful rename")
	}

	response, err := http.Get(server.URL + "/api/worktrees")
	if err != nil {
		t.Fatalf("GET worktrees after branch rename: %v", err)
	}
	worktreeBody, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatalf("read refreshed worktrees response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET worktrees returned %d: %s", response.StatusCode, worktreeBody)
	}
	var worktrees []gitrepo.Worktree
	if err := json.Unmarshal(worktreeBody, &worktrees); err != nil {
		t.Fatalf("decode refreshed worktrees response %q: %v", worktreeBody, err)
	}
	var refreshed *gitrepo.Worktree
	for i := range worktrees {
		if worktrees[i].Path == selectedPath {
			refreshed = &worktrees[i]
			break
		}
	}
	if refreshed == nil || refreshed.Branch != "feature/new" {
		t.Fatalf("refreshed worktree branch = %+v, want selected path on feature/new", refreshed)
	}

	status, body = postBranchRenameTest(t, server.URL, selectedPath, "already-there")
	if status != http.StatusBadRequest {
		t.Fatalf("POST rename to existing branch returned %d, want %d: %s", status, http.StatusBadRequest, body)
	}
	if got := gitForBranchRenameTest(t, selectedPath, "branch", "--show-current"); got != "feature/new" {
		t.Fatalf("selected worktree branch changed after rejected rename: %q", got)
	}
	if !branchExistsForRenameTest(t, repoPath, "feature/new") || !branchExistsForRenameTest(t, repoPath, "already-there") {
		t.Fatal("branch refs changed after rejecting a rename to an existing name")
	}
}

func postBranchRenameTest(t *testing.T, serverURL, path, newBranch string) (int, []byte) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"path": path, "new_branch": newBranch})
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Post(serverURL+"/api/worktrees/rename", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST branch rename: %v", err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read branch-rename response: %v", err)
	}
	return response.StatusCode, responseBody
}

func gitForBranchRenameTest(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(bytes.TrimSpace(output))
}

func branchExistsForRenameTest(t *testing.T, repo, branch string) bool {
	t.Helper()
	command := exec.Command("git", "-C", repo, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if err := command.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return false
		}
		t.Fatalf("check branch %q: %v", branch, err)
	}
	return true
}
