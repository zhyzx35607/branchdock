package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitPatchHandlers(t *testing.T) {
	repoPath := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repoPath, 0o755); err != nil {
		t.Fatal(err)
	}
	gitForCommitPatchUITest(t, repoPath, "init", "--quiet", "--initial-branch=main")
	gitForCommitPatchUITest(t, repoPath, "config", "user.name", "Commit Patch UI Test")
	gitForCommitPatchUITest(t, repoPath, "config", "user.email", "commit-patch-ui-test@example.invalid")
	if err := os.WriteFile(filepath.Join(repoPath, "详情 文件.txt"), []byte("提交内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitForCommitPatchUITest(t, repoPath, "add", "详情 文件.txt")
	gitForCommitPatchUITest(t, repoPath, "commit", "--quiet", "-m", "提交详情测试", "-m", "第一段说明", "-m", "第二段说明")
	hash := strings.TrimSpace(gitForCommitPatchUITest(t, repoPath, "rev-parse", "HEAD"))

	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()

	detailURL := "/api/worktrees/commit?" + url.Values{"hash": {hash}}.Encode()
	detailResponse := httptest.NewRecorder()
	handler.ServeHTTP(detailResponse, httptest.NewRequest(http.MethodGet, detailURL, nil))
	if detailResponse.Code != http.StatusOK {
		t.Fatalf("GET commit detail returned %d: %s", detailResponse.Code, detailResponse.Body.String())
	}
	var detail struct {
		Hash    string `json:"hash"`
		Subject string `json:"subject"`
		Message string `json:"message"`
		Files   []struct {
			Path    string `json:"path"`
			OldPath string `json:"old_path"`
			Status  string `json:"status"`
		} `json:"files"`
	}
	if err := json.NewDecoder(detailResponse.Body).Decode(&detail); err != nil {
		t.Fatalf("decode commit detail: %v", err)
	}
	if detail.Hash != hash || detail.Subject != "提交详情测试" || detail.Message != "第一段说明\n\n第二段说明\n" {
		t.Errorf("commit detail metadata = hash %q, subject %q, message %q", detail.Hash, detail.Subject, detail.Message)
	}
	if len(detail.Files) != 1 || detail.Files[0].Path != "详情 文件.txt" || detail.Files[0].Status != "A" {
		t.Errorf("commit detail files = %+v, want the added Unicode path", detail.Files)
	}

	patchURL := "/api/worktrees/commit/patch?" + url.Values{"commit": {hash}}.Encode()
	patchResponse := httptest.NewRecorder()
	handler.ServeHTTP(patchResponse, httptest.NewRequest(http.MethodGet, patchURL, nil))
	if patchResponse.Code != http.StatusOK {
		t.Fatalf("GET commit patch returned %d: %s", patchResponse.Code, patchResponse.Body.String())
	}
	if got, want := patchResponse.Header().Get("Content-Type"), "text/plain; charset=utf-8"; got != want {
		t.Errorf("patch content type = %q, want %q", got, want)
	}
	if got, want := patchResponse.Header().Get("Content-Disposition"), `attachment; filename="commit-`+hash+`.patch"`; got != want {
		t.Errorf("patch content disposition = %q, want %q", got, want)
	}
	if got := patchResponse.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("patch cache-control = %q, want no-store", got)
	}
	if got := patchResponse.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("patch content type options = %q, want nosniff", got)
	}
	patch := patchResponse.Body.String()
	for _, expected := range []string{"From " + hash + " ", "Subject: [PATCH]", "diff --git ", "+提交内容"} {
		if !strings.Contains(patch, expected) {
			t.Errorf("downloaded patch is missing %q", expected)
		}
	}
}

func TestCommitPatchHandlersReturnChineseErrorsAndRequireGet(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()
	endpoints := []string{"/api/worktrees/commit", "/api/worktrees/commit/patch"}
	for _, endpoint := range endpoints {
		t.Run(strings.TrimPrefix(endpoint, "/api/worktrees/")+" errors", func(t *testing.T) {
			for _, test := range []struct {
				name        string
				query       string
				wantMessage string
			}{
				{name: "missing hash", wantMessage: "请提供提交哈希（hash 或 commit 参数）"},
				{name: "invalid hash", query: "?hash=not-a-commit", wantMessage: "提交不存在或无法读取，请确认提交哈希属于当前仓库。"},
			} {
				t.Run(test.name, func(t *testing.T) {
					response := httptest.NewRecorder()
					handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, endpoint+test.query, nil))
					if response.Code != http.StatusBadRequest {
						t.Fatalf("GET %s status = %d, want %d", endpoint, response.Code, http.StatusBadRequest)
					}
					var body struct {
						Error string `json:"error"`
					}
					if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
						t.Fatalf("decode error response: %v", err)
					}
					if body.Error != test.wantMessage {
						t.Errorf("error = %q, want %q", body.Error, test.wantMessage)
					}
				})
			}
		})

		t.Run(strings.TrimPrefix(endpoint, "/api/worktrees/")+" method", func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, endpoint, nil))
			if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodGet {
				t.Errorf("POST %s returned status %d and Allow %q, want 405 and GET", endpoint, response.Code, response.Header().Get("Allow"))
			}
		})
	}
}

func TestCommitDetailPageWiresSelectedCommitAndPatchDownload(t *testing.T) {
	response := httptest.NewRecorder()
	(&Server{}).handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	page := response.Body.String()
	for _, expected := range []string{
		`id="commit-detail"`,
		`正在读取所选提交 ${hash} 的详情…`,
		`fetch('/api/worktrees/commit?' + query)`,
		`变更文件（${files.length}）`,
		`commitFileStatusLabel(file.status)`,
		`新增`,
		`修改`,
		`删除`,
		`download.href = '/api/worktrees/commit/patch?' + query`,
		`下载 Git format-patch`,
		`if (request !== commitDetailRequest) return;`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("commit detail page is missing %q", expected)
		}
	}
}

func gitForCommitPatchUITest(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}
