package webui

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
	"github.com/zhyzx35607/branchdock/internal/branch_review"
	"github.com/zhyzx35607/branchdock/internal/git"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/merge_preview"
	"github.com/zhyzx35607/branchdock/internal/merged_branch_cleanup"
	"github.com/zhyzx35607/branchdock/internal/working_tree_patch"
	"github.com/zhyzx35607/branchdock/internal/workspace_search"
)

//go:embed index.html
var assets embed.FS

type Server struct {
	root string
	repo *gitrepo.Repo
}

func New(root string) (*Server, error) {
	repo, err := gitrepo.Open(root)
	if err != nil {
		return nil, err
	}
	if _, err := workspace_search.List(repo.Root()); err != nil {
		return nil, err
	}
	return &Server{root: repo.Root(), repo: repo}, nil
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
	mux.HandleFunc("/api/worktrees", s.worktrees)
	mux.HandleFunc("/api/worktrees/remove", s.removeWorktree)
	mux.HandleFunc("/api/worktree-overview", s.worktreeOverview)
	mux.HandleFunc("/api/worktrees/branches", s.branches)
	mux.HandleFunc("/api/branches/status", s.branchStatuses)
	mux.HandleFunc("/api/worktrees/branch-diff", s.branchDiff)
	mux.HandleFunc("/api/worktrees/branch-diff/markdown", s.branchDiffMarkdown)
	mux.HandleFunc("/api/worktrees/merge-preview", s.mergePreview)
	mux.HandleFunc("/api/branches/merged", s.mergedBranches)
	mux.HandleFunc("/api/working-tree-patch", s.workingTreePatch)
	mux.HandleFunc("/api/working-tree-patch/download", s.downloadWorkingTreePatch)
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

func (s *Server) worktrees(w http.ResponseWriter, r *http.Request) {
	if s.repo == nil {
		writeError(w, http.StatusInternalServerError, errors.New("Git 仓库未初始化"))
		return
	}
	switch r.Method {
	case http.MethodGet:
		worktrees, err := s.repo.List()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, worktrees)
	case http.MethodPost:
		var request struct {
			Branch    string `json:"branch"`
			Base      string `json:"base"`
			Path      string `json:"path"`
			NewBranch bool   `json:"new_branch"`
		}
		if err := decodeJSON(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(request.Branch) == "" {
			writeError(w, http.StatusBadRequest, errors.New("请填写分支名称"))
			return
		}
		path, err := s.repo.Create(request.Branch, request.Base, request.Path, request.NewBranch)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSONStatus(w, http.StatusCreated, map[string]string{"path": path})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 和 POST 请求"))
	}
}

func (s *Server) removeWorktree(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST 请求"))
		return
	}
	if s.repo == nil {
		writeError(w, http.StatusInternalServerError, errors.New("Git 仓库未初始化"))
		return
	}
	var request struct {
		Path      string `json:"path"`
		Confirmed bool   `json:"confirmed"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(request.Path) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请指定要移除的工作区路径"))
		return
	}
	if err := s.repo.Remove(request.Path, request.Confirmed); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) worktreeOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	if s.repo == nil {
		writeError(w, http.StatusInternalServerError, errors.New("Git 仓库未初始化"))
		return
	}
	worktrees, err := s.repo.ListWorktrees()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, worktrees)
}

func (s *Server) branches(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	branches, err := branch_review.ListBranches(s.root)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, branches)
}

func (s *Server) branchStatuses(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	target := r.URL.Query().Get("target")
	if strings.TrimSpace(target) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择比较目标分支"))
		return
	}
	statuses, err := git.ListBranchStatuses(s.root, target)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, statuses)
}

func (s *Server) branchDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	result, err := s.compareBranchDiff(r.URL.Query().Get("base"), r.URL.Query().Get("target"))
	if err != nil {
		writeError(w, http.StatusBadRequest, localizeBranchDiffError(err))
		return
	}
	writeJSON(w, result)
}

func (s *Server) branchDiffMarkdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	result, err := s.compareBranchDiff(r.URL.Query().Get("base"), r.URL.Query().Get("target"))
	if err != nil {
		writeError(w, http.StatusBadRequest, localizeBranchDiffError(err))
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="branch-diff.md"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, branch_diff.Markdown(result))
}

func (s *Server) mergePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	source := query.Get("source")
	target := query.Get("target")
	if strings.TrimSpace(source) == "" || strings.TrimSpace(target) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择来源分支和目标分支"))
		return
	}
	result, err := merge_preview.Preview(s.root, source, target)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, result)
}

func (s *Server) mergedBranches(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		query := r.URL.Query()
		if strings.TrimSpace(query.Get("target")) == "" {
			writeError(w, http.StatusBadRequest, errors.New("请选择合并目标分支"))
			return
		}
		branches, err := merged_branch_cleanup.List(s.root, query.Get("target"), mergedBranchCleanupOptions(
			query.Get("skip_current") == "true",
			query.Get("skip_protected") == "true",
			query["protected_branches"],
		))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, branches)
	case http.MethodPost:
		var request struct {
			Target            string   `json:"target"`
			Branches          []string `json:"branches"`
			SkipCurrent       bool     `json:"skip_current"`
			SkipProtected     bool     `json:"skip_protected"`
			ProtectedBranches []string `json:"protected_branches"`
		}
		if err := decodeJSON(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(request.Target) == "" {
			writeError(w, http.StatusBadRequest, errors.New("请选择合并目标分支"))
			return
		}
		for _, branch := range request.Branches {
			if strings.TrimSpace(branch) == "" {
				writeError(w, http.StatusBadRequest, errors.New("请选择有效的本地分支"))
				return
			}
		}
		result, err := merged_branch_cleanup.Delete(s.root, request.Target, request.Branches, mergedBranchCleanupOptions(
			request.SkipCurrent,
			request.SkipProtected,
			request.ProtectedBranches,
		))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, result)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 和 POST 请求"))
	}
}

func mergedBranchCleanupOptions(skipCurrent, skipProtected bool, protectedBranches []string) merged_branch_cleanup.Options {
	return merged_branch_cleanup.Options{
		SkipCurrent:       skipCurrent,
		SkipProtected:     skipProtected,
		ProtectedBranches: protectedBranches,
	}
}

func (s *Server) compareBranchDiff(base, target string) (branch_diff.Result, error) {
	if strings.TrimSpace(base) == "" || strings.TrimSpace(target) == "" {
		return branch_diff.Result{}, errors.New("请选择基准分支和目标分支")
	}
	return branch_diff.Compare(s.root, base, target)
}

func (s *Server) workingTreePatch(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		status, err := working_tree_patch.List(s.root)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, status)
	case http.MethodPost:
		var request struct {
			Source string   `json:"source"`
			Files  []string `json:"files"`
		}
		if err := decodeJSON(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if len(request.Files) == 0 {
			writeError(w, http.StatusBadRequest, errors.New("请至少选择一个文件"))
			return
		}
		result, err := working_tree_patch.Export(s.root, working_tree_patch.Source(strings.TrimSpace(request.Source)), request.Files)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, result)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 和 POST 请求"))
	}
}

func (s *Server) downloadWorkingTreePatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	files := r.URL.Query()["file"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("请至少选择一个文件"))
		return
	}
	source := working_tree_patch.Source(strings.TrimSpace(r.URL.Query().Get("source")))
	result, err := working_tree_patch.Export(s.root, source, files)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "text/x-diff; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="working-tree-%s.patch"`, source))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, result.Patch)
}

func localizeBranchDiffError(err error) error {
	message := err.Error()
	switch {
	case message == "请选择基准分支和目标分支":
		return err
	case strings.HasPrefix(message, "invalid base branch:"):
		return errors.New("基准分支不存在或无效，请刷新分支列表后重试。")
	case strings.HasPrefix(message, "invalid target branch:"):
		return errors.New("目标分支不存在或无效，请刷新分支列表后重试。")
	case strings.Contains(message, "两个分支没有共同基线，无法生成差异"):
		return errors.New("两个分支没有共同基线，无法生成差异")
	case strings.Contains(message, "branches do not have a common merge base"),
		strings.HasPrefix(message, "find merge base: git merge-base "):
		return errors.New("两个分支没有共同基线，无法生成差异")
	default:
		return errors.New("分支比较失败，请检查仓库和分支状态后重试。")
	}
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
	writeJSONStatus(w, http.StatusOK, value)
}

func writeJSONStatus(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		http.Error(w, "无法生成响应", http.StatusInternalServerError)
	}
}

func decodeJSON(r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := decoder.Decode(target); err != nil {
		return errors.New("请求内容不是有效的 JSON")
	}
	return nil
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
