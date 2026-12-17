package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorktreeCardsRenderChangeSummaryStates(t *testing.T) {
	response := httptest.NewRecorder()
	New(nil).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}

	page := response.Body.String()
	for _, expected := range []string{
		"item.summary_status === 'ready'",
		"item.changed_files + ' 个变更文件 · +' + item.insertions",
		"item.insertions + ' / -' + item.deletions + ' 行'",
		"item.summary_status === 'clean' ? '与目标分支一致，无提交或文件差异。' : '变更摘要不可用。'",
		"escapeHTML(summary)",
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("worktree page is missing change-summary rendering %q", expected)
		}
	}
}
