package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const branchReviewNotesEndpoint = "/api/worktrees/branch-diff/review-notes"

func TestBranchDiffReviewNotesAPIAndFilteredMarkdown(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	gitForUIBranchDiffTest(t, repoPath, "switch", "feature")
	writeUIBranchDiffTestFile(t, repoPath, "src/review.go", "package review\n\nfunc Check() bool { return true }\n")
	gitForUIBranchDiffTest(t, repoPath, "add", "src/review.go")
	gitForUIBranchDiffTest(t, repoPath, "commit", "--quiet", "-m", "Add source review file")
	gitForUIBranchDiffTest(t, repoPath, "switch", "main")

	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	httpServer := httptest.NewServer(server.handler())
	t.Cleanup(httpServer.Close)

	comparison := url.Values{"base": {"main"}, "target": {"feature"}}
	endpoint := httpServer.URL + branchReviewNotesEndpoint
	type noteRequest struct {
		Base   string `json:"base"`
		Target string `json:"target"`
		File   string `json:"file"`
		Line   int    `json:"line"`
		Text   string `json:"text"`
	}
	notes := []noteRequest{
		{Base: "main", Target: "feature", File: "target-a.txt", Line: 1, Text: "Initial documentation note"},
		{Base: "main", Target: "feature", File: "target-b.txt", Line: 1, Text: "Second documentation note"},
		{Base: "main", Target: "feature", File: "src/review.go", Line: 3, Text: "Source review note"},
	}
	for _, note := range notes {
		response, body := sendUIBranchReviewNotesRequest(t, httpServer.Client(), http.MethodPost, endpoint, note)
		if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
			t.Fatalf("POST branch-diff review note for %s:%d returned %d: %s", note.File, note.Line, response.StatusCode, body)
		}
	}

	updated := notes[0]
	updated.Text = "Updated documentation note"
	response, body := sendUIBranchReviewNotesRequest(t, httpServer.Client(), http.MethodPost, endpoint, updated)
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
		t.Fatalf("upsert branch-diff review note returned %d: %s", response.StatusCode, body)
	}

	getURL := endpoint + "?" + comparison.Encode()
	getResponse, err := http.Get(getURL)
	if err != nil {
		t.Fatalf("GET branch-diff review notes: %v", err)
	}
	getBody, err := io.ReadAll(getResponse.Body)
	getResponse.Body.Close()
	if err != nil {
		t.Fatalf("read branch-diff review notes: %v", err)
	}
	if getResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET branch-diff review notes returned %d: %s", getResponse.StatusCode, getBody)
	}
	var listed []struct {
		ID      string `json:"id"`
		Base    string `json:"base"`
		Target  string `json:"target"`
		File    string `json:"file"`
		Line    int    `json:"line"`
		Context string `json:"context"`
		Text    string `json:"text"`
	}
	if err := json.Unmarshal(getBody, &listed); err != nil {
		t.Fatalf("decode branch-diff review notes %q: %v", getBody, err)
	}
	if len(listed) != 3 {
		t.Fatalf("GET returned %d notes, want three file/line notes: %+v", len(listed), listed)
	}
	byLocation := make(map[string]struct {
		ID      string
		Base    string
		Target  string
		Context string
		Text    string
	}, len(listed))
	for _, note := range listed {
		byLocation[note.File+":"+string(rune(note.Line+'0'))] = struct {
			ID      string
			Base    string
			Target  string
			Context string
			Text    string
		}{note.ID, note.Base, note.Target, note.Context, note.Text}
	}
	updatedNote, ok := byLocation["target-a.txt:1"]
	if !ok || updatedNote.ID == "" || updatedNote.Base != "main" || updatedNote.Target != "feature" || updatedNote.Text != updated.Text {
		t.Errorf("round-trip target-a.txt:1 note = %+v, want scoped note with updated text", updatedNote)
	}
	if ok {
		for _, note := range listed {
			if note.File == "target-a.txt" && note.Line == 1 && note.ID != updatedNote.ID {
				t.Errorf("upsert changed note ID from %q to %q", updatedNote.ID, note.ID)
			}
		}
	}
	if codeNote, exists := byLocation["src/review.go:3"]; !exists || codeNote.Text != "Source review note" {
		t.Errorf("GET omitted the code file/line note: %+v", codeNote)
	}

	markdownQuery := url.Values{}
	for key, values := range comparison {
		markdownQuery[key] = append([]string(nil), values...)
	}
	markdownQuery.Set("file_type", "docs")
	markdownResponse, err := http.Get(endpoint + "/markdown?" + markdownQuery.Encode())
	if err != nil {
		t.Fatalf("GET filtered branch-diff review Markdown: %v", err)
	}
	markdown, err := io.ReadAll(markdownResponse.Body)
	markdownResponse.Body.Close()
	if err != nil {
		t.Fatalf("read filtered branch-diff review Markdown: %v", err)
	}
	if markdownResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET filtered branch-diff review Markdown returned %d: %s", markdownResponse.StatusCode, markdown)
	}
	if got := markdownResponse.Header.Get("Content-Type"); got != "text/markdown; charset=utf-8" {
		t.Errorf("Markdown content type = %q", got)
	}
	for _, expected := range []string{"main", "feature", "target-a.txt", "target-a.txt:1", "Updated documentation note", "target-b.txt", "Second documentation note"} {
		if !strings.Contains(string(markdown), expected) {
			t.Errorf("filtered Markdown is missing %q: %s", expected, markdown)
		}
	}
	if strings.Contains(string(markdown), "src/review.go") || strings.Contains(string(markdown), "Source review note") {
		t.Errorf("docs-filtered Markdown includes the code review note: %s", markdown)
	}

	deleteQuery := url.Values{}
	for key, values := range comparison {
		deleteQuery[key] = append([]string(nil), values...)
	}
	deleteQuery.Set("id", byLocation["target-b.txt:1"].ID)
	deleteRequest, err := http.NewRequest(http.MethodDelete, endpoint+"?"+deleteQuery.Encode(), nil)
	if err != nil {
		t.Fatalf("create DELETE branch-diff review note request: %v", err)
	}
	deleteResponse, err := httpServer.Client().Do(deleteRequest)
	if err != nil {
		t.Fatalf("DELETE branch-diff review note: %v", err)
	}
	deleteBody, err := io.ReadAll(deleteResponse.Body)
	deleteResponse.Body.Close()
	if err != nil {
		t.Fatalf("read DELETE branch-diff review note response: %v", err)
	}
	if deleteResponse.StatusCode != http.StatusOK && deleteResponse.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE branch-diff review note returned %d: %s", deleteResponse.StatusCode, deleteBody)
	}

	remainingResponse, err := http.Get(getURL)
	if err != nil {
		t.Fatalf("GET branch-diff review notes after DELETE: %v", err)
	}
	remainingBody, err := io.ReadAll(remainingResponse.Body)
	remainingResponse.Body.Close()
	if err != nil {
		t.Fatalf("read branch-diff review notes after DELETE: %v", err)
	}
	if remainingResponse.StatusCode != http.StatusOK {
		t.Fatalf("GET branch-diff review notes after DELETE returned %d: %s", remainingResponse.StatusCode, remainingBody)
	}
	var remaining []struct {
		File string `json:"file"`
		Line int    `json:"line"`
	}
	if err := json.Unmarshal(remainingBody, &remaining); err != nil {
		t.Fatalf("decode branch-diff review notes after DELETE: %v", err)
	}
	if len(remaining) != 2 {
		t.Fatalf("notes after DELETE = %+v, want target-a.txt and src/review.go", remaining)
	}
	for _, note := range remaining {
		if note.File == "target-b.txt" {
			t.Errorf("deleted target-b.txt note remains: %+v", remaining)
		}
	}
}

func TestBranchDiffReviewNotesAPIValidatesLocationTypeAndMethod(t *testing.T) {
	repoPath := newUIBranchDiffFixture(t)
	server, err := New(repoPath)
	if err != nil {
		t.Fatalf("create webui server: %v", err)
	}
	handler := server.handler()
	validScope := "?base=main&target=feature"
	for _, testCase := range []struct {
		name       string
		method     string
		path       string
		body       any
		wantStatus int
		wantAllow  string
	}{
		{name: "missing comparison", method: http.MethodGet, path: branchReviewNotesEndpoint, wantStatus: http.StatusBadRequest},
		{name: "invalid file type", method: http.MethodGet, path: "/api/worktrees/branch-diff/review-notes/markdown" + validScope + "&file_type=unknown", wantStatus: http.StatusBadRequest},
		{name: "unknown file", method: http.MethodPost, path: branchReviewNotesEndpoint, body: map[string]any{"base": "main", "target": "feature", "file": "missing.txt", "line": 1, "text": "invalid location"}, wantStatus: http.StatusBadRequest},
		{name: "invalid line", method: http.MethodPost, path: branchReviewNotesEndpoint, body: map[string]any{"base": "main", "target": "feature", "file": "target-a.txt", "line": 100, "text": "invalid location"}, wantStatus: http.StatusBadRequest},
		{name: "unsupported notes method", method: http.MethodPut, path: branchReviewNotesEndpoint + validScope, wantStatus: http.StatusMethodNotAllowed, wantAllow: "GET, POST, DELETE"},
		{name: "unsupported markdown method", method: http.MethodPost, path: branchReviewNotesEndpoint + "/markdown" + validScope, wantStatus: http.StatusMethodNotAllowed, wantAllow: http.MethodGet},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var body io.Reader
			if testCase.body != nil {
				encoded, err := json.Marshal(testCase.body)
				if err != nil {
					t.Fatalf("encode request body: %v", err)
				}
				body = bytes.NewReader(encoded)
			}
			request := httptest.NewRequest(testCase.method, testCase.path, body)
			if testCase.body != nil {
				request.Header.Set("Content-Type", "application/json")
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != testCase.wantStatus {
				t.Fatalf("%s %s returned %d, want %d: %s", testCase.method, testCase.path, response.Code, testCase.wantStatus, response.Body.String())
			}
			if testCase.wantAllow != "" && response.Header().Get("Allow") != testCase.wantAllow {
				t.Errorf("Allow = %q, want %q", response.Header().Get("Allow"), testCase.wantAllow)
			}
		})
	}
}

func TestBranchDiffReviewNotesPageControlsAndURLState(t *testing.T) {
	response := httptest.NewRecorder()
	(&Server{}).handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("GET / returned %d, want %d", response.Code, http.StatusOK)
	}
	page := response.Body.String()
	for _, expected := range []string{
		`<form id="branch-diff-form"`,
		`<select name="file_type">`,
		`value="code"`,
		`value="config"`,
		`value="docs"`,
		`value="other"`,
		`/api/worktrees/branch-diff/review-notes`,
		`/api/worktrees/branch-diff/review-notes/markdown`,
		`review-note`,
		`location.search`,
		`history.replaceState`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("branch-diff review-notes page is missing %q", expected)
		}
	}
}

func sendUIBranchReviewNotesRequest(t *testing.T, client *http.Client, method, endpoint string, payload any) (*http.Response, []byte) {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal branch-diff review note: %v", err)
	}
	request, err := http.NewRequest(method, endpoint, bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("create %s branch-diff review-note request: %v", method, err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s branch-diff review note: %v", method, err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatalf("read %s branch-diff review-note response: %v", method, err)
	}
	return response, body
}
