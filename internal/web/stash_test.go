package web_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/stash_shelf"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestStashPreviewAPIIncludesRepositoryAndWorktreeState(t *testing.T) {
	fixture := newWebCommitLocationsFixture(t)
	webLocationsWrite(t, fixture.linkedPath+"/current.txt", "当前未跟踪改动\n")
	repo, err := gitrepo.Open(fixture.mainPath)
	if err != nil {
		t.Fatalf("open repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	requestURL := server.URL + "/api/stashes/preview?" + url.Values{"path": {fixture.linkedPath}}.Encode()
	response, err := server.Client().Get(requestURL)
	if err != nil {
		t.Fatalf("get stash preview: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("stash preview returned %d: %s", response.StatusCode, body)
	}
	var result struct {
		stash_shelf.WorktreePreview
		Repository string `json:"repository"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode stash preview: %v", err)
	}
	if result.Repository != repo.Root() {
		t.Errorf("repository = %q, want %q", result.Repository, repo.Root())
	}
	if result.Path != fixture.linkedPath || result.Branch != "a-local" {
		t.Errorf("worktree preview = path %q, branch %q; want %q, %q", result.Path, result.Branch, fixture.linkedPath, "a-local")
	}
	if len(result.Files) != 1 || result.Files[0].Path != "current.txt" || !result.Files[0].Untracked {
		t.Errorf("current worktree state = %#v, want current.txt as untracked", result.Files)
	}
}

func TestStashApplyAPIUsesConfirmedOIDWhenRefShifts(t *testing.T) {
	fixture := newWebCommitLocationsFixture(t)
	webLocationsWrite(t, filepath.Join(fixture.mainPath, "clean.txt"), "confirmed stash content\n")
	selected, err := stash_shelf.Save(fixture.mainPath, "selected stash", false)
	if err != nil {
		t.Fatalf("save selected stash: %v", err)
	}
	selectedRef := selected.Ref
	webLocationsWrite(t, filepath.Join(fixture.mainPath, "clean.txt"), "newer stash content\n")
	if _, err := stash_shelf.Save(fixture.mainPath, "newer stash", false); err != nil {
		t.Fatalf("save newer stash: %v", err)
	}

	repo, err := gitrepo.Open(fixture.mainPath)
	if err != nil {
		t.Fatalf("open repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	body, err := json.Marshal(map[string]string{"ref": selectedRef, "oid": selected.OID, "path": fixture.linkedPath})
	if err != nil {
		t.Fatalf("encode apply request: %v", err)
	}
	response, err := server.Client().Post(server.URL+"/api/stashes/apply", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("apply selected stash: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(response.Body)
		t.Fatalf("stash apply returned %d: %s", response.StatusCode, responseBody)
	}
	var result stash_shelf.ApplyResult
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode apply response: %v", err)
	}
	if !result.Applied || result.Conflict {
		t.Fatalf("apply result = %+v, want applied without conflict", result)
	}
	contents, err := os.ReadFile(filepath.Join(fixture.linkedPath, "clean.txt"))
	if err != nil {
		t.Fatalf("read applied file: %v", err)
	}
	if string(contents) != "confirmed stash content\n" {
		t.Errorf("applied content = %q, want content from confirmed OID", contents)
	}
}

func TestStashApplyAPIConflictKeepsOIDIdentifiedStash(t *testing.T) {
	fixture := newWebCommitLocationsFixture(t)
	webLocationsWrite(t, filepath.Join(fixture.mainPath, "clean.txt"), "stash content\n")
	selected, err := stash_shelf.Save(fixture.mainPath, "conflicting stash", false)
	if err != nil {
		t.Fatalf("save selected stash: %v", err)
	}
	webLocationsWrite(t, filepath.Join(fixture.linkedPath, "clean.txt"), "target content\n")
	webLocationsGit(t, fixture.linkedPath, "add", "clean.txt")
	webLocationsGit(t, fixture.linkedPath, "commit", "--quiet", "-m", "目标工作区改动")

	repo, err := gitrepo.Open(fixture.mainPath)
	if err != nil {
		t.Fatalf("open repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	body, err := json.Marshal(map[string]string{"ref": selected.Ref, "oid": selected.OID, "path": fixture.linkedPath})
	if err != nil {
		t.Fatalf("encode apply request: %v", err)
	}
	response, err := server.Client().Post(server.URL+"/api/stashes/apply", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("apply selected stash: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusConflict {
		responseBody, _ := io.ReadAll(response.Body)
		t.Fatalf("stash apply returned %d, want conflict: %s", response.StatusCode, responseBody)
	}
	var result stash_shelf.ApplyResult
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode conflict response: %v", err)
	}
	if !result.Conflict || result.Applied || len(result.ConflictFiles) == 0 {
		t.Fatalf("conflict result = %+v, want conflict files and no successful apply", result)
	}
	entries, err := stash_shelf.List(fixture.mainPath)
	if err != nil {
		t.Fatalf("list stashes after conflict: %v", err)
	}
	if len(entries) != 1 || entries[0].OID != selected.OID {
		t.Errorf("stashes after conflict = %+v, want selected OID %q retained", entries, selected.OID)
	}
}

func TestStashApplyConfirmationShowsFreshContextBeforeApply(t *testing.T) {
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
	content := string(page)
	confirmation := strings.Index(content, "async function confirmStashApply()")
	if confirmation < 0 {
		t.Fatal("page is missing stash apply confirmation flow")
	}
	confirmFlow := content[confirmation:]
	for _, expected := range []string{
		"api('/api/stashes/preview?'",
		"api('/api/stashes')",
		"const changed = stashPreviewSnapshot(preview) !== pending.snapshot",
		"escapeHTML(preview && preview.repository || '正在读取…')",
		"escapeHTML(pending.path)",
		"当前改动预览（已刷新）",
		"api('/api/stashes/apply'",
		"oid:current.oid",
		"原暂存仍保留",
	} {
		if !strings.Contains(confirmFlow, expected) && !strings.Contains(content, expected) {
			t.Errorf("stash confirmation UI is missing %q", expected)
		}
	}
	previewRefresh := strings.Index(confirmFlow, "api('/api/stashes/preview?'")
	changedCheck := strings.Index(confirmFlow, "const changed = stashPreviewSnapshot(preview) !== pending.snapshot")
	apply := strings.Index(confirmFlow, "api('/api/stashes/apply'")
	if previewRefresh < 0 || changedCheck <= previewRefresh || apply <= changedCheck {
		t.Errorf("stash apply must refresh and compare worktree state before POST (positions: refresh %d, compare %d, apply %d)", previewRefresh, changedCheck, apply)
	}
}
