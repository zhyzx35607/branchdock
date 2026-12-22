package webui

import (
	"embed"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
	"github.com/zhyzx35607/branchdock/internal/branch_review"
	"github.com/zhyzx35607/branchdock/internal/git"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/merge_preview"
	"github.com/zhyzx35607/branchdock/internal/merged_branch_cleanup"
	"github.com/zhyzx35607/branchdock/internal/reviewnotes"
	"github.com/zhyzx35607/branchdock/internal/working_tree_patch"
	"github.com/zhyzx35607/branchdock/internal/workspace_search"
)

//go:embed index.html
var assets embed.FS

type Server struct {
	root          string
	repo          *gitrepo.Repo
	reviewNotes   *reviewnotes.Store
	openDirectory func(string) error
}

func New(root string) (*Server, error) {
	repo, err := gitrepo.Open(root)
	if err != nil {
		return nil, err
	}
	if _, err := workspace_search.List(repo.Root()); err != nil {
		return nil, err
	}
	command := exec.Command("git", "-C", repo.Root(), "rev-parse", "--git-path", "branchdock/review-notes.json")
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("resolve review note store path: %w", err)
	}
	storePath := strings.TrimSpace(string(output))
	if storePath == "" {
		return nil, errors.New("Git returned an empty review note store path")
	}
	if !filepath.IsAbs(storePath) {
		storePath = filepath.Join(repo.Root(), storePath)
	}
	return &Server{root: repo.Root(), repo: repo, reviewNotes: reviewnotes.New(storePath)}, nil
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
	mux.HandleFunc("/api/worktrees/open", s.openWorktree)
	mux.HandleFunc("/api/worktree-overview", s.worktreeOverview)
	mux.HandleFunc("/api/worktrees/branches", s.branches)
	mux.HandleFunc("/api/worktrees/unmerged-commits", s.unmergedWorktreeCommits)
	mux.HandleFunc("/api/worktrees/compare-commits", s.compareWorktreeCommits)
	mux.HandleFunc("/api/worktrees/commit-range/commits", s.commitRangeCommits)
	mux.HandleFunc("/api/worktrees/commit-range", s.compareCommitRange)
	mux.HandleFunc("/api/worktrees/files", s.worktreeFiles)
	mux.HandleFunc("/api/worktrees/file-diff", s.worktreeFileDiff)
	mux.HandleFunc("/api/worktrees/patch", s.worktreeNetPatch)
	mux.HandleFunc("/api/branches/status", s.branchStatuses)
	mux.HandleFunc("/api/worktrees/branch-diff", s.branchDiff)
	mux.HandleFunc("/api/worktrees/branch-diff/markdown", s.branchDiffMarkdown)
	mux.HandleFunc("/api/worktrees/branch-diff/review-notes", s.branchDiffReviewNotes)
	mux.HandleFunc("/api/worktrees/branch-diff/review-notes/markdown", s.branchDiffReviewNotesMarkdown)
	mux.HandleFunc("/api/worktrees/merge-preview", s.mergePreview)
	mux.HandleFunc("/api/worktrees/merge-preview-by-path", s.worktreeMergePreview)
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

func (s *Server) openWorktree(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST 请求"))
		return
	}
	if !isLoopbackRequest(r) {
		writeError(w, http.StatusForbidden, errors.New("仅允许本机请求打开工作区"))
		return
	}
	if !isLoopbackHost(r.Host) {
		writeError(w, http.StatusForbidden, errors.New("仅允许本机主机名打开工作区"))
		return
	}
	if !isSameOriginRequest(r) {
		writeError(w, http.StatusForbidden, errors.New("拒绝跨站打开工作区请求"))
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, errors.New("请求内容必须是 JSON"))
		return
	}
	if s.repo == nil {
		writeError(w, http.StatusInternalServerError, errors.New("Git 仓库未初始化"))
		return
	}
	var request struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(request.Path) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请指定要打开的工作区路径"))
		return
	}
	worktrees, err := s.repo.ListWorktrees()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	registered := false
	for _, worktree := range worktrees {
		if request.Path == worktree.Path {
			registered = true
			break
		}
	}
	if !registered {
		writeError(w, http.StatusBadRequest, errors.New("目标路径不是当前仓库已登记的工作区"))
		return
	}
	info, err := os.Stat(request.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("无法访问工作区目录：%w", err))
		return
	}
	if !info.IsDir() {
		writeError(w, http.StatusBadRequest, errors.New("目标路径不是目录"))
		return
	}
	openDirectory := s.openDirectory
	if openDirectory == nil {
		openDirectory = openInFileManager
	}
	if err := openDirectory(request.Path); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("无法启动文件管理器：%w", err))
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func isLoopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func isSameOriginRequest(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || origin.User != nil || origin.Opaque != "" || origin.Host == "" || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
		return false
	}
	expectedScheme := "http"
	if r.TLS != nil {
		expectedScheme = "https"
	}
	return strings.EqualFold(origin.Scheme, expectedScheme) && strings.EqualFold(origin.Host, r.Host)
}

func isLoopbackHost(authority string) bool {
	if authority == "" {
		return false
	}
	host := authority
	if splitHost, port, err := net.SplitHostPort(authority); err == nil {
		if !validAuthorityPort(port) {
			return false
		}
		host = splitHost
	} else if strings.HasPrefix(authority, "[") && strings.HasSuffix(authority, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(authority, "["), "]")
	} else if strings.Contains(authority, ":") {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func validAuthorityPort(port string) bool {
	if port == "" {
		return false
	}
	value, err := strconv.Atoi(port)
	return err == nil && value > 0 && value <= 65535
}

func openInFileManager(path string) error {
	var command string
	switch runtime.GOOS {
	case "darwin":
		command = "open"
	case "windows":
		command = "explorer.exe"
	case "linux":
		command = "xdg-open"
	default:
		return fmt.Errorf("不支持在 %s 上自动打开工作区", runtime.GOOS)
	}
	cmd := exec.Command(command, path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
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

func (s *Server) unmergedWorktreeCommits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	if s.repo == nil {
		writeError(w, http.StatusInternalServerError, errors.New("Git 仓库未初始化"))
		return
	}
	base := r.URL.Query().Get("base")
	if strings.TrimSpace(base) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择本地基准分支"))
		return
	}
	worktrees, err := s.repo.ListWorktreesAgainstBase(base)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, worktrees)
}

func (s *Server) compareWorktreeCommits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	if s.repo == nil {
		writeError(w, http.StatusInternalServerError, errors.New("Git 仓库未初始化"))
		return
	}
	query := r.URL.Query()
	first := query.Get("first")
	second := query.Get("second")
	if strings.TrimSpace(first) == "" || strings.TrimSpace(second) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择要比较的两个工作区"))
		return
	}
	comparison, err := s.repo.CompareWorktrees(first, second)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, comparison)
}

func (s *Server) commitRangeCommits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	ref := r.URL.Query().Get("ref")
	if strings.TrimSpace(ref) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择分支或提交"))
		return
	}
	commits, err := branch_diff.ListCommitRangeCommits(s.root, ref)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, commits)
}

func (s *Server) compareCommitRange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	startRef := query.Get("start")
	endRef := query.Get("end")
	if strings.TrimSpace(startRef) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择起始提交"))
		return
	}
	if strings.TrimSpace(endRef) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择结束提交"))
		return
	}
	fileType := branch_review.FileType(query.Get("file_type"))
	switch fileType {
	case "", branch_review.FileTypeCode, branch_review.FileTypeConfig, branch_review.FileTypeDocs, branch_review.FileTypeOther:
	default:
		writeError(w, http.StatusBadRequest, errors.New("文件类型筛选无效"))
		return
	}
	result, err := branch_diff.CompareCommitRange(s.root, startRef, endRef)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	files := make([]branch_diff.FileStat, 0, len(result.Files))
	for _, file := range result.Files {
		if fileType == "" || file.Type == fileType {
			files = append(files, file)
		}
	}
	writeJSON(w, struct {
		branch_diff.CommitRangeResult
		RepositoryName string                 `json:"repository_name"`
		Files          []branch_diff.FileStat `json:"files"`
		TotalFiles     int                    `json:"total_files"`
	}{
		CommitRangeResult: result,
		RepositoryName:    filepath.Base(s.root),
		Files:             files,
		TotalFiles:        len(result.Files),
	})
}

func (s *Server) branchStatuses(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	mergedFilter := query.Get("merged")
	if !query.Has("merged") {
		mergedFilter = "all"
	}
	if mergedFilter != "all" && mergedFilter != "merged" && mergedFilter != "unmerged" {
		writeError(w, http.StatusBadRequest, errors.New("合并状态筛选无效"))
		return
	}
	trackingFilter := query.Get("tracking")
	if !query.Has("tracking") {
		trackingFilter = "all"
	}
	if trackingFilter != "all" && trackingFilter != "tracked" && trackingFilter != "untracked" {
		writeError(w, http.StatusBadRequest, errors.New("跟踪状态筛选无效"))
		return
	}
	format := query.Get("format")
	if !query.Has("format") {
		format = "json"
	}
	if format != "json" && format != "csv" {
		writeError(w, http.StatusBadRequest, errors.New("导出格式无效"))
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
	filtered := make([]git.BranchStatus, 0, len(statuses))
	for _, status := range statuses {
		if mergedFilter == "merged" && !status.Merged || mergedFilter == "unmerged" && status.Merged {
			continue
		}
		tracked := status.Upstream != ""
		if trackingFilter == "tracked" && !tracked || trackingFilter == "untracked" && tracked {
			continue
		}
		filtered = append(filtered, status)
	}
	if format == "csv" {
		writeBranchStatusesCSV(w, filtered)
		return
	}
	writeJSON(w, filtered)
}

func writeBranchStatusesCSV(w http.ResponseWriter, statuses []git.BranchStatus) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="branch-status.csv"`)
	writer := csv.NewWriter(w)
	_ = writer.Write([]string{"分支", "状态", "上游分支", "比较目标", "领先", "落后", "改动数", "工作区是否有改动", "最近提交", "最近提交说明", "最近提交时间"})
	for _, status := range statuses {
		mergeState := "未合并"
		if status.Merged {
			mergeState = "已合并"
		}
		dirtyState := "否"
		if status.Dirty {
			dirtyState = "是"
		}
		_ = writer.Write([]string{
			status.Branch,
			mergeState,
			status.Upstream,
			status.Target,
			strconv.Itoa(status.Ahead),
			strconv.Itoa(status.Behind),
			strconv.Itoa(status.Changes),
			dirtyState,
			status.LastCommit,
			status.LastCommitMessage,
			status.LastCommitTime,
		})
	}
	writer.Flush()
}

func (s *Server) worktreeFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	if s.repo == nil {
		writeError(w, http.StatusInternalServerError, errors.New("Git 仓库未初始化"))
		return
	}
	worktreePath := r.URL.Query().Get("path")
	if strings.TrimSpace(worktreePath) == "" || !filepath.IsAbs(worktreePath) {
		writeError(w, http.StatusBadRequest, errors.New("请指定绝对工作区路径"))
		return
	}
	status, err := s.repo.Status(worktreePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, status)
}

func (s *Server) worktreeFileDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	if s.repo == nil {
		writeError(w, http.StatusInternalServerError, errors.New("Git 仓库未初始化"))
		return
	}
	query := r.URL.Query()
	worktreePath := query.Get("path")
	filePath := query.Get("file")
	area := query.Get("area")
	if strings.TrimSpace(worktreePath) == "" || !filepath.IsAbs(worktreePath) {
		writeError(w, http.StatusBadRequest, errors.New("请指定绝对工作区路径"))
		return
	}
	if strings.TrimSpace(filePath) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请指定文件路径"))
		return
	}
	if area != "staged" && area != "unstaged" && area != "untracked" {
		writeError(w, http.StatusBadRequest, errors.New("area 必须是 staged、unstaged 或 untracked"))
		return
	}
	diff, err := s.repo.WorktreeFileDiff(worktreePath, filePath, area)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, diff)
}

func (s *Server) worktreeNetPatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	if s.repo == nil {
		writeError(w, http.StatusInternalServerError, errors.New("Git 仓库未初始化"))
		return
	}
	worktreePath := r.URL.Query().Get("path")
	if strings.TrimSpace(worktreePath) == "" || !filepath.IsAbs(worktreePath) {
		writeError(w, http.StatusBadRequest, errors.New("请指定绝对工作区路径"))
		return
	}
	if _, err := s.repo.Status(worktreePath); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := working_tree_patch.ExportNet(worktreePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	metadata := struct {
		Path           string                    `json:"path"`
		Head           string                    `json:"head"`
		Comparison     string                    `json:"comparison"`
		IncludedScope  string                    `json:"included_scope"`
		Files          []working_tree_patch.File `json:"files"`
		UntrackedFiles []string                  `json:"untracked_files"`
		Empty          bool                      `json:"empty"`
	}{
		Path:           worktreePath,
		Head:           result.Head,
		Comparison:     "HEAD (" + result.Head + ") → 工作树",
		IncludedScope:  "包含相对 HEAD 的已暂存和未暂存跟踪文件改动；未跟踪文件不会进入 Git 补丁。",
		Files:          result.Files,
		UntrackedFiles: result.UntrackedFiles,
		Empty:          result.Empty,
	}
	if result.Empty {
		writeJSON(w, metadata)
		return
	}
	encodedMetadata, err := json.Marshal(metadata)
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("无法编码补丁信息"))
		return
	}
	w.Header().Set("X-Branchdock-Net-Patch-Metadata", base64.RawURLEncoding.EncodeToString(encodedMetadata))
	w.Header().Set("Content-Type", "text/x-diff; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="worktree-net.patch"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, result.Patch)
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

func (s *Server) branchDiffReviewNotes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		comparison, err := s.compareBranchDiff(r.URL.Query().Get("base"), r.URL.Query().Get("target"))
		if err != nil {
			writeError(w, http.StatusBadRequest, localizeBranchDiffError(err))
			return
		}
		if s.reviewNotes == nil {
			writeError(w, http.StatusInternalServerError, errors.New("review note store is not initialized"))
			return
		}
		notes, err := s.reviewNotes.List(comparison.ComparisonRange)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, notes)
	case http.MethodPost:
		var request struct {
			Base   string `json:"base"`
			Target string `json:"target"`
			File   string `json:"file"`
			Line   int    `json:"line"`
			Text   string `json:"text"`
		}
		if err := decodeJSON(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(request.File) == "" {
			writeError(w, http.StatusBadRequest, errors.New("请指定评审文件"))
			return
		}
		if request.Line < 0 {
			writeError(w, http.StatusBadRequest, errors.New("行号不能小于 0"))
			return
		}
		if strings.TrimSpace(request.Text) == "" {
			writeError(w, http.StatusBadRequest, errors.New("请填写评审记录"))
			return
		}
		comparison, err := s.compareBranchDiff(request.Base, request.Target)
		if err != nil {
			writeError(w, http.StatusBadRequest, localizeBranchDiffError(err))
			return
		}
		if s.reviewNotes == nil {
			writeError(w, http.StatusInternalServerError, errors.New("review note store is not initialized"))
			return
		}
		file, ok := branchDiffFile(comparison, request.File)
		if !ok {
			writeError(w, http.StatusBadRequest, errors.New("评审文件不属于当前比较范围"))
			return
		}
		context, err := s.branchDiffLineContext(comparison, file, request.Line)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		note, err := s.reviewNotes.Upsert(reviewnotes.Note{
			Scope:           comparison.ComparisonRange,
			ComparisonRange: comparison.ComparisonRange,
			Base:            comparison.Base,
			Target:          comparison.Target,
			MergeBase:       comparison.MergeBase,
			File:            file.Path,
			Line:            request.Line,
			Context:         context,
			Text:            request.Text,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, note)
	case http.MethodDelete:
		comparison, err := s.compareBranchDiff(r.URL.Query().Get("base"), r.URL.Query().Get("target"))
		if err != nil {
			writeError(w, http.StatusBadRequest, localizeBranchDiffError(err))
			return
		}
		if s.reviewNotes == nil {
			writeError(w, http.StatusInternalServerError, errors.New("review note store is not initialized"))
			return
		}
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			writeError(w, http.StatusBadRequest, errors.New("请指定评审记录"))
			return
		}
		if err := s.reviewNotes.Delete(comparison.ComparisonRange, id); err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, reviewnotes.ErrNotFound) {
				status = http.StatusNotFound
			}
			writeError(w, status, err)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET、POST 和 DELETE 请求"))
	}
}

func (s *Server) branchDiffReviewNotesMarkdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	fileType := branch_review.FileType(query.Get("file_type"))
	if fileType != "" && fileType != branch_review.FileTypeCode && fileType != branch_review.FileTypeConfig && fileType != branch_review.FileTypeDocs && fileType != branch_review.FileTypeOther {
		writeError(w, http.StatusBadRequest, errors.New("文件类型筛选无效"))
		return
	}
	comparison, err := s.compareBranchDiff(query.Get("base"), query.Get("target"))
	if err != nil {
		writeError(w, http.StatusBadRequest, localizeBranchDiffError(err))
		return
	}
	if s.reviewNotes == nil {
		writeError(w, http.StatusInternalServerError, errors.New("review note store is not initialized"))
		return
	}
	notes, err := s.reviewNotes.List(comparison.ComparisonRange)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	files := make(map[string]branch_diff.FileStat, len(comparison.Files))
	for _, file := range comparison.Files {
		files[file.Path] = file
	}

	var report strings.Builder
	report.WriteString("# 分支评审记录\n\n")
	report.WriteString("- 基准分支：" + reviewNoteCodeSpan(comparison.Base) + "\n")
	report.WriteString("- 目标分支：" + reviewNoteCodeSpan(comparison.Target) + "\n")
	report.WriteString("- 比较范围：" + reviewNoteCodeSpan(comparison.ComparisonRange) + "\n")
	report.WriteString("- 比较方式：" + reviewNoteCodeSpan(comparison.ComparisonMode) + "\n")
	if comparison.MergeBase != "" {
		report.WriteString("- 共同祖先：" + reviewNoteCodeSpan(comparison.MergeBase) + "\n")
	}
	report.WriteString("\n## 比较提交\n\n")
	writeReviewNoteCommitSection(&report, "基准分支提交", comparison.BaseCommits)
	report.WriteByte('\n')
	writeReviewNoteCommitSection(&report, "目标分支提交", comparison.TargetCommits)
	report.WriteString("\n## 评审记录\n\n")
	count := 0
	for _, note := range notes {
		file, ok := files[note.File]
		if !ok || (fileType != "" && file.Type != fileType) {
			continue
		}
		count++
		report.WriteString("### " + reviewNoteCodeSpan(note.File+":"+strconv.Itoa(note.Line)) + "\n\n")
		if note.Context != "" {
			report.WriteString("上下文：" + reviewNoteCodeSpan(note.Context) + "\n\n")
		}
		for _, line := range strings.Split(strings.ReplaceAll(note.Text, "\r\n", "\n"), "\n") {
			report.WriteString("> " + line + "\n")
		}
		report.WriteByte('\n')
	}
	if count == 0 {
		report.WriteString("无匹配的评审记录。\n")
	}

	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="branch-review-notes.md"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, report.String())
}

func branchDiffFile(comparison branch_diff.Result, path string) (branch_diff.FileStat, bool) {
	for _, file := range comparison.Files {
		if file.Path == path {
			return file, true
		}
	}
	return branch_diff.FileStat{}, false
}

func (s *Server) branchDiffLineContext(comparison branch_diff.Result, file branch_diff.FileStat, line int) (string, error) {
	if line < 0 {
		return "", errors.New("行号不能小于 0")
	}
	if line == 0 {
		return "", nil
	}
	if file.Binary {
		return "", errors.New("二进制文件只支持文件级评审记录（行号 0）")
	}
	content, err := s.readBranchDiffFile(comparison.Target, file.Path)
	if err != nil && comparison.MergeBase != "" {
		oldPath := file.OldPath
		if oldPath == "" {
			oldPath = file.Path
		}
		content, err = s.readBranchDiffFile(comparison.MergeBase, oldPath)
	}
	if err != nil {
		return "", fmt.Errorf("读取比较文件失败：%w", err)
	}
	normalizedContent := strings.ReplaceAll(string(content), "\r\n", "\n")
	if normalizedContent == "" {
		return "", fmt.Errorf("行号 %d 超出文件范围（共 0 行）", line)
	}
	lines := strings.Split(normalizedContent, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" && strings.HasSuffix(normalizedContent, "\n") {
		lines = lines[:len(lines)-1]
	}
	if line > len(lines) {
		return "", fmt.Errorf("行号 %d 超出文件范围（共 %d 行）", line, len(lines))
	}
	return strings.TrimSuffix(lines[line-1], "\r"), nil
}

func (s *Server) readBranchDiffFile(revision, path string) ([]byte, error) {
	revisionCommand := exec.Command("git", "-C", s.root, "rev-parse", "--verify", "--quiet", "--end-of-options", revision+"^{commit}")
	revisionOutput, err := revisionCommand.Output()
	if err != nil {
		return nil, err
	}
	objectID := strings.TrimSpace(string(revisionOutput))
	blobCommand := exec.Command("git", "-C", s.root, "rev-parse", "--verify", "--end-of-options", objectID+":"+path)
	blobOutput, err := blobCommand.Output()
	if err != nil {
		return nil, err
	}
	blobID := strings.TrimSpace(string(blobOutput))
	contentCommand := exec.Command("git", "-C", s.root, "cat-file", "blob", blobID)
	return contentCommand.Output()
}

func writeReviewNoteCommitSection(report *strings.Builder, title string, commits []branch_diff.Commit) {
	report.WriteString("### " + title + "（" + strconv.Itoa(len(commits)) + " 个）\n\n")
	if len(commits) == 0 {
		report.WriteString("无提交。\n")
		return
	}
	for _, commit := range commits {
		report.WriteString("- " + reviewNoteCodeSpan(commit.Hash) + " " + commit.Subject + "\n")
	}
}

func reviewNoteCodeSpan(value string) string {
	fence := "`"
	for strings.Contains(value, fence) {
		fence += "`"
	}
	if strings.HasPrefix(value, " ") || strings.HasSuffix(value, " ") {
		value = " " + value + " "
	}
	return fence + value + fence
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

func (s *Server) worktreeMergePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	sourcePath := query.Get("source_path")
	targetPath := query.Get("target_path")
	if strings.TrimSpace(sourcePath) == "" || strings.TrimSpace(targetPath) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择来源工作区和目标工作区"))
		return
	}

	comparison, err := s.repo.CompareWorktrees(sourcePath, targetPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := merge_preview.PreviewResolved(
		s.root,
		comparison.First.Branch,
		comparison.First.Head,
		comparison.Second.Branch,
		comparison.Second.Head,
	)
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
