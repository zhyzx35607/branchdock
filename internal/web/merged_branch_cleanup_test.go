package web_test

import (
	"bytes"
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

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/merged_branch_cleanup"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestMergedBranchCleanupAPIListsDeletesAndRefreshes(t *testing.T) {
	temp := t.TempDir()
	repoPath := filepath.Join(temp, "repo")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForMergedCleanupTest(t, repoPath, "init", "-q", "--initial-branch=main")
	gitForMergedCleanupTest(t, repoPath, "config", "user.name", "Branchdock Test")
	gitForMergedCleanupTest(t, repoPath, "config", "user.email", "branchdock-test@example.invalid")
	writeForMergedCleanupTest(t, repoPath, "base.txt", "base\n")
	gitForMergedCleanupTest(t, repoPath, "add", "base.txt")
	gitForMergedCleanupTest(t, repoPath, "commit", "-q", "-m", "base commit")

	gitForMergedCleanupTest(t, repoPath, "switch", "-q", "-c", "feature")
	writeForMergedCleanupTest(t, repoPath, "feature.txt", "feature work\n")
	gitForMergedCleanupTest(t, repoPath, "add", "feature.txt")
	gitForMergedCleanupTest(t, repoPath, "commit", "-q", "-m", "feature commit")
	featureCommit := gitForMergedCleanupTest(t, repoPath, "rev-parse", "HEAD")
	gitForMergedCleanupTest(t, repoPath, "switch", "-q", "main")
	gitForMergedCleanupTest(t, repoPath, "merge", "-q", "--no-ff", "--no-edit", "feature")

	checkedOutPath := filepath.Join(temp, "checked-out-worktree")
	gitForMergedCleanupTest(t, repoPath, "worktree", "add", "-q", "-b", "checked-out", checkedOutPath, "main")
	writeForMergedCleanupTest(t, checkedOutPath, "local.txt", "uncommitted work\n")

	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	getBranches := func() []merged_branch_cleanup.Branch {
		t.Helper()
		query := url.Values{
			"path":   []string{repoPath},
			"target": []string{"main"},
		}
		response, err := http.Get(server.URL + "/api/branches/merged?" + query.Encode())
		if err != nil {
			t.Fatalf("GET merged branches: %v", err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatalf("read merged-branches response: %v", err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET merged branches returned %d: %s", response.StatusCode, body)
		}
		var branches []merged_branch_cleanup.Branch
		if err := json.Unmarshal(body, &branches); err != nil {
			t.Fatalf("decode merged-branches response %q: %v", body, err)
		}
		return branches
	}

	branches := getBranches()
	feature := findMergedCleanupBranch(t, branches, "feature")
	if feature.LastCommit != featureCommit || feature.LastMessage != "feature commit" || feature.CommitTime == "" {
		t.Fatalf("merged feature branch is missing commit metadata: %+v", feature)
	}
	if !feature.CanDelete {
		t.Fatalf("merged feature branch should be deletable: %+v", feature)
	}
	target := findMergedCleanupBranch(t, branches, "main")
	if !target.Current || target.CanDelete {
		t.Fatalf("current target branch should be reported but protected from deletion: %+v", target)
	}
	checkedOut := findMergedCleanupBranch(t, branches, "checked-out")
	if !checkedOut.CheckedOut || !checkedOut.WorkingTreeDirty || checkedOut.CanDelete {
		t.Fatalf("dirty branch checked out in another worktree should not be deletable: %+v", checkedOut)
	}

	requestBody, err := json.Marshal(map[string]any{
		"path":               repoPath,
		"target":             "main",
		"branches":           []string{"feature"},
		"skip_current":       true,
		"skip_protected":     true,
		"protected_branches": []string{"main"},
	})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/branches/merged", bytes.NewReader(requestBody))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("POST merged-branch deletion: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read branch-deletion response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("POST merged-branch deletion returned %d: %s", response.StatusCode, body)
	}
	var result merged_branch_cleanup.DeleteResult
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode branch-deletion response %q: %v", body, err)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "feature" || len(result.Skipped) != 0 {
		t.Fatalf("explicitly selected merged branch was not deleted cleanly: %+v", result)
	}

	refreshed := getBranches()
	for _, branch := range refreshed {
		if branch.Name == "feature" {
			t.Fatalf("deleted branch remains in refreshed list: %+v", branch)
		}
	}
}

func TestMergedBranchCleanupUIOffersSelectionAndRefresh(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	web.New(nil).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	if contentType := response.Header().Get("Content-Type"); contentType != "text/html; charset=utf-8" {
		t.Fatalf("GET / content type = %q, want HTML", contentType)
	}
	page := response.Body.String()
	for _, expected := range []string{
		`id="merged-cleanup-section"`,
		`id="merged-target"`,
		`id="refresh-merged-branches"`,
		`id="preview-selected-branches"`,
		`id="select-deletable-branches"`,
		`id="clear-branch-selection"`,
		`id="skip-current-branch"`,
		`id="skip-protected-branches"`,
		`id="merged-branches" aria-live="polite"`,
		`id="merged-preview-stage" class="merged-preview-stage" hidden`,
		`id="merged-branch-preview" aria-live="polite"`,
		`id="close-merged-preview"`,
		`id="merged-cleanup-message" class="message" role="status"`,
		`if (branch.default) badges.push('<span class="merged-badge warn">默认分支</span>')`,
		`function previewSelectedMergedBranches()`,
		`previewSelectedBranchesButton.addEventListener('click', previewSelectedMergedBranches)`,
		`data-merged-preview-delete-index="' + index + '"`,
		`/api/worktrees/branches?' + new URLSearchParams({path})`,
		`/api/branches/merged?' + params`,
		`api('/api/branches/merged', {`,
		`window.confirm('确认删除已合并的本地分支“' + branchName + '”吗？`,
		`branches: [branchName]`,
		`button.dataset.mergedPreviewDeleteIndex`,
		`await refreshMergedBranches()`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("merged-branch cleanup page is missing %q", expected)
		}
	}
	previewStart := strings.Index(page, "function previewSelectedMergedBranches() {")
	previewEnd := strings.Index(page, "async function loadMergedCleanup(path) {")
	if previewStart < 0 || previewEnd <= previewStart {
		t.Fatal("could not isolate the merged-branch preview flow")
	}
	previewFlow := page[previewStart:previewEnd]
	if strings.Contains(previewFlow, "api(") || strings.Contains(previewFlow, "/api/branches/merged") || strings.Contains(previewFlow, "fetch(") {
		t.Errorf("merged-branch preview must be read-only and must not call the deletion API: %s", previewFlow)
	}
	deleteStart := strings.Index(page, "async function deleteMergedBranch(branchName) {")
	if deleteStart < 0 {
		t.Fatal("could not find the individual merged-branch deletion flow")
	}
	deleteEnd := strings.Index(page[deleteStart:], "refreshMergedButton.addEventListener('click'")
	if deleteEnd < 0 {
		t.Fatal("could not isolate the individual merged-branch deletion flow")
	}
	deleteFlow := page[deleteStart : deleteStart+deleteEnd]
	if !strings.Contains(deleteFlow, "window.confirm('确认删除已合并的本地分支“' + branchName + '”吗？") || !strings.Contains(deleteFlow, "branches: [branchName]") || !strings.Contains(deleteFlow, "method: 'POST'") {
		t.Errorf("merged-branch deletion must confirm and POST exactly one branch: %s", deleteFlow)
	}
}

func findMergedCleanupBranch(t *testing.T, branches []merged_branch_cleanup.Branch, name string) merged_branch_cleanup.Branch {
	t.Helper()
	for _, branch := range branches {
		if branch.Name == name {
			return branch
		}
	}
	t.Fatalf("branch %q missing from response: %+v", name, branches)
	return merged_branch_cleanup.Branch{}
}

func gitForMergedCleanupTest(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(bytes.TrimSpace(output))
}

func writeForMergedCleanupTest(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
