package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestCommitRecoveryUIOffersPreviewAndExplicitRecovery(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	web.New(nil).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	if contentType := response.Header().Get("Content-Type"); contentType != "text/html; charset=utf-8" {
		t.Fatalf("GET / content type = %q, want HTML", contentType)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read page response: %v", err)
	}
	page := string(body)
	for _, expected := range []string{
		"button('找回提交', 'recovery'",
		"/api/worktrees/recovery?",
		"/api/worktrees/recovery/preview?",
		"/api/worktrees/recovery/recover",
		"/api/worktrees/branches?' + new URLSearchParams({path})",
		"本地分支“' + branch + '”已存在，未覆盖；请换一个名称。",
		"已确认提交：<code>' + escapeHTML(hash) + '</code>",
		"reflog 记录时间：",
		"reflog 选择器：<code>' + escapeHTML(candidate.source || '未知') + '</code>",
		"不能据此确认原分支名",
		"只检查当前仓库保留的 reflog 记录",
		"提交对象仍可读取的记录",
		"reflog 记录可能已过期或被清理，提交对象也可能已被 Git 清理",
		"data-recovery-action=\"preview\"",
		"data-recovery-action=\"cancel\"",
		"const recoveryForm = event.target.closest('#recovery-confirm-form')",
		"await submitRecovery(recoveryForm)",
		"renderRecoveryCandidates(detailsEl.dataset.path)",
		"message.textContent = error.message",
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("recovery page is missing %q", expected)
		}
	}
}
