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
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zhyzx35607/branchdock/internal/commit_locations"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestCommitLocationsAPIResolvesRefsAndValidatesWorktree(t *testing.T) {
	fixture := newWebCommitLocationsFixture(t)
	repo, err := gitrepo.Open(fixture.mainPath)
	if err != nil {
		t.Fatalf("open repository: %v", err)
	}
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	for _, path := range []string{fixture.mainPath, fixture.linkedPath} {
		result := webCommitLocationsGet(t, server.Client(), server.URL, path, fixture.target)
		if result.Commit != fixture.target {
			t.Errorf("resolved commit = %q, want %q", result.Commit, fixture.target)
		}
		wantLocal := []commit_locations.Branch{
			{Name: "a-local", WorktreePaths: []string{fixture.linkedPath}},
			{Name: "feature/source", WorktreePaths: []string{}},
			{Name: "z-local", WorktreePaths: []string{fixture.zPath}},
		}
		if !reflect.DeepEqual(result.LocalBranches, wantLocal) {
			t.Errorf("local branches = %#v, want %#v", result.LocalBranches, wantLocal)
		}
		wantRemote := []commit_locations.Branch{
			{Name: "origin/source", WorktreePaths: []string{}},
			{Name: "zeta/source", WorktreePaths: []string{}},
		}
		if !reflect.DeepEqual(result.RemoteBranches, wantRemote) {
			t.Errorf("remote branches = %#v, want %#v", result.RemoteBranches, wantRemote)
		}
		if wantTags := []string{"a-annotated", "z-light"}; !reflect.DeepEqual(result.Tags, wantTags) {
			t.Errorf("tags = %#v, want %#v", result.Tags, wantTags)
		}
		for _, branch := range result.LocalBranches {
			if branch.Name == "main" {
				t.Errorf("cherry-pick-only main branch unexpectedly contains original commit: %+v", branch)
			}
		}
	}

	for _, hash := range []string{strings.ToUpper(fixture.target), fixture.target[:8]} {
		if result := webCommitLocationsGet(t, server.Client(), server.URL, fixture.mainPath, hash); result.Commit != fixture.target {
			t.Errorf("query %q resolved to %q, want %q", hash, result.Commit, fixture.target)
		}
	}

	dangling := webLocationsGit(t, fixture.mainPath, "commit-tree", webLocationsGit(t, fixture.mainPath, "rev-parse", "HEAD^{tree}"), "-m", "未引用提交")
	empty := webCommitLocationsGet(t, server.Client(), server.URL, fixture.mainPath, dangling)
	if empty.LocalBranches == nil || empty.RemoteBranches == nil || empty.Tags == nil || len(empty.LocalBranches)+len(empty.RemoteBranches)+len(empty.Tags) != 0 {
		t.Fatalf("unreferenced commit should return initialized empty arrays: %+v", empty)
	}

	outside := t.TempDir()
	subdirectory := filepath.Join(fixture.mainPath, ".git")
	for _, path := range []string{"", outside, subdirectory} {
		status, body, contentType := webCommitLocationsRequest(t, server.Client(), http.MethodGet, server.URL, url.Values{"path": {path}, "commit": {fixture.target}})
		if status != http.StatusBadRequest || !strings.Contains(contentType, "application/json") || !strings.Contains(body, `"error"`) {
			t.Errorf("invalid path %q returned status %d, content-type %q, body %q", path, status, contentType, body)
		}
	}
	for _, hash := range []string{"HEAD", "bad"} {
		status, body, contentType := webCommitLocationsRequest(t, server.Client(), http.MethodGet, server.URL, url.Values{"path": {fixture.mainPath}, "commit": {hash}})
		if status != http.StatusBadRequest || !strings.Contains(contentType, "application/json") || !strings.Contains(body, `"error"`) {
			t.Errorf("invalid hash %q returned status %d, content-type %q, body %q", hash, status, contentType, body)
		}
	}
	status, _, _ := webCommitLocationsRequest(t, server.Client(), http.MethodPost, server.URL, url.Values{"path": {fixture.mainPath}, "commit": {fixture.target}})
	if status != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d, want %d", status, http.StatusMethodNotAllowed)
	}
}

func TestCommitLocationsUIExplainsScopeAndEscapesResults(t *testing.T) {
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
		"id=\"commit-locations-section\"",
		"根据 Git 祖先关系",
		"cherry-pick",
		"本地缓存",
		"不联网或 fetch",
		"不切换分支、不修改仓库",
		"data-commit-locations-group=\"local\"",
		"data-commit-locations-group=\"remote\"",
		"data-commit-locations-group=\"tag\"",
		"没有本地分支包含此提交",
		"没有远端跟踪分支包含此提交",
		"没有标签包含此提交",
		"没有任何本地分支、远端跟踪分支或标签包含此提交",
		"button('提交去向', 'commit-locations'",
		"commitLocationsButton(hash)",
		"commitLocationsButton(preview.hash || candidate.hash)",
		"escapeHTML(branch.name)",
		"escapeHTML(worktreePath)",
		"escapeHTML(tag)",
		"escapeHTML(result.commit)",
		"commitLocationsMessage.textContent = error.message",
		"requestID !== commitLocationsRequestID",
	} {
		if !strings.Contains(string(page), expected) {
			t.Errorf("commit-locations page is missing %q", expected)
		}
	}
}

func TestReadOnlyWebAPIsDoNotRefreshWorktreeIndexes(t *testing.T) {
	fixture := newWebCommitLocationsFixture(t)
	for _, path := range []string{fixture.mainPath, fixture.linkedPath} {
		for name, contents := range map[string]string{
			"staged.txt":    "已暂存修改\n",
			"unstaged.txt":  "未暂存修改\n",
			"untracked.txt": "未跟踪文件\n",
		} {
			webLocationsWrite(t, filepath.Join(path, name), contents)
		}
		webLocationsGit(t, path, "add", "staged.txt")
		cleanPath := filepath.Join(path, "clean.txt")
		info, err := os.Stat(cleanPath)
		if err != nil {
			t.Fatal(err)
		}
		staleTime := info.ModTime().Add(-time.Hour)
		if err := os.Chtimes(cleanPath, staleTime, staleTime); err != nil {
			t.Fatal(err)
		}
	}
	repo, err := gitrepo.Open(fixture.mainPath)
	if err != nil {
		t.Fatalf("open repository: %v", err)
	}
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	server := httptest.NewServer(web.New(repo))
	t.Cleanup(server.Close)

	indexes := make(map[string]webIndexSnapshot)
	for _, path := range []string{fixture.mainPath, fixture.linkedPath} {
		indexPath := webLocationsGit(t, path, "rev-parse", "--git-path", "index")
		if !filepath.IsAbs(indexPath) {
			indexPath = filepath.Join(path, indexPath)
		}
		indexTime := time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(indexPath, indexTime, indexTime); err != nil {
			t.Fatal(err)
		}
		indexes[indexPath] = snapshotWebIndex(t, indexPath)
	}

	requests := []string{
		"/api/worktrees",
		"/api/stashes",
	}
	for _, path := range []string{fixture.mainPath, fixture.linkedPath} {
		query := url.Values{"path": {path}}
		requests = append(requests,
			"/api/stashes/preview?"+query.Encode(),
			"/api/worktrees/branches?"+query.Encode(),
			"/api/branches/merged?"+url.Values{"path": {path}, "target": {"main"}}.Encode(),
			"/api/worktrees/commit-locations?"+url.Values{"path": {path}, "commit": {fixture.target}}.Encode(),
			"/api/worktrees/pick/branches?"+query.Encode(),
			"/api/worktrees/pick/commits?"+url.Values{"path": {path}, "branch": {"z-local"}}.Encode(),
			"/api/worktrees/pick/status?"+query.Encode(),
			"/api/worktrees/recovery?"+query.Encode(),
			"/api/worktrees/recovery/preview?"+url.Values{"path": {path}, "hash": {fixture.target}}.Encode(),
		)
	}
	for _, route := range requests {
		response, err := server.Client().Get(server.URL + route)
		if err != nil {
			t.Fatalf("GET %s: %v", route, err)
		}
		body, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil {
			t.Fatalf("read %s: %v", route, readErr)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET %s returned %d: %s", route, response.StatusCode, body)
		}
		for path, before := range indexes {
			after := snapshotWebIndex(t, path)
			if !bytes.Equal(after.contents, before.contents) || !after.modTime.Equal(before.modTime) {
				t.Fatalf("GET %s changed index %q (mtime %s -> %s)", route, path, before.modTime, after.modTime)
			}
		}
	}
}

type webCommitLocationsFixture struct {
	mainPath   string
	linkedPath string
	zPath      string
	target     string
}

func newWebCommitLocationsFixture(t *testing.T) webCommitLocationsFixture {
	t.Helper()
	parent := t.TempDir()
	mainPath := filepath.Join(parent, "main worktree")
	webLocationsGit(t, parent, "init", "--quiet", "--initial-branch=main", mainPath)
	webLocationsGit(t, mainPath, "config", "user.name", "提交去向网页测试")
	webLocationsGit(t, mainPath, "config", "user.email", "branchdock-web-test@example.invalid")
	webLocationsGit(t, mainPath, "config", "commit.gpgsign", "false")
	webLocationsGit(t, mainPath, "config", "core.fsmonitor", "false")
	webLocationsGit(t, mainPath, "config", "core.untrackedCache", "false")
	webLocationsWrite(t, filepath.Join(mainPath, "clean.txt"), "已提交\n")
	webLocationsGit(t, mainPath, "add", ".")
	webLocationsGit(t, mainPath, "commit", "--quiet", "-m", "基础提交")
	webLocationsGit(t, mainPath, "switch", "--quiet", "-c", "feature/source")
	webLocationsWrite(t, filepath.Join(mainPath, "target.txt"), "目标提交\n")
	webLocationsGit(t, mainPath, "add", "target.txt")
	webLocationsGit(t, mainPath, "commit", "--quiet", "-m", "目标提交")
	target := webLocationsGit(t, mainPath, "rev-parse", "HEAD")
	webLocationsGit(t, mainPath, "branch", "a-local", target)
	webLocationsGit(t, mainPath, "branch", "z-local", target)
	webLocationsGit(t, mainPath, "switch", "--quiet", "z-local")
	webLocationsWrite(t, filepath.Join(mainPath, "descendant.txt"), "后续提交\n")
	webLocationsGit(t, mainPath, "add", "descendant.txt")
	webLocationsGit(t, mainPath, "commit", "--quiet", "-m", "后续提交")
	webLocationsGit(t, mainPath, "switch", "--quiet", "main")
	dir := filepath.Dir(parent)
	linkedPath := filepath.Join(dir, "网页关联工作区 with tabs\t and newlines\nend")
	zPath := filepath.Join(parent, "z linked worktree")
	webLocationsGit(t, mainPath, "worktree", "add", "--quiet", linkedPath, "a-local")
	webLocationsGit(t, mainPath, "worktree", "add", "--quiet", zPath, "z-local")
	webLocationsGit(t, mainPath, "cherry-pick", "--quiet", "-x", target)
	webLocationsGit(t, mainPath, "tag", "z-light", target)
	webLocationsGit(t, mainPath, "tag", "-a", "a-annotated", "z-local", "-m", "注释标签")
	webLocationsGit(t, mainPath, "update-ref", "refs/remotes/origin/source", "z-local")
	webLocationsGit(t, mainPath, "update-ref", "refs/remotes/zeta/source", target)
	webLocationsGit(t, mainPath, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/source")
	return webCommitLocationsFixture{mainPath: mainPath, linkedPath: linkedPath, zPath: zPath, target: target}
}

func webCommitLocationsGet(t *testing.T, client *http.Client, serverURL, path, commit string) commit_locations.Result {
	t.Helper()
	status, body, _ := webCommitLocationsRequest(t, client, http.MethodGet, serverURL, url.Values{"path": {path}, "commit": {commit}})
	if status != http.StatusOK {
		t.Fatalf("commit locations for %q returned %d: %s", commit, status, body)
	}
	var result commit_locations.Result
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatalf("decode commit locations %q: %v", body, err)
	}
	return result
}

func webCommitLocationsRequest(t *testing.T, client *http.Client, method, serverURL string, query url.Values) (int, string, string) {
	t.Helper()
	request, err := http.NewRequest(method, serverURL+"/api/worktrees/commit-locations?"+query.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body), response.Header.Get("Content-Type")
}

type webIndexSnapshot struct {
	contents []byte
	modTime  time.Time
}

func snapshotWebIndex(t *testing.T, path string) webIndexSnapshot {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return webIndexSnapshot{contents: contents, modTime: info.ModTime()}
}

func webLocationsGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func webLocationsWrite(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
