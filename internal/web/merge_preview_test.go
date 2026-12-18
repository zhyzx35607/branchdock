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

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/merge_preview"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestMergePreviewAPIReportsDirectionAndConflictSides(t *testing.T) {
	temp := t.TempDir()
	repoPath := filepath.Join(temp, "repo")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForMergePreviewWebTest(t, repoPath, "init", "-q", "--initial-branch=main")
	gitForMergePreviewWebTest(t, repoPath, "config", "user.name", "Branchdock Test")
	gitForMergePreviewWebTest(t, repoPath, "config", "user.email", "branchdock-test@example.invalid")
	writeMergePreviewWebTestFile(t, repoPath, "shared.txt", "common base\n")
	gitForMergePreviewWebTest(t, repoPath, "add", "shared.txt")
	gitForMergePreviewWebTest(t, repoPath, "commit", "-q", "-m", "base commit")

	gitForMergePreviewWebTest(t, repoPath, "switch", "-q", "-c", "source")
	writeMergePreviewWebTestFile(t, repoPath, "shared.txt", "source side\n")
	gitForMergePreviewWebTest(t, repoPath, "commit", "-qam", "source change")
	sourceOID := gitForMergePreviewWebTest(t, repoPath, "rev-parse", "refs/heads/source")
	gitForMergePreviewWebTest(t, repoPath, "switch", "-q", "main")
	writeMergePreviewWebTestFile(t, repoPath, "shared.txt", "target side\n")
	gitForMergePreviewWebTest(t, repoPath, "commit", "-qam", "target change")
	targetOID := gitForMergePreviewWebTest(t, repoPath, "rev-parse", "refs/heads/main")

	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		t.Fatalf("open temporary Git repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	query := url.Values{
		"path":   []string{repoPath},
		"source": []string{"source"},
		"target": []string{"main"},
	}
	response, err := http.Get(server.URL + "/api/worktrees/merge-preview?" + query.Encode())
	if err != nil {
		t.Fatalf("GET merge preview: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read merge-preview response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET merge preview returned %d: %s", response.StatusCode, body)
	}

	var result merge_preview.Result
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode merge-preview response %q: %v", body, err)
	}
	if result.SourceBranch != "source" || result.TargetBranch != "main" {
		t.Fatalf("merge direction = %q into %q, want source into main", result.SourceBranch, result.TargetBranch)
	}
	if result.SourceOID != sourceOID || result.TargetOID != targetOID {
		t.Fatalf("merge endpoint OIDs = %q and %q, want %q and %q", result.SourceOID, result.TargetOID, sourceOID, targetOID)
	}
	if result.Status != merge_preview.StatusConflict {
		t.Fatalf("merge-preview status = %q, want %q", result.Status, merge_preview.StatusConflict)
	}
	if len(result.Conflicts) != 1 {
		t.Fatalf("merge-preview conflicts = %+v, want one conflict", result.Conflicts)
	}
	conflict := result.Conflicts[0]
	if conflict.Path != "shared.txt" || conflict.Base != "common base\n" || conflict.Target != "target side\n" || conflict.Source != "source side\n" {
		t.Fatalf("conflict sides = %+v, want base/target/source contents in their named fields", conflict)
	}
}

func TestMergePreviewUIOffersBranchSelectorsAndExpandableConflictDetails(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	web.New(nil).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read page response: %v", err)
	}
	page := string(body)
	for _, expected := range []string{
		"<form id=\"merge-preview-form\">",
		"来源分支<select name=\"source\"",
		"目标分支<select name=\"target\"",
		"const sourceOption = document.createElement('option');",
		"const targetOption = document.createElement('option');",
		"sourceSelect.append(sourceOption)",
		"targetSelect.append(targetOption)",
		"mergeForm.addEventListener('submit'",
		"loadMergePreview(path, mergeForm)",
		"/api/worktrees/merge-preview?' + new URLSearchParams({path, source, target})",
		"renderMergePreview(result, resultEl)",
		"result.source_oid ?? result.SourceOID ?? result.sourceOID",
		"result.target_oid ?? result.TargetOID ?? result.targetOID",
		"来源提交：<code>' + escapeHTML(sourceOID)",
		"目标提交：<code>' + escapeHTML(targetOID)",
		"<details class=\"merge-conflict\"><summary>冲突文件 · ",
		"<h4>目标分支内容</h4>",
		"<h4>来源分支内容</h4>",
		"<h4>共同基线内容</h4>",
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("merge-preview page is missing %q", expected)
		}
	}
}

func gitForMergePreviewWebTest(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func writeMergePreviewWebTestFile(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
