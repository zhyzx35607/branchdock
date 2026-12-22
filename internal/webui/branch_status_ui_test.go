package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBranchStatusFiltersAndExportUseCurrentSelections(t *testing.T) {
	response := httptest.NewRecorder()
	(&Server{}).handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}

	page := response.Body.String()
	for _, expected := range []string{
		`id="branch-status-merged-filter"`,
		`<option value="all">全部</option>`,
		`<option value="merged">已合并</option>`,
		`<option value="unmerged">未合并</option>`,
		`id="branch-status-tracking-filter"`,
		`<option value="tracked">已设置上游</option>`,
		`<option value="untracked">未设置上游</option>`,
		`id="branch-status-export"`,
		`branchStatusMergedFilter.addEventListener('change', loadBranchStatuses);`,
		`branchStatusTrackingFilter.addEventListener('change', loadBranchStatuses);`,
		`merged: branchStatusMergedFilter.value`,
		`tracking: branchStatusTrackingFilter.value`,
		`fetch('/api/branches/status?' + query)`,
		`status.merged ? '已合并' : '未合并'`,
		"status.upstream ? `跟踪 ${status.upstream}` : '未设置上游'",
		`query.set('format', 'csv');`,
		`window.location.assign('/api/branches/status?' + query);`,
		`document.querySelector('#branch-status-export').addEventListener('click', exportBranchStatuses);`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("branch-status page is missing %q", expected)
		}
	}
}
