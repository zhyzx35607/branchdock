package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/web"
)

func TestReviewUIConnectsWorktreeCardToChangeReview(t *testing.T) {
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
		"button('分支比较', 'compare', index, false)",
		"if (action.dataset.action === 'compare') await showCompare(item.path)",
		"async function showCompare(path)",
		"<form id=\"review-form\">",
		"const result = await api('/api/worktrees/review?' + new URLSearchParams({path, base, scope}))",
		"async function loadReview(path, base, scope)",
		"<option value=\"code\">代码</option><option value=\"config\">配置</option><option value=\"docs\">文档</option><option value=\"other\">其他</option>",
		"data-review-clear-filter>清除筛选",
		"file.type === selectedType",
		"<span>' + files.length + ' 个文件</span><span>+ ' + result.additions + ' / − ' + result.deletions + '</span>",
	} {
		if !strings.Contains(string(page), expected) {
			t.Errorf("review page is missing %q", expected)
		}
	}
}
