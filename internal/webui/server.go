package webui

import (
	"embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/workspace_search"
)

//go:embed index.html
var assets embed.FS

type Server struct {
	root string
}

func New(root string) (*Server, error) {
	if _, err := workspace_search.List(root); err != nil {
		return nil, err
	}
	return &Server{root: root}, nil
}

func (s *Server) ListenAndServe(addr string) error {
	return http.ListenAndServe(addr, s.handler())
}

// Serve listens on an already-open listener.
func (s *Server) Serve(listener net.Listener) error {
	return http.Serve(listener, s.handler())
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.index)
	mux.HandleFunc("/api/workspaces", s.listWorkspaces)
	mux.HandleFunc("/api/search", s.search)
	return mux
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page, err := assets.ReadFile("index.html")
	if err != nil {
		http.Error(w, "网页资源不可用", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(page)
}

func (s *Server) listWorkspaces(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "仅支持 GET 请求", http.StatusMethodNotAllowed)
		return
	}
	workspaces, err := workspace_search.List(s.root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, workspaces)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "仅支持 GET 请求", http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query().Get("query")
	if strings.TrimSpace(query) == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("请填写要搜索的文本"))
		return
	}
	contextLines := 2
	if raw := r.URL.Query().Get("context"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("上下文行数必须是整数"))
			return
		}
		contextLines = parsed
	}
	all, err := workspace_search.List(s.root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	selected, err := selectWorkspaces(all, r.URL.Query()["workspace"])
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	results, err := workspace_search.Search(r.Context(), selected, query, contextLines)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, results)
}

func selectWorkspaces(all []workspace_search.Workspace, requested []string) ([]workspace_search.Workspace, error) {
	if len(requested) == 0 {
		return all, nil
	}
	selected := make([]workspace_search.Workspace, 0, len(requested))
	seen := make(map[string]bool)
	for _, value := range requested {
		matched := false
		for _, workspace := range all {
			if value == workspace.ID || value == workspace.Path {
				matched = true
				if !seen[workspace.Path] {
					selected = append(selected, workspace)
					seen[workspace.Path] = true
				}
				break
			}
		}
		if !matched {
			return nil, fmt.Errorf("工作区 %q 不在仓库的工作区列表中", value)
		}
	}
	return selected, nil
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		http.Error(w, "无法生成响应", http.StatusInternalServerError)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
