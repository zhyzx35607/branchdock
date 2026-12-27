package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
	"github.com/zhyzx35607/branchdock/internal/branch_rename"
	"github.com/zhyzx35607/branchdock/internal/branch_review"
	"github.com/zhyzx35607/branchdock/internal/commit_locations"
	"github.com/zhyzx35607/branchdock/internal/commit_pick"
	"github.com/zhyzx35607/branchdock/internal/commit_recovery"
	"github.com/zhyzx35607/branchdock/internal/compare_link"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/merge_preview"
	"github.com/zhyzx35607/branchdock/internal/merged_branch_cleanup"
	"github.com/zhyzx35607/branchdock/internal/patch_equivalence"
	"github.com/zhyzx35607/branchdock/internal/revert_commit"
	"github.com/zhyzx35607/branchdock/internal/stash_shelf"
	"github.com/zhyzx35607/branchdock/internal/workspace_search"
)

// New returns the local management UI and its JSON API.
func New(repo *gitrepo.Repo) http.Handler {
	h := &handler{repo: repo}
	mux := http.NewServeMux()
	mux.HandleFunc("/", h.index)
	mux.HandleFunc("/api/worktrees", h.worktrees)
	mux.HandleFunc("/api/worktrees/overlaps", h.overlaps)
	mux.HandleFunc("/api/worktrees/status", h.status)
	mux.HandleFunc("/api/worktrees/diff", h.diff)
	mux.HandleFunc("/api/worktrees/file-diff", h.fileDiff)
	mux.HandleFunc("/api/worktrees/file-history", h.fileHistory)
	mux.HandleFunc("/api/worktrees/file-history/diff", h.fileHistoryDiff)
	mux.HandleFunc("/api/worktrees/file-history/download", h.fileHistoryDownload)
	mux.HandleFunc("/api/worktrees/compare", h.compare)
	mux.HandleFunc("/api/worktrees/patch-equivalence", h.patchEquivalence)
	mux.HandleFunc("/api/worktrees/commit-locations", h.commitLocations)
	mux.HandleFunc("/api/worktrees/branches", h.reviewBranches)
	mux.HandleFunc("/api/worktrees/review/targets", h.reviewTargets)
	mux.HandleFunc("/api/worktrees/review", h.review)
	mux.HandleFunc("/api/worktrees/merge-preview", h.mergePreview)
	mux.HandleFunc("/api/worktrees/branch-diff", h.branchDiff)
	mux.HandleFunc("/api/worktrees/branch-diff/patch", h.branchDiffPatch)
	mux.HandleFunc("/api/worktrees/branch-diff/markdown", h.branchDiffMarkdown)
	mux.HandleFunc("/api/worktrees/pick/branches", h.pickBranches)
	mux.HandleFunc("/api/worktrees/pick/commits", h.pickCommits)
	mux.HandleFunc("/api/worktrees/pick/diff", h.pickPreview)
	mux.HandleFunc("/api/worktrees/pick/status", h.pickStatus)
	mux.HandleFunc("/api/worktrees/pick/apply", h.pickApply)
	mux.HandleFunc("/api/worktrees/pick/continue", h.pickContinue)
	mux.HandleFunc("/api/worktrees/pick/abort", h.pickAbort)
	mux.HandleFunc("/api/worktrees/revert/preview", h.revertPreview)
	mux.HandleFunc("/api/worktrees/revert/status", h.revertStatus)
	mux.HandleFunc("/api/worktrees/revert/apply", h.revertApply)
	mux.HandleFunc("/api/worktrees/revert/continue", h.revertContinue)
	mux.HandleFunc("/api/worktrees/revert/abort", h.revertAbort)
	mux.HandleFunc("/api/worktrees/recovery", h.recoveryCandidates)
	mux.HandleFunc("/api/worktrees/recovery/preview", h.recoveryPreview)
	mux.HandleFunc("/api/worktrees/recovery/recover", h.recoverCommit)
	mux.HandleFunc("/api/worktrees/rename", h.renameBranch)
	mux.HandleFunc("/api/worktrees/remove", h.remove)
	mux.HandleFunc("/api/branches/merged", h.mergedBranches)
	mux.HandleFunc("GET /api/stash-files", h.stashFiles)
	mux.HandleFunc("GET /api/stash-files/preview", h.stashFilePreview)
	mux.HandleFunc("GET /api/stash-files/download", h.stashFileDownload)
	mux.HandleFunc("/api/stashes", h.stashes)
	mux.HandleFunc("/api/stashes/preview", h.stashPreview)
	mux.HandleFunc("/api/stashes/apply", h.stashApply)
	mux.HandleFunc("/api/stashes/drop", h.stashDrop)
	return mux
}

type handler struct {
	repo *gitrepo.Repo
}

func (h *handler) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "仅支持 GET 请求", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, page)
}

func (h *handler) worktrees(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		worktrees, err := h.repo.List()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, worktrees)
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
		path, err := h.repo.Create(request.Branch, request.Base, request.Path, request.NewBranch)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]string{"path": path, "branch": request.Branch})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "仅支持 GET 和 POST 请求", http.StatusMethodNotAllowed)
	}
}

func (h *handler) status(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "仅支持 GET 请求", http.StatusMethodNotAllowed)
		return
	}
	result, err := h.repo.Status(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) overlaps(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	result, err := h.repo.OverlappingWorktreeChanges()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if result == nil {
		result = []gitrepo.OverlappingWorktreeFile{}
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) diff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "仅支持 GET 请求", http.StatusMethodNotAllowed)
		return
	}
	result, err := h.repo.Diff(r.URL.Query().Get("path"), r.URL.Query().Get("file"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) fileDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	worktreePath := query.Get("path")
	filePath := query.Get("file")
	area := query.Get("area")
	if strings.TrimSpace(worktreePath) == "" || strings.TrimSpace(filePath) == "" || strings.TrimSpace(area) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请提供工作区路径、文件路径和差异区域"))
		return
	}
	result, err := h.repo.WorktreeFileDiff(worktreePath, filePath, area)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) fileHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	worktreePath := query.Get("path")
	filePath := query.Get("file")
	if strings.TrimSpace(filePath) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请填写文件路径"))
		return
	}
	limit := 50
	if value := query.Get("limit"); value != "" {
		parsed, parseErr := strconv.Atoi(value)
		if parseErr != nil || parsed < 1 {
			writeError(w, http.StatusBadRequest, errors.New("历史条数必须是大于 0 的整数"))
			return
		}
		limit = parsed
		if limit > 200 {
			limit = 200
		}
	}
	status, err := h.repo.Status(worktreePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	for _, file := range status.Files {
		if file.Path == filePath && file.Untracked {
			writeJSON(w, http.StatusOK, map[string]any{
				"entries":     []gitrepo.FileHistoryEntry{},
				"untracked":   true,
				"has_history": false,
			})
			return
		}
	}
	entries, err := h.repo.FileHistory(worktreePath, filePath, limit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if entries == nil {
		entries = []gitrepo.FileHistoryEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries":     entries,
		"untracked":   false,
		"has_history": len(entries) > 0,
	})
}

func (h *handler) fileHistoryDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	worktreePath := query.Get("path")
	filePath := query.Get("file")
	commit := query.Get("commit")
	if strings.TrimSpace(filePath) == "" || strings.TrimSpace(commit) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请提供文件路径和提交 hash"))
		return
	}
	if _, err := h.repo.Status(worktreePath); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	diff, err := h.repo.CommitFileDiff(worktreePath, commit, filePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

func (h *handler) fileHistoryDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	worktreePath := query.Get("path")
	filePath := query.Get("file")
	commit := query.Get("commit")
	if strings.TrimSpace(filePath) == "" || strings.TrimSpace(commit) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请提供文件路径和提交 hash"))
		return
	}
	if _, err := h.repo.Status(worktreePath); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	historicalFile, err := h.repo.ReadFileAtCommit(worktreePath, commit, filePath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(historicalFile.Path)}))
	_, _ = w.Write(historicalFile.Data)
}

func (h *handler) compare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "仅支持 GET 请求", http.StatusMethodNotAllowed)
		return
	}
	result, err := h.repo.Compare(r.URL.Query().Get("path"), r.URL.Query().Get("target"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) patchEquivalence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	path := query.Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	source := query.Get("source")
	target := query.Get("target")
	if strings.TrimSpace(source) == "" || strings.TrimSpace(target) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择源分支和目标分支"))
		return
	}
	result, err := patch_equivalence.Compare(path, source, target)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) commitLocations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	path, err := h.commitLocationsPath(query.Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := commit_locations.Find(path, query.Get("commit"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) commitLocationsPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("工作区目录不能为空")
	}
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("工作区目录无效：%w", err)
	}
	resolvedPath, err := filepath.EvalSymlinks(absolutePath)
	if err != nil {
		return "", fmt.Errorf("无法读取工作区目录：%w", err)
	}
	worktrees, err := workspace_search.List(h.repo.Root())
	if err != nil {
		return "", fmt.Errorf("无法读取当前仓库的关联工作区：%w", err)
	}
	for _, worktree := range worktrees {
		if filepath.Clean(worktree.Path) == filepath.Clean(resolvedPath) {
			return worktree.Path, nil
		}
	}
	return "", fmt.Errorf("目录不是当前仓库已登记的工作区根目录：%s", path)
}

func (h *handler) reviewBranches(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	path := r.URL.Query().Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	branches, err := branch_review.ListBranches(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, branches)
}

func (h *handler) reviewTargets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	path := r.URL.Query().Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	targets, err := branch_review.ReviewTargets(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, targets)
}

func (h *handler) review(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	path := query.Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	scope := branch_review.Scope(query.Get("scope"))
	if scope == "" {
		scope = branch_review.ScopeCommitted
	}
	result, err := branch_review.Review(path, query.Get("base"), scope)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) mergePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	path := query.Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	source := query.Get("source")
	target := query.Get("target")
	if strings.TrimSpace(source) == "" || strings.TrimSpace(target) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择源分支和目标分支"))
		return
	}
	result, err := merge_preview.Preview(path, source, target)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) branchDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	result, err := h.compareBranchDiff(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, localizeBranchDiffError(err))
		return
	}
	response := struct {
		branch_diff.Result
		MarkdownReport string `json:"markdown_report"`
		CompareURL     string `json:"compare_url,omitempty"`
		CompareError   string `json:"compare_error,omitempty"`
	}{Result: result, MarkdownReport: branch_diff.Markdown(result)}
	if result.ComparisonMode == branch_diff.ComparisonModeExactEndpoints {
		response.CompareError = "精确端点比较暂不支持 GitHub Compare 链接。"
	} else {
		response.CompareURL, err = compare_link.CompareURL(r.URL.Query().Get("path"), result.Base, result.Target)
		if err != nil {
			response.CompareError = err.Error()
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *handler) branchDiffPatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	result, err := h.compareBranchDiff(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, localizeBranchDiffError(err))
		return
	}
	w.Header().Set("Content-Type", "text/x-patch; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="branch-diff.patch"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, result.Patch)
}

func (h *handler) branchDiffMarkdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	result, err := h.compareBranchDiff(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, localizeBranchDiffError(err))
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="branch-diff.md"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, branch_diff.Markdown(result))
}

func (h *handler) compareBranchDiff(query url.Values) (branch_diff.Result, error) {
	path := query.Get("path")
	if _, err := h.repo.Status(path); err != nil {
		return branch_diff.Result{}, err
	}
	base := query.Get("base")
	target := query.Get("target")
	comparisonRange := query.Get("range")
	if strings.TrimSpace(comparisonRange) != "" {
		if strings.TrimSpace(base) != "" || strings.TrimSpace(target) != "" {
			return branch_diff.Result{}, errors.New("请使用 range 或 base/target 参数，不要同时提供")
		}
		if strings.Contains(comparisonRange, "...") {
			return branch_diff.Result{}, errors.New("range 参数仅支持 base..target 的精确端点范围，不支持三点语法")
		}
		parts := strings.Split(comparisonRange, "..")
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" ||
			strings.TrimSpace(comparisonRange) != comparisonRange || strings.TrimSpace(parts[0]) != parts[0] || strings.TrimSpace(parts[1]) != parts[1] {
			return branch_diff.Result{}, errors.New("range 格式无效，请使用 base..target")
		}
		return branch_diff.CompareRefs(path, parts[0], parts[1])
	}
	if strings.TrimSpace(base) == "" || strings.TrimSpace(target) == "" {
		return branch_diff.Result{}, errors.New("请选择基准端点和目标端点，或填写 base..target 范围")
	}
	result, err := branch_diff.Compare(path, base, target)
	if err == nil || (!strings.HasPrefix(err.Error(), "invalid base branch:") && !strings.HasPrefix(err.Error(), "invalid target branch:")) {
		return result, err
	}
	return branch_diff.CompareRefs(path, base, target)
}

func localizeBranchDiffError(err error) error {
	message := err.Error()
	switch {
	case strings.HasPrefix(message, "请选择基准端点和目标端点"),
		strings.HasPrefix(message, "请使用 range 或 base/target 参数"),
		strings.HasPrefix(message, "range 格式无效"),
		strings.HasPrefix(message, "range 参数仅支持"):
		return err
	case strings.HasPrefix(message, "invalid base ref:"):
		return errors.New("基准端点不存在或无法解析为提交，请检查 ref 或提交 ID。")
	case strings.HasPrefix(message, "invalid target ref:"):
		return errors.New("目标端点不存在或无法解析为提交，请检查 ref 或提交 ID。")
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

func (h *handler) pickBranches(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	path := r.URL.Query().Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	branches, err := commit_pick.ListBranches(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, branches)
}

func (h *handler) pickCommits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	path := query.Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	commits, err := commit_pick.ListCommits(path, query.Get("branch"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, commits)
}

func (h *handler) pickPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	path := query.Get("path")
	branch := query.Get("branch")
	hash := query.Get("hash")
	if strings.TrimSpace(branch) == "" || strings.TrimSpace(hash) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请提供来源分支和提交 hash"))
		return
	}
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	preview, err := commit_pick.Preview(path, branch, hash)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *handler) pickStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	path := r.URL.Query().Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := commit_pick.Status(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) pickApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST 请求"))
		return
	}
	var request struct {
		Path   string `json:"path"`
		Branch string `json:"branch"`
		Hash   string `json:"hash"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if _, err := h.repo.Status(request.Path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := commit_pick.Pick(request.Path, request.Branch, request.Hash)
	if err != nil {
		if result.Pending || result.Conflict || len(result.ConflictFiles) > 0 {
			writeJSON(w, http.StatusConflict, result)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if result.Pending || result.Conflict {
		writeJSON(w, http.StatusConflict, result)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) pickContinue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST 请求"))
		return
	}
	var request struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if _, err := h.repo.Status(request.Path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := commit_pick.Continue(request.Path)
	if err != nil {
		if result.Pending || result.Conflict || len(result.ConflictFiles) > 0 {
			writeJSON(w, http.StatusConflict, result)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if result.Pending || result.Conflict {
		writeJSON(w, http.StatusConflict, result)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) pickAbort(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST 请求"))
		return
	}
	var request struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if _, err := h.repo.Status(request.Path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := commit_pick.Abort(request.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) revertPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	path := query.Get("path")
	hash := query.Get("hash")
	if strings.TrimSpace(hash) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请提供提交 hash"))
		return
	}
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	preview, err := revert_commit.Preview(path, hash)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *handler) revertStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	path := r.URL.Query().Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := revert_commit.Status(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) revertApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST 请求"))
		return
	}
	var request struct {
		Path string `json:"path"`
		Hash string `json:"hash"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(request.Hash) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请提供提交 hash"))
		return
	}
	if _, err := h.repo.Status(request.Path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	status, err := revert_commit.Status(request.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if status.Pending {
		writeJSON(w, http.StatusOK, status)
		return
	}
	result, err := revert_commit.Apply(request.Path, request.Hash)
	if err != nil {
		if result.Pending || result.Conflict || len(result.ConflictFiles) > 0 {
			writeJSON(w, http.StatusOK, result)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if result.Pending || result.Conflict {
		writeJSON(w, http.StatusOK, result)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) revertContinue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST 请求"))
		return
	}
	var request struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if _, err := h.repo.Status(request.Path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := revert_commit.Continue(request.Path)
	if err != nil {
		if result.Pending || result.Conflict || len(result.ConflictFiles) > 0 {
			writeJSON(w, http.StatusOK, result)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if result.Pending || result.Conflict {
		writeJSON(w, http.StatusOK, result)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) revertAbort(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST 请求"))
		return
	}
	var request struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if _, err := h.repo.Status(request.Path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := revert_commit.Abort(request.Path)
	if err != nil {
		if result.Pending || result.Conflict || len(result.ConflictFiles) > 0 {
			writeJSON(w, http.StatusConflict, result)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) recoveryCandidates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	path := r.URL.Query().Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	candidates, err := commit_recovery.List(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, candidates)
}

func (h *handler) recoveryPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 请求"))
		return
	}
	query := r.URL.Query()
	path := query.Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	preview, err := commit_recovery.Preview(path, query.Get("hash"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *handler) recoverCommit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST 请求"))
		return
	}
	var request struct {
		Path   string `json:"path"`
		Hash   string `json:"hash"`
		Branch string `json:"branch"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if _, err := h.repo.Status(request.Path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(request.Branch) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请填写新分支名称"))
		return
	}
	result, err := commit_recovery.Recover(request.Path, request.Hash, request.Branch)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) remove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "仅支持 POST 请求", http.StatusMethodNotAllowed)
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
	if err := h.repo.Remove(request.Path, request.Confirmed); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *handler) renameBranch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST 请求"))
		return
	}
	var request struct {
		Path      string `json:"path"`
		NewBranch string `json:"new_branch"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if _, err := h.repo.Status(request.Path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := branch_rename.Rename(request.Path, request.NewBranch)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) mergedBranches(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/branches/merged" {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		query := r.URL.Query()
		path := query.Get("path")
		if _, err := h.repo.Status(path); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		branches, err := merged_branch_cleanup.List(path, query.Get("target"), merged_branch_cleanup.Options{
			SkipCurrent:       query.Get("skip_current") == "true",
			SkipProtected:     query.Get("skip_protected") == "true",
			ProtectedBranches: query["protected_branches"],
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, branches)
	case http.MethodPost:
		var request struct {
			Path              string   `json:"path"`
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
		if _, err := h.repo.Status(request.Path); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		for _, branch := range request.Branches {
			if strings.TrimSpace(branch) == "" {
				writeError(w, http.StatusBadRequest, errors.New("请选择有效的本地分支"))
				return
			}
		}
		result, err := merged_branch_cleanup.Delete(request.Path, request.Target, request.Branches, merged_branch_cleanup.Options{
			SkipCurrent:       request.SkipCurrent,
			SkipProtected:     request.SkipProtected,
			ProtectedBranches: request.ProtectedBranches,
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET 和 POST 请求"))
	}
}

func (h *handler) stashes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		result, err := stash_shelf.List(h.repo.Root())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	case http.MethodPost:
		var request struct {
			Path             string `json:"path"`
			Message          string `json:"message"`
			IncludeUntracked bool   `json:"include_untracked"`
		}
		if err := decodeJSON(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if _, err := h.repo.Status(request.Path); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		result, err := stash_shelf.Save(request.Path, request.Message, request.IncludeUntracked)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, result)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "仅支持 GET 和 POST 请求", http.StatusMethodNotAllowed)
	}
}

func (h *handler) stashPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "仅支持 GET 请求", http.StatusMethodNotAllowed)
		return
	}
	path := r.URL.Query().Get("path")
	if _, err := h.repo.Status(path); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := stash_shelf.Preview(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		stash_shelf.WorktreePreview
		Repository string `json:"repository"`
	}{WorktreePreview: result, Repository: h.repo.Root()})
}

func (h *handler) stashApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "仅支持 POST 请求", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Ref  string `json:"ref"`
		OID  string `json:"oid"`
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var result stash_shelf.ApplyResult
	var err error
	if request.OID != "" {
		result, err = stash_shelf.ApplyWithOID(h.repo.Root(), request.Ref, request.OID, request.Path)
	} else {
		result, err = stash_shelf.Apply(h.repo.Root(), request.Ref, request.Path)
	}
	if err != nil {
		if result.Conflict || len(result.ConflictFiles) != 0 {
			writeJSON(w, http.StatusConflict, result)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if result.Conflict {
		writeJSON(w, http.StatusConflict, result)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) stashDrop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "仅支持 POST 请求", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Ref string `json:"ref"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := stash_shelf.Drop(h.repo.Root(), request.Ref); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func decodeJSON(r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := decoder.Decode(target); err != nil {
		return errors.New("请求内容不是有效的 JSON")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

const page = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width,initial-scale=1">
  <link rel="icon" href="data:,">
  <title>Branchdock · Git 并行工作区</title>
  <style>
    :root { color-scheme: light; font-family: Inter, "Noto Sans SC", "Microsoft YaHei", sans-serif; color: #1e293b; background: #f4f6f8; }
    * { box-sizing: border-box; }
    body { margin: 0; }
    header { padding: 28px max(24px, calc((100% - 1120px) / 2)); background: #152a3a; color: #f8fafc; }
    header h1 { margin: 0; font-size: 24px; letter-spacing: -.02em; }
    header p { margin: 8px 0 0; color: #cbd5e1; font-size: 14px; }
    main { width: min(1120px, calc(100% - 32px)); margin: 28px auto 64px; }
    section { background: white; border: 1px solid #dce3e8; border-radius: 10px; padding: 22px; margin-bottom: 18px; box-shadow: 0 2px 8px #0f172a08; }
    h2 { margin: 0 0 16px; font-size: 18px; }
    .grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
    label { display: grid; gap: 6px; color: #475569; font-size: 13px; }
    input, select, textarea { width: 100%; min-height: 40px; border: 1px solid #cbd5e1; border-radius: 6px; padding: 8px 10px; color: #172033; font: inherit; background: white; }
    input:focus, select:focus, textarea:focus, button:focus-visible { outline: 3px solid #7dd3fc; outline-offset: 1px; }
    .mode { display: flex; gap: 18px; margin: 14px 0; }
    .mode label { display: flex; align-items: center; gap: 7px; }
    .mode input { width: auto; min-height: auto; }
    button { min-height: 36px; padding: 7px 12px; border: 1px solid #cbd5e1; border-radius: 6px; background: #fff; color: #1e293b; font: inherit; cursor: pointer; }
    button:hover { background: #f1f5f9; }
    button.primary { background: #176b87; border-color: #176b87; color: white; }
    button.primary:hover { background: #11566e; }
    button.danger { color: #b42318; border-color: #fecaca; }
    .form-actions { display: flex; align-items: center; gap: 12px; margin-top: 14px; }
    .hint, .muted { color: #64748b; font-size: 13px; }
    .notice { margin: 12px 0 0; color: #475569; font-size: 13px; line-height: 1.6; }
    .message { margin: 12px 0 0; font-size: 14px; white-space: pre-wrap; }
    .message.error { color: #b42318; }
    .message.success { color: #137547; }
    .worktree { border-top: 1px solid #e2e8f0; padding: 16px 0; }
    .worktree:first-child { border-top: 0; padding-top: 0; }
    .worktree-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; }
    .worktree-title { margin: 0 0 5px; font-weight: 650; }
    code, pre { font-family: "IBM Plex Mono", ui-monospace, SFMono-Regular, Consolas, monospace; }
    .path { color: #64748b; font-size: 12px; word-break: break-all; }
    .meta { display: flex; flex-wrap: wrap; gap: 8px 16px; margin: 9px 0 12px; color: #64748b; font-size: 12px; }
    .actions { display: flex; flex-wrap: wrap; gap: 8px; }
    .sync-readiness { margin: 12px 0; padding: 12px; border: 1px solid #dce3e8; border-radius: 6px; background: #f8fafc; }
    .sync-readiness p { margin: 0 0 8px; }
    .sync-readiness summary { margin-top: 8px; cursor: pointer; font-size: 13px; }
    .sync-readiness pre { padding: 10px; white-space: pre-wrap; overflow-wrap: anywhere; background: #f1f5f9; font-size: 12px; }
    .detail { margin-top: 18px; padding-top: 16px; border-top: 1px solid #e2e8f0; }
    .detail h3 { margin: 0 0 12px; font-size: 15px; }
    .file-row { display: flex; justify-content: space-between; align-items: center; gap: 12px; padding: 8px 0; border-top: 1px solid #f1f5f9; font-size: 13px; }
    .file-row code { word-break: break-all; }
    .target-form { display: flex; gap: 8px; max-width: 520px; margin-bottom: 14px; }
    .target-form input { flex: 1; }
    .target-form select { flex: 1; min-width: 0; }
    .review-controls { display: grid; grid-template-columns: minmax(220px, 1fr) auto auto; align-items: end; gap: 12px; margin: 14px 0; }
    .scope-choice { display: flex; gap: 12px; min-height: 40px; align-items: center; }
    .scope-choice label { display: flex; align-items: center; gap: 5px; white-space: nowrap; color: #475569; font-size: 13px; }
    .scope-choice input { width: auto; min-height: auto; }
    .review-summary { display: flex; flex-wrap: wrap; gap: 8px 16px; margin: 12px 0; color: #475569; font-size: 13px; }
    .review-filter { display: flex; align-items: end; gap: 8px; margin: 8px 0 12px; }
    .review-file { display: flex; justify-content: space-between; align-items: center; gap: 12px; padding: 8px 0; border-top: 1px solid #f1f5f9; font-size: 13px; }
    .review-file button { flex: 0 0 auto; }
    .review-diff { overflow: auto; padding: 10px 0; border: 1px solid #e2e8f0; border-radius: 6px; background: #f8fafc; font: 12px/1.55 ui-monospace, SFMono-Regular, Consolas, monospace; }
    .diff-line { display: flex; min-width: max-content; padding: 0 10px; white-space: pre; }
    .diff-line.add { color: #067647; background: #ecfdf3; }
    .diff-line.delete { color: #b42318; background: #fef3f2; }
    .diff-line.hunk { color: #175cd3; background: #eff8ff; }
    .diff-line.meta { color: #667085; }
    .diff-mark { width: 18px; flex: 0 0 18px; color: #98a2b3; user-select: none; }
    .commit { padding: 8px 0; border-top: 1px solid #f1f5f9; font-size: 13px; }
    .commit code { color: #64748b; margin-right: 8px; }
    .pick-card { border-top: 1px solid #e2e8f0; padding: 14px 0; }
    .pick-card h4 { margin: 0 0 6px; font-size: 14px; }
    .pick-card .pick-meta { color: #64748b; font-size: 12px; }
    .pick-card ul { margin: 8px 0; padding-left: 22px; color: #475569; font-size: 13px; }
    .recovery-candidate { border-top: 1px solid #e2e8f0; padding: 14px 0; }
    .recovery-candidate h4 { margin: 0 0 6px; font-size: 14px; }
    .recovery-meta { display: flex; flex-wrap: wrap; gap: 6px 14px; margin: 8px 0; color: #64748b; font-size: 12px; }
    .recovery-badge { display: inline-block; padding: 2px 7px; border-radius: 999px; background: #fffaeb; color: #b54708; font-size: 11px; }
    .recovery-files { margin: 12px 0; }
    .commit-locations-groups { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 16px; margin-top: 16px; }
    .commit-locations-groups h3 { font-size: 15px; }
    .commit-locations-groups ul { padding-left: 20px; }
    .commit-locations-groups li { margin: 8px 0; overflow-wrap: anywhere; }
    #commit-locations-resolved { overflow-wrap: anywhere; }
    pre { overflow: auto; padding: 12px; border-radius: 6px; background: #f1f5f9; font-size: 12px; line-height: 1.55; white-space: pre; }
    .binary { display: inline-block; padding: 9px 12px; border-radius: 5px; color: #475569; background: #f1f5f9; font-size: 13px; }
    .stash-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; }
    .stash-card { border-top: 1px solid #e2e8f0; padding: 14px 0; }
    .stash-card:first-child { border-top: 0; }
    .stash-card h4 { margin: 0 0 5px; font-size: 14px; }
    .stash-files { margin: 8px 0; }
    .stash-files summary, .preview-file summary { cursor: pointer; color: #176b87; font-size: 13px; }
    .preview-file { padding: 6px 0; border-top: 1px solid #f1f5f9; }
    .stash-controls { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 10px; }
    #stash-apply-confirmation { overflow-wrap: anywhere; }
    #stash-apply-confirmation dl { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 6px 12px; font-size: 13px; }
    #stash-apply-confirmation dt { color: #64748b; }
    #stash-apply-confirmation dd { margin: 0; }
    #stash-apply-confirmation pre { max-height: 260px; }
    #stash-file-search { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: end; gap: 8px; max-width: 560px; }
    #stash-file-results { overflow-wrap: anywhere; }
    #stash-file-results pre { max-height: 360px; }
    .stash-file-card { border-top: 1px solid #e2e8f0; padding: 14px 0; }
    .stash-file-card:first-child { border-top: 0; }
    .stash-file-card h4 { margin: 0 0 5px; font-size: 14px; }
    .stash-file-meta { margin: 6px 0 10px; color: #64748b; font-size: 12px; }
    .stash-file-controls { display: flex; flex-wrap: wrap; align-items: end; gap: 8px; }
    .stash-file-controls label { min-width: 200px; max-width: 360px; }
    .stash-file-controls select { width: 100%; }
    .stash-file-controls a[data-stash-file-download] { display: inline-block; min-height: 36px; box-sizing: border-box; padding: 7px 12px; border: 1px solid #cbd5e1; border-radius: 6px; background: #fff; color: #1e293b; text-decoration: none; }
    .stash-file-controls a[data-stash-file-download]:hover { background: #f1f5f9; }
    .stash-file-controls a[data-stash-file-download][hidden] { display: none; }
    #stash-file-preview { margin-top: 14px; }
    #stash-file-preview pre { max-height: 360px; }
    .merged-controls { display: grid; grid-template-columns: minmax(220px, 1fr) auto auto; align-items: end; gap: 12px; margin: 14px 0; }
    .merged-options { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; margin: 12px 0; }
    .merged-options label { display: flex; align-items: center; gap: 6px; }
    .merged-options input, .merged-select-all input, .merged-branch-select { width: auto; min-height: auto; }
    .merged-actions { display: flex; flex-wrap: wrap; gap: 8px; margin: 12px 0; }
    .merged-branch { border-top: 1px solid #e2e8f0; padding: 14px 0; }
    .merged-branch:first-child { border-top: 0; }
    .merged-branch-head { display: flex; align-items: flex-start; gap: 12px; }
    .merged-branch-select { margin-top: 3px; flex: 0 0 auto; }
    .merged-branch-content { min-width: 0; flex: 1; }
    .merged-branch-title { margin: 0 0 5px; font-weight: 650; word-break: break-word; }
    .merged-branch-meta { display: flex; flex-wrap: wrap; gap: 6px 14px; margin: 8px 0; color: #64748b; font-size: 12px; }
    .merged-badge { display: inline-block; padding: 2px 7px; border-radius: 999px; background: #f1f5f9; color: #475569; font-size: 11px; }
    .merged-badge.safe { background: #ecfdf3; color: #067647; }
    .merged-badge.warn { background: #fffaeb; color: #b54708; }
    .merged-branch-reason { margin: 7px 0 0; color: #b42318; font-size: 12px; }
    .merged-branch .actions { flex: 0 0 auto; }
    .merged-preview-stage { margin-top: 20px; padding-top: 18px; border-top: 2px solid #cbd5e1; }
    .merged-preview-stage h3 { margin: 0 0 8px; font-size: 16px; }
    .merged-preview-branch { border-top: 1px solid #e2e8f0; padding: 14px 0; }
    .merged-preview-branch:first-child { border-top: 0; }
    .merged-preview-branch .actions { margin-top: 10px; }
    .patch-equivalence-controls { display: grid; grid-template-columns: minmax(180px, 1fr) auto minmax(180px, 1fr) auto; align-items: end; gap: 12px; margin: 14px 0; }
    .patch-direction { margin: 10px 0; color: #475569; font-size: 14px; }
    .patch-summary { display: flex; flex-wrap: wrap; gap: 8px; margin: 12px 0; }
    .patch-filter { min-height: 32px; padding: 5px 10px; font-size: 12px; }
    .patch-filter[aria-pressed="true"] { border-color: #176b87; background: #e6f4f8; color: #11566e; }
    .patch-commit { border-top: 1px solid #e2e8f0; padding: 14px 0; }
    .patch-commit h4 { margin: 0 0 6px; font-size: 14px; font-weight: 600; }
    .patch-commit-meta { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 12px; margin: 7px 0; color: #64748b; font-size: 12px; }
    .patch-status { display: inline-block; padding: 2px 7px; border-radius: 999px; background: #f1f5f9; color: #475569; font-size: 11px; }
    .patch-status.pending { background: #fffaeb; color: #b54708; }
    .patch-status.equivalent { background: #ecfdf3; color: #067647; }
    .patch-reason { margin: 6px 0; color: #475569; font-size: 13px; line-height: 1.55; }
    .patch-diff { margin-top: 8px; }
    .patch-diff summary { cursor: pointer; color: #176b87; font-size: 13px; }
    .patch-diff pre { margin-bottom: 0; }
    .merge-preview-controls { display: grid; grid-template-columns: minmax(180px, 1fr) auto minmax(180px, 1fr) auto; align-items: end; gap: 12px; margin: 14px 0; }
    .branch-diff-controls { display: grid; grid-template-columns: repeat(2, minmax(180px, 1fr)) minmax(240px, 1.4fr) auto; align-items: end; gap: 12px; margin: 14px 0; }
    .merge-direction { margin: 10px 0; color: #475569; font-size: 14px; }
    .merge-file { display: flex; justify-content: space-between; gap: 12px; padding: 8px 0; border-top: 1px solid #f1f5f9; font-size: 13px; }
    .merge-file code { word-break: break-all; }
    .branch-diff-summary { display: flex; flex-wrap: wrap; gap: 8px 16px; margin: 12px 0; color: #475569; font-size: 13px; }
    .branch-diff-compare-link { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin: 12px 0; overflow-wrap: anywhere; }
    .branch-diff-compare-link a { color: #176b87; }
    .branch-diff-commits { margin: 12px 0; }
    .branch-diff-commits h4 { margin-bottom: 4px; }
    .branch-diff-commits ul { margin: 4px 0; padding-left: 24px; }
    .branch-diff-commits li { overflow-wrap: anywhere; }
    .branch-diff-file-detail { border-top: 1px solid #f1f5f9; }
    .branch-diff-file-detail summary { display: flex; justify-content: space-between; gap: 12px; padding: 8px 0; cursor: pointer; font-size: 13px; }
    .branch-diff-file-detail summary code { word-break: break-all; }
    .branch-diff-file-detail pre { max-height: 560px; margin: 0 0 10px; }
    .branch-diff-patch pre { max-height: 560px; margin-bottom: 0; }
    .branch-diff-download { display: inline-block; margin: 8px 0; color: #176b87; }
    .branch-diff-download[hidden] { display: none; }
    .merge-conflict { margin-top: 10px; padding-top: 10px; border-top: 1px solid #e2e8f0; }
    .merge-conflict summary { cursor: pointer; color: #b42318; font-size: 13px; }
    .merge-conflict h4 { margin: 12px 0 6px; font-size: 13px; }
    .merge-conflict pre { margin: 0; }
    .file-history-controls { display: grid; grid-template-columns: minmax(180px, 1fr) minmax(220px, 1.5fr) auto; align-items: end; gap: 12px; }
    .file-history-list { list-style: none; margin: 12px 0 0; padding: 0; }
    .file-history-entry { border-top: 1px solid #e2e8f0; padding: 10px 0; }
    .file-history-entry button { width: 100%; text-align: left; }
    .file-history-entry button[aria-pressed="true"] { border-color: #176b87; background: #e6f4f8; }
    .file-history-entry-title { display: block; font-weight: 600; }
    .file-history-entry-meta { display: flex; flex-wrap: wrap; gap: 4px 12px; margin-top: 5px; color: #64748b; font-size: 12px; }
    .file-history-entry-path { margin: 5px 0 0; color: #64748b; font-size: 12px; }
    .file-history-diff { margin-top: 14px; }
    .file-history-diff pre { max-height: 560px; margin-bottom: 0; }
    .file-history-revert { margin-top: 14px; }
    .file-history-revert h4 { margin: 0 0 8px; }
    .file-history-revert-files { margin: 8px 0; padding-left: 24px; }
    .file-history-revert pre { max-height: 560px; }
    @media (max-width: 680px) { .grid { grid-template-columns: 1fr; } .worktree-head { display: block; } .actions { margin-top: 12px; } section { padding: 17px; } }
    @media (max-width: 680px) { .merged-controls { grid-template-columns: 1fr; } .merged-branch-head { flex-wrap: wrap; } .merged-branch .actions { width: 100%; margin-left: 28px; } }
    @media (max-width: 680px) { .patch-equivalence-controls { grid-template-columns: 1fr; } }
    @media (max-width: 680px) { .merge-preview-controls { grid-template-columns: 1fr; } }
    @media (max-width: 680px) { .branch-diff-controls { grid-template-columns: 1fr; } }
    @media (max-width: 680px) { .file-history-controls { grid-template-columns: 1fr; } }
  </style>
</head>
<body>
  <header>
    <h1>Branchdock</h1>
    <p>在本机管理 Git 并行开发工作区</p>
  </header>
  <main>
    <section>
      <h2>创建工作区</h2>
      <form id="create-form">
        <div class="grid">
          <label>分支名称<input name="branch" list="create-branches" required autocomplete="off" placeholder="输入新名称或选择已有分支"></label>
          <label>基准分支或提交<input name="base" list="create-branches" placeholder="留空使用当前 HEAD"></label>
        </div>
        <datalist id="create-branches"></datalist>
        <div class="mode">
          <label><input type="radio" name="mode" value="new" checked> 从基准新建分支</label>
          <label><input type="radio" name="mode" value="existing"> 使用已有分支</label>
        </div>
        <label>工作区目录（可选）<input name="path" placeholder="留空时自动放在仓库旁的 branchdock-worktrees 目录"></label>
        <div class="form-actions"><button class="primary" type="submit">创建工作区</button><span class="hint">已有分支必须未被其他工作区占用</span></div>
      </form>
      <p class="notice">目标目录必须不存在且位于现有工作区之外；创建时不会覆盖已有目录。</p>
      <p class="notice">移除操作只清理工作区目录，不会删除 Git 分支。含未提交改动的工作区不能移除。</p>
      <div id="create-message" class="message" role="status"></div>
    </section>
    <section>
      <h2>Git 工作区</h2>
      <div id="worktrees"><p class="muted">正在读取工作区…</p></div>
      <div id="worktree-overlaps">
        <h3>未提交改动路径重叠</h3>
        <p class="notice">这里只提示多个工作区中相同的未提交改动路径，不代表 Git 合并冲突预测。</p>
        <p class="muted">正在读取重叠路径…</p>
      </div>
      <div id="worktree-overlap-diff" aria-live="polite"></div>
    </section>
    <section id="file-history-section">
      <h2>文件历史</h2>
      <form id="file-history-form">
        <div class="file-history-controls">
          <label>工作区<select id="file-history-worktree" aria-label="文件历史工作区"></select></label>
          <label>文件路径<input id="file-history-file" name="file" list="file-history-paths" required autocomplete="off" placeholder="输入仓库相对路径"></label>
          <datalist id="file-history-paths"></datalist>
          <button class="primary" type="submit">查看历史</button>
        </div>
      </form>
      <p class="notice">可输入任意仓库相对路径，也可从当前改动文件中选择。重命名记录会显示原路径和新路径。</p>
      <div id="file-history-message" class="message" role="status"></div>
      <ol id="file-history-entries" class="file-history-list" aria-live="polite"></ol>
      <div id="file-history-diff" aria-live="polite"></div>
    </section>
    <section id="merged-cleanup-section">
      <h2>清理已合并的本地分支</h2>
      <p class="notice">仅显示本地分支，并会在删除前重新检查合并状态。当前工作分支始终不能删除；其他工作区正在使用的分支、含未提交改动或未推送提交的分支也会保留。</p>
      <div class="merged-controls">
        <label>合并目标分支<select id="merged-target" aria-label="合并目标分支"><option>正在读取本地分支…</option></select></label>
        <button type="button" id="refresh-merged-branches">刷新分支</button>
        <button type="button" id="preview-selected-branches" class="primary" disabled>预览所选分支</button>
      </div>
      <div class="merged-options">
        <label><input type="checkbox" id="skip-current-branch" checked> 跳过当前分支（当前工作分支始终不能删除）</label>
        <label><input type="checkbox" id="skip-protected-branches" checked> 跳过受保护分支</label>
      </div>
      <div class="merged-actions">
        <button type="button" id="select-deletable-branches">全选可删除分支</button>
        <button type="button" id="clear-branch-selection">清除选择</button>
      </div>
      <div id="merged-branches" aria-live="polite"><p class="muted">正在读取本地分支…</p></div>
      <div id="merged-preview-stage" class="merged-preview-stage" hidden>
        <h3>删除预览（只读）</h3>
        <p class="notice">预览只展示当前检查结果，不会修改仓库，也不会调用删除接口。只有对单个分支点击“删除此分支”并再次确认后，才会请求删除。</p>
        <div id="merged-branch-preview" aria-live="polite"></div>
        <div class="actions"><button type="button" id="close-merged-preview">返回分支列表</button></div>
      </div>
      <div id="merged-cleanup-message" class="message" role="status"></div>
    </section>
    <section id="stash-section">
      <h2>Git 暂存架</h2>
      <p class="notice">此处管理暂存改动（git stash）；恢复前会再次核对仓库、暂存条目、目标工作区和当前改动。</p>
      <p class="notice">先预览当前工作区的已暂存、未暂存和未跟踪文件，再写备注保存。应用暂存会保留原条目。</p>
      <label>操作工作区<select id="stash-worktree" aria-label="操作工作区"></select></label>
      <div class="detail">
        <div class="stash-head"><h3>当前改动预览</h3><button type="button" id="refresh-stash-preview">刷新预览</button></div>
        <div id="stash-preview"><p class="muted">请选择工作区以查看改动。</p></div>
        <form id="stash-form">
          <label>暂存备注<input name="message" required maxlength="200" placeholder="例如：先处理线上问题，稍后继续这个功能"></label>
          <div class="mode"><label><input type="checkbox" name="include_untracked"> 同时收纳未跟踪文件</label></div>
          <div class="form-actions"><button class="primary" type="submit">保存到暂存架</button></div>
        </form>
        <div id="stash-message" class="message" role="status"></div>
      </div>
      <div class="detail">
        <div class="stash-head"><h3>仓库中的暂存</h3><button type="button" id="refresh-stashes">刷新列表</button></div>
        <div id="stash-list"><p class="muted">正在读取 Git 暂存列表…</p></div>
        <div id="stash-apply-confirmation" class="detail" hidden aria-live="polite"></div>
      </div>
    </section>
    <section id="details-section" hidden>
      <div id="details"></div>
    </section>
    <section id="patch-equivalence-section" hidden>
      <div id="patch-equivalence"></div>
    </section>
    <section id="commit-locations-section" hidden>
      <div class="stash-head"><h2>提交去向</h2><button type="button" id="close-commit-locations">关闭查询</button></div>
      <p id="commit-locations-path" class="path"></p>
      <p class="notice">只读查询：根据 Git 祖先关系，仅列出已包含此提交的本地分支、远端跟踪分支和标签；未包含的分支不在列表中。cherry-pick 产生不同 hash，即使补丁相同也不视为包含。远端结果仅来自本地缓存，不联网或 fetch，不切换分支、不修改仓库。</p>
      <form id="commit-locations-form" class="target-form"><label>提交 hash<input id="commit-locations-commit" name="commit" required autocomplete="off" placeholder="输入完整或缩写提交 hash"></label><button type="submit" class="primary">查询去向</button></form>
      <div id="commit-locations-message" class="message" role="status"></div>
      <div id="commit-locations-result" aria-live="polite"></div>
    </section>
  </main>
  <script>
    const worktreesEl = document.getElementById('worktrees');
    const worktreeOverlapsEl = document.getElementById('worktree-overlaps');
    const worktreeOverlapDiffEl = document.getElementById('worktree-overlap-diff');
    const detailsSection = document.getElementById('details-section');
    const detailsEl = document.getElementById('details');
    const patchEquivalenceSection = document.getElementById('patch-equivalence-section');
    const patchEquivalenceEl = document.getElementById('patch-equivalence');
    const commitLocationsSection = document.getElementById('commit-locations-section');
    const commitLocationsForm = document.getElementById('commit-locations-form');
    const commitLocationsMessage = document.getElementById('commit-locations-message');
    const commitLocationsResult = document.getElementById('commit-locations-result');
    const stashWorktree = document.getElementById('stash-worktree');
    const fileHistoryWorktree = document.getElementById('file-history-worktree');
    const fileHistoryFile = document.getElementById('file-history-file');
    const fileHistoryForm = document.getElementById('file-history-form');
    const fileHistoryMessage = document.getElementById('file-history-message');
    const fileHistoryEntriesEl = document.getElementById('file-history-entries');
    const fileHistoryDiffEl = document.getElementById('file-history-diff');
    const fileHistoryPaths = document.getElementById('file-history-paths');
    const stashPreviewEl = document.getElementById('stash-preview');
    const stashListEl = document.getElementById('stash-list');
    const stashApplyConfirmationEl = document.getElementById('stash-apply-confirmation');
    const stashMessage = document.getElementById('stash-message');
    const createMessage = document.getElementById('create-message');
    const createForm = document.getElementById('create-form');
    const baseInput = createForm.elements.base;
    const createBranches = document.getElementById('create-branches');
    const mergedBranchesEl = document.getElementById('merged-branches');
    const mergedTarget = document.getElementById('merged-target');
    const mergedMessage = document.getElementById('merged-cleanup-message');
    const skipCurrentBranch = document.getElementById('skip-current-branch');
    const skipProtectedBranches = document.getElementById('skip-protected-branches');
    const refreshMergedButton = document.getElementById('refresh-merged-branches');
    const previewSelectedBranchesButton = document.getElementById('preview-selected-branches');
    const selectDeletableBranchesButton = document.getElementById('select-deletable-branches');
    const clearBranchSelectionButton = document.getElementById('clear-branch-selection');
    const mergedPreviewStage = document.getElementById('merged-preview-stage');
    const mergedBranchPreviewEl = document.getElementById('merged-branch-preview');
    const closeMergedPreviewButton = document.getElementById('close-merged-preview');
    let worktrees = [];
    let worktreeOverlaps = [];
    let worktreeOverlapDiffRequestID = 0;
    let selectedPath = '';
    let stashes = [];
    let stashPreviewRequestID = 0;
    let stashApplyRequestID = 0;
    let pendingStashApply = null;
    let mergedPath = '';
    let mergedBranches = [];
    let mergedPreviewBranches = [];
    let selectedMergedBranches = new Set();
    let mergedRequestID = 0;
    let mergedTargetRequestID = 0;
    let mergedBusy = false;
    let detailsRequestID = 0;
    let reviewRequestID = 0;
    let mergePreviewRequestID = 0;
    let branchDiffRequestID = 0;
    let patchEquivalenceRequestID = 0;
    let pickListRequestID = 0;
    let pickPreviewRequestID = 0;
    let stashFileSearchRequestID = 0;
    let stashFilePreviewRequestID = 0;
    let commitLocationsRequestID = 0;
    let fileHistoryRequestID = 0;
    let fileHistoryDiffRequestID = 0;
    let fileHistoryChoicesRequestID = 0;
    let fileHistoryRevertRequestID = 0;
    let fileHistoryEntries = [];

    async function showCommitLocations(path, commit) {
      commitLocationsSection.dataset.path = path;
      commitLocationsSection.hidden = false;
      document.getElementById('commit-locations-path').textContent = path;
      commitLocationsForm.elements.commit.value = commit || '';
      commitLocationsResult.innerHTML = '';
      commitLocationsMessage.className = 'message';
      commitLocationsMessage.textContent = '输入提交 hash 后查询，或从提交详情点击“查看提交去向”。';
      commitLocationsRequestID++;
      commitLocationsSection.scrollIntoView({behavior:'smooth', block:'start'});
      if (commit) await loadCommitLocations();
      else commitLocationsForm.elements.commit.focus();
    }

    async function loadCommitLocations() {
      const requestID = ++commitLocationsRequestID;
      const path = commitLocationsSection.dataset.path;
      const commit = commitLocationsForm.elements.commit.value.trim();
      commitLocationsResult.innerHTML = '';
      commitLocationsMessage.className = 'message';
      if (!commit) {
        commitLocationsMessage.className = 'message error';
        commitLocationsMessage.textContent = '请填写提交 hash。';
        return;
      }
      commitLocationsMessage.textContent = '正在查询提交去向…';
      try {
        const result = await api('/api/worktrees/commit-locations?' + new URLSearchParams({path, commit}));
        if (requestID !== commitLocationsRequestID) return;
        const localBranches = result.local_branches || [];
        const remoteBranches = result.remote_branches || [];
        const tags = result.tags || [];
        const localRows = localBranches.map(branch => '<li data-commit-location-kind="local"><code>' + escapeHTML(branch.name) + '</code>' + (branch.worktree_paths || []).map(worktreePath => '<div class="path" data-commit-location-worktree>工作树目录：' + escapeHTML(worktreePath) + '</div>').join('') + '</li>').join('');
        const remoteRows = remoteBranches.map(branch => '<li data-commit-location-kind="remote"><code>' + escapeHTML(branch.name) + '</code></li>').join('');
        const tagRows = tags.map(tag => '<li data-commit-location-kind="tag"><code>' + escapeHTML(tag) + '</code></li>').join('');
        commitLocationsMessage.textContent = localBranches.length + remoteBranches.length + tags.length ? '查询完成；以下引用已包含此提交。' : '没有任何本地分支、远端跟踪分支或标签包含此提交。';
        commitLocationsResult.innerHTML = '<p id="commit-locations-resolved">已确认提交：<code>' + escapeHTML(result.commit) + '</code></p><div class="commit-locations-groups"><div data-commit-locations-group="local"><h3>本地分支</h3>' + (localRows ? '<ul>' + localRows + '</ul>' : '<p class="muted">没有本地分支包含此提交。</p>') + '</div><div data-commit-locations-group="remote"><h3>远端跟踪分支 · 仅本地缓存</h3>' + (remoteRows ? '<ul>' + remoteRows + '</ul>' : '<p class="muted">没有远端跟踪分支包含此提交（仅本地缓存）。</p>') + '</div><div data-commit-locations-group="tag"><h3>标签</h3>' + (tagRows ? '<ul>' + tagRows + '</ul>' : '<p class="muted">没有标签包含此提交。</p>') + '</div></div>';
      } catch (error) {
        if (requestID !== commitLocationsRequestID) return;
        commitLocationsMessage.className = 'message error';
        commitLocationsMessage.textContent = error.message;
      }
    }

    commitLocationsForm.addEventListener('submit', async event => {
      event.preventDefault();
      await loadCommitLocations();
    });

    document.getElementById('close-commit-locations').addEventListener('click', () => {
      commitLocationsRequestID++;
      commitLocationsSection.hidden = true;
    });

    function clearFileHistory() {
      fileHistoryRequestID++;
      fileHistoryDiffRequestID++;
      fileHistoryRevertRequestID++;
      fileHistoryEntries = [];
      fileHistoryEntriesEl.replaceChildren();
      fileHistoryDiffEl.replaceChildren();
      fileHistoryMessage.className = 'message';
      fileHistoryMessage.textContent = '';
    }

    async function loadFileHistoryChoices() {
      const requestID = ++fileHistoryChoicesRequestID;
      const path = fileHistoryWorktree.value;
      fileHistoryPaths.replaceChildren();
      if (!path) return;
      try {
        const result = await api('/api/worktrees/status?' + new URLSearchParams({path}));
        if (requestID !== fileHistoryChoicesRequestID) return;
        fileHistoryPaths.innerHTML = (result.files || []).map(file => '<option value="' + escapeHTML(file.path) + '"></option>').join('');
      } catch (_) {
        if (requestID !== fileHistoryChoicesRequestID) return;
        fileHistoryPaths.replaceChildren();
      }
    }

    async function loadFileHistory() {
      const requestID = ++fileHistoryRequestID;
      fileHistoryDiffRequestID++;
      const path = fileHistoryWorktree.value;
      const file = fileHistoryFile.value;
      fileHistoryEntries = [];
      fileHistoryEntriesEl.replaceChildren();
      fileHistoryDiffEl.replaceChildren();
      fileHistoryMessage.className = 'message';
      if (!file) {
        fileHistoryMessage.className = 'message error';
        fileHistoryMessage.textContent = '请填写文件路径。';
        return;
      }
      fileHistoryMessage.textContent = '正在读取文件历史…';
      try {
        const result = await api('/api/worktrees/file-history?' + new URLSearchParams({path, file}));
        if (requestID !== fileHistoryRequestID) return;
        fileHistoryEntries = result.entries || [];
        if (result.untracked) {
          fileHistoryMessage.textContent = '这是未跟踪文件，尚无提交历史。';
          return;
        }
        if (!result.has_history || !fileHistoryEntries.length) {
          fileHistoryMessage.textContent = '该文件没有提交历史。';
          return;
        }
        fileHistoryMessage.textContent = '共找到 ' + fileHistoryEntries.length + ' 条提交记录。选择一条查看该提交的文件差异。';
        fileHistoryEntriesEl.innerHTML = fileHistoryEntries.map((entry, index) => {
          const subject = escapeHTML(entry.subject) || '（无提交说明）';
          const rename = entry.previous_path ? '<p class="file-history-entry-path">重命名：<code>' + escapeHTML(entry.previous_path) + '</code> → <code>' + escapeHTML(entry.path) + '</code></p>' : '<p class="file-history-entry-path"><code>' + escapeHTML(entry.path) + '</code></p>';
          const status = entry.status ? '<span>' + escapeHTML(entry.status) + '</span>' : '';
          return '<li class="file-history-entry"><button type="button" data-file-history-index="' + index + '" aria-pressed="false"><span class="file-history-entry-title">' + subject + '</span><span class="file-history-entry-meta"><code>' + escapeHTML(entry.hash) + '</code><span>' + escapeHTML(entry.author) + '</span><span>' + escapeHTML(entry.date) + '</span>' + status + '</span></button>' + rename + '</li>';
        }).join('');
      } catch (error) {
        if (requestID !== fileHistoryRequestID) return;
        fileHistoryMessage.className = 'message error';
        fileHistoryMessage.textContent = error.message;
      }
    }

    async function loadFileHistoryDiff(index) {
      const entry = fileHistoryEntries[index];
      if (!entry) return;
      const requestID = ++fileHistoryDiffRequestID;
      fileHistoryRevertRequestID++;
      const path = fileHistoryWorktree.value;
      const file = fileHistoryFile.value;
      fileHistoryEntriesEl.querySelectorAll('[data-file-history-index]').forEach(button => {
        button.setAttribute('aria-pressed', String(Number(button.dataset.fileHistoryIndex) === index));
      });
      fileHistoryDiffEl.innerHTML = '<p class="muted">正在读取 ' + escapeHTML(entry.hash) + ' 的差异…</p>';
      try {
        const diff = await api('/api/worktrees/file-history/diff?' + new URLSearchParams({path, file, commit: entry.hash}));
        if (requestID !== fileHistoryDiffRequestID) return;
        const historicalPath = diff.path || entry.path;
        const downloadQuery = new URLSearchParams({path, file: historicalPath, commit: entry.hash});
        const downloadURL = '/api/worktrees/file-history/download?' + downloadQuery;
        const downloadResponse = await fetch(downloadURL);
        if (!downloadResponse.ok) {
          let downloadError = '下载历史文件失败';
          try {
            const body = await downloadResponse.json();
            downloadError = body.error || body.message || downloadError;
          } catch (_) {}
          throw new Error(downloadError);
        }
        const historicalBytes = await downloadResponse.arrayBuffer();
        if (requestID !== fileHistoryDiffRequestID) return;
        const historicalName = historicalPath.split('/').pop() || historicalPath;
        const downloadLink = '<p><a href="' + escapeHTML(downloadURL) + '" download="' + escapeHTML(historicalName) + '">下载历史文件：' + escapeHTML(historicalName) + '</a></p>';
        const content = diff.binary ? '<p class="muted">这是二进制文件，无法显示文本内容。</p>' : '<h4>提交时的文件内容</h4><pre>' + (escapeHTML(new TextDecoder().decode(historicalBytes)) || '（空文件）') + '</pre>';
        const difference = diff.binary ? '<p class="muted">这是二进制文件，无法显示文本差异。</p>' : '<h4>提交差异</h4><pre>' + (escapeHTML(diff.text) || '此提交没有文本差异。') + '</pre>';
        fileHistoryDiffEl.innerHTML = '<div class="file-history-diff"><h3>' + escapeHTML(entry.subject || '提交差异') + '</h3><p class="path"><code>' + escapeHTML(historicalPath) + '</code> · ' + escapeHTML(entry.hash) + '</p>' + downloadLink + content + difference + '<div class="actions"><button type="button" data-file-history-revert-preview="' + escapeHTML(entry.hash) + '">预览撤销此提交</button></div><section class="detail file-history-revert" data-file-history-revert-panel hidden></section></div>';
      } catch (error) {
        if (requestID !== fileHistoryDiffRequestID) return;
        fileHistoryDiffEl.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    fileHistoryWorktree.addEventListener('change', () => {
      clearFileHistory();
      loadFileHistoryChoices();
    });
    fileHistoryForm.addEventListener('submit', async event => {
      event.preventDefault();
      await loadFileHistory();
    });
    fileHistoryEntriesEl.addEventListener('click', async event => {
      const button = event.target.closest('button[data-file-history-index]');
      if (button) await loadFileHistoryDiff(Number(button.dataset.fileHistoryIndex));
    });

    async function showFileHistoryRevert(path, hash, panel, notice) {
      const requestID = ++fileHistoryRevertRequestID;
      panel.hidden = false;
      panel.innerHTML = '<p class="muted">正在读取撤销状态和反向差异…</p>';
      const stillCurrent = () => requestID === fileHistoryRevertRequestID && panel.isConnected && fileHistoryWorktree.value === path;
      const noticeHTML = notice ? '<p class="message ' + (notice.success ? 'success' : 'error') + '">' + escapeHTML(notice.message) + '</p>' : '';
      try {
        const status = await api('/api/worktrees/revert/status?' + new URLSearchParams({path}));
        if (!stillCurrent()) return;
        const target = worktrees.find(item => item.path === path);
        const targetBranch = target ? (target.detached || !target.branch ? '分离头指针' : target.branch) : '未知分支';
        const targetLabel = escapeHTML(targetBranch) + ' · ' + escapeHTML(path);
        const statusClass = status.pending ? 'message error' : 'message';
        const statusMessage = '<p class="' + statusClass + '" role="status">' + escapeHTML(status.message || (status.pending ? '工作区有未完成操作。' : '当前没有未完成操作。')) + '</p>';
        const conflictFiles = status.conflict_files || [];
        const conflictList = conflictFiles.length ? '<p>冲突文件：</p><ul class="file-history-revert-files">' + conflictFiles.map(file => '<li><code>' + escapeHTML(file) + '</code></li>').join('') + '</ul>' : '';
        if (status.pending) {
          const actions = status.operation === 'revert' ? '<div class="actions"><button type="button" data-file-history-revert-action="continue" data-file-history-revert-hash="' + escapeHTML(hash) + '">解决冲突后继续撤销</button><button type="button" class="danger" data-file-history-revert-action="abort" data-file-history-revert-hash="' + escapeHTML(hash) + '">放弃本次撤销</button></div>' : '<p class="notice">请先在 Git 中完成或放弃该操作，再进行新的提交撤销。</p>';
          panel.innerHTML = '<h4>撤销操作状态</h4>' + noticeHTML + '<p class="pick-meta">目标工作区：' + targetLabel + '</p>' + statusMessage + conflictList + actions;
          return;
        }
        const preview = await api('/api/worktrees/revert/preview?' + new URLSearchParams({path, hash}));
        if (!stillCurrent()) return;
        const files = (preview.files || []).map(file => '<li>' + escapeHTML(file.status || '改动') + ' · <code>' + escapeHTML(file.path) + '</code></li>').join('');
        const applyAction = notice && notice.success && notice.action !== 'abort' ? '' : '<div class="actions"><button type="button" class="primary" data-file-history-revert-action="apply" data-file-history-revert-hash="' + escapeHTML(preview.hash || hash) + '">确认撤销此提交</button></div>';
        panel.innerHTML = '<h4>撤销提交预览 · <code>' + escapeHTML((preview.hash || hash).slice(0, 12)) + '</code></h4>' + noticeHTML + '<p class="pick-meta">' + escapeHTML(preview.subject || '（无提交说明）') + ' · ' + escapeHTML(preview.author || '作者未知') + ' · ' + escapeHTML(preview.date || '时间未知') + '</p><p class="pick-meta">目标工作区分支：' + targetLabel + '</p>' + statusMessage + (files ? '<ul class="file-history-revert-files">' + files + '</ul>' : '<p class="muted">没有变更文件信息。</p>') + (preview.diff ? '<p class="notice">以下是撤销将应用的反向差异；预览不会修改仓库。</p><pre>' + escapeHTML(preview.diff) + '</pre>' : '<p class="muted">该提交没有文本差异。</p>') + applyAction;
      } catch (error) {
        if (!stillCurrent()) return;
        panel.innerHTML = '<h4>撤销提交</h4>' + noticeHTML + '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    async function handleFileHistoryRevertAction(action, path, hash, panel) {
      if (action === 'apply' && !window.confirm('确认在此工作区撤销提交 ' + hash.slice(0, 12) + ' 吗？')) return;
      if (action === 'abort' && !window.confirm('确认放弃当前撤销并恢复操作开始前的工作区状态吗？')) return;
      const requestID = ++fileHistoryRevertRequestID;
      panel.innerHTML = '<p class="muted">' + (action === 'apply' ? '正在撤销提交…' : action === 'continue' ? '正在继续撤销提交…' : '正在放弃撤销…') + '</p>';
      let notice;
      try {
        const endpoint = '/api/worktrees/revert/' + action;
        const body = action === 'apply' ? {path, hash} : {path};
        const result = await api(endpoint, {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)});
        notice = {success:!result.pending && !result.conflict && (result.applied || result.aborted), message:result.message || '撤销操作已完成。', action};
      } catch (error) {
        if (requestID !== fileHistoryRevertRequestID || !panel.isConnected) return;
        notice = {success:false, message:error.body && error.body.message || error.message};
      }
      if (requestID !== fileHistoryRevertRequestID || !panel.isConnected) return;
      await loadWorktrees();
      await showFileHistoryRevert(path, hash, panel, notice);
    }

    fileHistoryDiffEl.addEventListener('click', async event => {
      const previewButton = event.target.closest('button[data-file-history-revert-preview]');
      if (previewButton) {
        const panel = fileHistoryDiffEl.querySelector('[data-file-history-revert-panel]');
        if (panel) await showFileHistoryRevert(fileHistoryWorktree.value, previewButton.dataset.fileHistoryRevertPreview, panel);
        return;
      }
      const actionButton = event.target.closest('button[data-file-history-revert-action]');
      if (actionButton) {
        const panel = actionButton.closest('[data-file-history-revert-panel]');
        if (panel) await handleFileHistoryRevertAction(actionButton.dataset.fileHistoryRevertAction, fileHistoryWorktree.value, actionButton.dataset.fileHistoryRevertHash, panel);
      }
    });

    function hidePatchEquivalence() {
      patchEquivalenceRequestID++;
      patchEquivalenceSection.hidden = true;
      patchEquivalenceEl._result = null;
    }

    async function api(url, options) {
      const response = await fetch(url, options);
      const body = await response.json();
      if (!response.ok) {
        const error = new Error(body.error || body.message || '请求失败');
        error.body = body;
        error.status = response.status;
        throw error;
      }
      return body;
    }

    function button(label, action, index, danger) {
      return '<button type="button" data-action="' + action + '" data-index="' + index + '"' + (danger ? ' class="danger"' : '') + '>' + label + '</button>';
    }

    function commitLocationsButton(commit) {
      return '<button type="button" data-commit-locations="' + escapeHTML(commit) + '">查看提交去向</button>';
    }

    function syncCheckCommands(path) {
      const command = 'git -C ' + shellQuote(path);
      return [
        command + ' --no-optional-locks status --short --branch',
        command + ' rev-parse --verify HEAD',
        command + " rev-parse --abbrev-ref --symbolic-full-name '@{upstream}'",
        command + " rev-list --left-right --count 'HEAD...@{upstream}'",
        command + ' branch -vv'
      ].join('\n');
    }

    function renderSyncReadiness(worktree, sync) {
      const branch = worktree.detached ? '分离 HEAD（无当前分支）' : (worktree.branch || '当前分支未知');
      const localState = worktree.dirty || worktree.changes > 0 ? '有未提交改动' : (worktree.changes === 0 || worktree.dirty === false ? '工作区干净' : '未提交状态未知');
      const labels = {synced:'已同步', ahead:'领先', behind:'落后', diverged:'已分叉', uncomparable:'无法比较'};
      const commands = sync && Array.isArray(sync.commands) && sync.commands.length ? sync.commands : syncCheckCommands(worktree.path).split('\n').map(command => ({label:'只读检查', command}));
      const syncDetails = sync ? '<p>当前：<strong>' + escapeHTML(sync.current || sync.current_ref || branch) + '</strong> · 目标：<strong>' + escapeHTML(sync.target || sync.target_ref || '未设置上游') + '</strong></p>' +
        (sync.status !== 'uncomparable' && Number.isInteger(sync.ahead) && Number.isInteger(sync.behind) ? '<p>当前领先 ' + sync.ahead + ' · 当前落后 ' + sync.behind + '</p>' : '') +
        '<p>' + escapeHTML(sync.message || '未提供同步检查说明。') + '</p>' : '';
      const commandRows = commands.map(command => '<div data-sync-command><p>' + escapeHTML(command.label || '建议命令') + ' <button type="button" data-sync-copy-command>复制此命令</button></p><pre tabindex="0">' + escapeHTML(command.command) + '</pre></div>').join('');
      return '<div class="sync-readiness" data-sync-readiness>' +
        '<p><strong>同步状态：' + (sync ? escapeHTML(labels[sync.status] || '无法比较') + '（本地引用）' : '远端未知（仅本地快照）') + '</strong></p>' + syncDetails +
        '<p class="muted">当前分支：' + escapeHTML(branch) + ' · ' + escapeHTML(localState) + '</p>' +
        '<p class="muted">远端状态未知。领先/落后及已合并结论都相对本地引用；工作区干净不代表远端已同步。不会自动 fetch/pull/push、合并或切换分支。</p>' +
        '<p class="muted">上游配置不等于同步结果，远端跟踪引用可能已过期。未配置上游或分离 HEAD 时，上游检查会失败；请先查看 branch -vv，不会自动设置上游。</p>' +
        '<p class="muted">以下命令仅供逐条复制，不会执行。fetch 会联网并更新引用，merge 会修改仓库；请先人工审阅并保存工作区改动，再决定是否手动执行。</p>' +
        (!sync ? '<button type="button" data-sync-copy>复制只读检查命令</button> ' : '') + '<span class="muted" data-sync-copy-status role="status" aria-live="polite"></span>' +
        '<details data-sync-commands><summary>查看建议命令（仅复制，不执行；POSIX shell）</summary>' + commandRows + '</details></div>';
    }

    async function copySyncCheckCommands(button) {
      const panel = button.closest('[data-sync-readiness]');
      const commands = panel.querySelector('[data-sync-commands]');
      const message = panel.querySelector('[data-sync-copy-status]');
      const row = button.closest('[data-sync-command]');
      const text = row ? row.querySelector('pre').textContent : Array.from(commands.querySelectorAll('pre')).map(command => command.textContent).join('\n');
      try {
        if (!navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') throw new Error('剪贴板不可用');
        await navigator.clipboard.writeText(text);
        message.textContent = '已复制命令；尚未执行任何命令。';
      } catch (error) {
        commands.open = true;
        message.textContent = '无法自动复制，请手动复制下方完整命令。';
      }
    }

    function renderWorktrees() {
      if (!worktrees.length) {
        worktreesEl.innerHTML = '<p class="muted">当前没有可显示的工作区。</p>';
        return;
      }
      worktreesEl.innerHTML = worktrees.map((item, index) => {
        const branch = item.detached ? '分离头指针' : item.branch;
        const changes = item.changes === 0 ? '工作区干净' : item.changes + ' 个改动';
        const target = item.target || '未知';
        const summary = item.summary_status === 'ready'
          ? '相对本地基准 ' + target + ' 领先 ' + item.ahead + ' · 落后 ' + item.behind + ' · ' + item.changed_files + ' 个变更文件 · +' + item.insertions + ' / -' + item.deletions + ' 行'
          : '相对本地基准 ' + target + '：' + (item.summary_message || (item.summary_status === 'clean' ? '与目标分支一致，无提交或文件差异。' : '变更摘要不可用。'));
        const remove = item.is_main || item.changes !== 0 ? '' : button('移除工作区', 'remove', index, true);
        const rename = item.detached || !item.branch ? '' : button('重命名分支', 'rename', index, false);
        return '<article class="worktree"><div class="worktree-head"><div><p class="worktree-title">' + escapeHTML(branch) + (item.is_main ? ' <span class="muted">· 主工作区</span>' : '') + '</p><div class="path">' + escapeHTML(item.path) + '</div></div><div class="actions">' + button('文件状态', 'status', index, false) + button('分支比较', 'compare', index, false) + button('补丁等价比较', 'patch-equivalence', index, false) + button('挑选提交', 'pick', index, false) + button('找回提交', 'recovery', index, false) + button('提交去向', 'commit-locations', index, false) + button('查找暂存文件', 'stash-files', index, false) + button('打开暂存架', 'stash', index, false) + rename + (remove || (item.is_main ? '<button type="button" disabled>主工作区不可移除</button>' : '<button type="button" disabled>有未提交改动</button>')) + '</div></div><div class="meta"><span>' + changes + '</span><span>' + escapeHTML(summary) + '</span><span>提交 ' + escapeHTML(item.head || '未知') + '</span></div>' + renderSyncReadiness(item) + '</article>';
      }).join('');
    }

    function renderWorktreeOverlaps() {
      const heading = '<h3>未提交改动路径重叠</h3><p class="notice">这里只提示多个工作区中相同的未提交改动路径，不代表 Git 合并冲突预测。</p>';
      if (!worktreeOverlaps.length) {
        worktreeOverlapsEl.innerHTML = heading + '<p class="muted">当前没有发现多个工作区共同改动的路径。</p>';
        return;
      }
      const rows = worktreeOverlaps.map((file, fileIndex) => {
        const worktreeRows = (file.worktrees || []).map((item, worktreeIndex) => {
          const branch = item.branch || '分离头指针';
          const status = item.status || '有改动';
          return '<li><button type="button" data-overlap-file-index="' + fileIndex + '" data-overlap-worktree-index="' + worktreeIndex + '">查看实际差异</button> <strong>' + escapeHTML(branch) + '</strong> · ' + escapeHTML(item.worktree_path) + ' · ' + escapeHTML(status) + '</li>';
        }).join('');
        return '<article class="preview-file"><h4><code>' + escapeHTML(file.path) + '</code></h4><ul>' + worktreeRows + '</ul></article>';
      }).join('');
      worktreeOverlapsEl.innerHTML = heading + rows;
    }

    async function showWorktreeOverlapDiff(fileIndex, worktreeIndex) {
      const file = worktreeOverlaps[fileIndex];
      const item = file && file.worktrees && file.worktrees[worktreeIndex];
      if (!file || !item) return;
      const requestID = ++worktreeOverlapDiffRequestID;
      const areas = [
        {key: 'staged', label: '已暂存'},
        {key: 'unstaged', label: '未暂存'},
        {key: 'untracked', label: '未跟踪'}
      ].filter(area => item[area.key]);
      const title = '<h3>差异 · ' + escapeHTML(item.branch || '分离头指针') + ' · ' + escapeHTML(item.worktree_path) + ' · ' + escapeHTML(file.path) + '</h3>';
      if (!areas.length) {
        worktreeOverlapDiffEl.innerHTML = title + '<p class="muted">此路径当前没有可显示的改动区域，请刷新后重试。</p>';
        return;
      }
      worktreeOverlapDiffEl.innerHTML = title + '<p class="muted">正在读取实际文件差异…</p>';
      const results = [];
      try {
        for (const area of areas) {
          const result = await api('/api/worktrees/file-diff?' + new URLSearchParams({path: item.worktree_path, file: file.path, area: area.key}));
          if (requestID !== worktreeOverlapDiffRequestID) return;
          results.push('<details class="preview-file" open><summary>' + escapeHTML(area.label) + ' · ' + escapeHTML(result.status || '') + '</summary>' + (result.binary ? '<div class="binary">二进制文件，无法显示文本差异</div>' : '<pre>' + escapeHTML(result.diff || '没有文本差异') + '</pre>') + '</details>');
        }
        if (requestID === worktreeOverlapDiffRequestID) worktreeOverlapDiffEl.innerHTML = title + results.join('');
      } catch (error) {
        if (requestID === worktreeOverlapDiffRequestID) worktreeOverlapDiffEl.innerHTML = title + '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    async function showPatchEquivalence(path) {
      const requestID = ++patchEquivalenceRequestID;
      detailsRequestID++;
      reviewRequestID++;
      selectedPath = path;
      detailsSection.hidden = true;
      patchEquivalenceSection.hidden = false;
      patchEquivalenceEl.dataset.path = path;
      patchEquivalenceEl._result = null;
      patchEquivalenceEl._filter = 'all';
      patchEquivalenceEl.innerHTML = '<h3>补丁等价比较 · ' + escapeHTML(path) + '</h3><form id="patch-equivalence-form"><div class="patch-equivalence-controls"><label>源分支<select name="source" required><option>正在读取本地分支…</option></select></label><p class="patch-direction" aria-hidden="true">源分支 → 目标分支</p><label>目标分支<select name="target" required><option>正在读取本地分支…</option></select></label><button type="submit" class="primary" disabled>比较补丁</button></div></form><div id="patch-equivalence-message" class="message" role="status"></div><div id="patch-equivalence-result"></div>';
      document.getElementById('patch-equivalence-message').textContent = '正在读取本地分支…';

      try {
        const branches = await api('/api/worktrees/branches?' + new URLSearchParams({path}));
        if (requestID !== patchEquivalenceRequestID) return;
        const form = document.getElementById('patch-equivalence-form');
        const sourceSelect = form.elements.source;
        const targetSelect = form.elements.target;
        for (const branch of branches) {
          const sourceOption = document.createElement('option');
          sourceOption.value = branch;
          sourceOption.textContent = branch;
          sourceSelect.append(sourceOption);
          const targetOption = document.createElement('option');
          targetOption.value = branch;
          targetOption.textContent = branch;
          targetSelect.append(targetOption);
        }
        if (!branches.length) {
          document.getElementById('patch-equivalence-message').className = 'message error';
          document.getElementById('patch-equivalence-message').textContent = '当前仓库没有本地分支。';
          form.querySelector('button[type="submit"]').disabled = true;
          return;
        }
        const worktree = worktrees.find(item => item.path === path);
        const main = worktrees.find(item => item.is_main);
        const sourceBranch = worktree && branches.includes(worktree.branch) ? worktree.branch : branches[0] || '';
        const targetBranch = main && branches.includes(main.branch) && main.branch !== sourceBranch
          ? main.branch
          : branches.find(branch => branch !== sourceBranch) || sourceBranch;
        sourceSelect.value = sourceBranch;
        targetSelect.value = targetBranch;
        const message = document.getElementById('patch-equivalence-message');
        if (branches.length < 2) {
          message.className = 'message';
          message.textContent = '至少需要两个不同的本地分支进行比较。';
          form.querySelector('button[type="submit"]').disabled = true;
        } else {
          form.querySelector('button[type="submit"]').disabled = false;
          message.textContent = '';
        }
      } catch (error) {
        if (requestID !== patchEquivalenceRequestID) return;
        const message = document.getElementById('patch-equivalence-message');
        message.className = 'message error';
        message.textContent = error.message;
        document.querySelector('#patch-equivalence-form button[type="submit"]').disabled = true;
      }
    }

    async function comparePatchEquivalence() {
      const form = document.getElementById('patch-equivalence-form');
      if (!form) return;
      const path = patchEquivalenceEl.dataset.path;
      const source = form.elements.source.value;
      const target = form.elements.target.value;
      const requestID = ++patchEquivalenceRequestID;
      const message = document.getElementById('patch-equivalence-message');
      const resultEl = document.getElementById('patch-equivalence-result');
      patchEquivalenceEl._result = null;
      resultEl.innerHTML = '';
      if (!source || !target) {
        message.className = 'message error';
        message.textContent = '请选择源分支和目标分支。';
        return;
      }
      if (source === target) {
        message.className = 'message error';
        message.textContent = '源分支和目标分支必须不同。';
        return;
      }
      message.className = 'message';
      message.textContent = '正在比较补丁…';
      form.querySelector('button[type="submit"]').disabled = true;
      try {
        const result = await api('/api/worktrees/patch-equivalence?' + new URLSearchParams({path, source, target}));
        if (requestID !== patchEquivalenceRequestID) return;
        patchEquivalenceEl._result = result;
        patchEquivalenceEl._filter = 'all';
        message.textContent = '';
        renderPatchEquivalenceResult();
      } catch (error) {
        if (requestID !== patchEquivalenceRequestID) return;
        message.className = 'message error';
        message.textContent = error.message;
      } finally {
        if (requestID === patchEquivalenceRequestID && form.isConnected) {
          form.querySelector('button[type="submit"]').disabled = false;
        }
      }
    }

    function renderPatchEquivalenceResult() {
      const result = patchEquivalenceEl._result;
      const resultEl = document.getElementById('patch-equivalence-result');
      if (!result || !resultEl) return;
      const commits = result.commits || [];
      const filters = [
        {key:'all', label:'全部', count:commits.length},
        {key:'待应用', label:'待应用', count:result.pending_count || 0},
        {key:'已有等价补丁', label:'已有等价补丁', count:result.equivalent_count || 0},
        {key:'不确定', label:'不确定', count:result.uncertain_count || 0}
      ];
      const filterButtons = filters.map(filter => '<button type="button" class="patch-filter" data-patch-filter="' + escapeHTML(filter.key) + '" aria-pressed="' + (patchEquivalenceEl._filter === filter.key) + '">' + escapeHTML(filter.label) + ' ' + filter.count + '</button>').join('');
      const pendingHashes = commits.filter(commit => commit.status === '待应用').map(commit => commit.hash);
      const counts = '<div class="patch-summary"><span>待应用 ' + (result.pending_count || 0) + '</span><span>已有等价补丁 ' + (result.equivalent_count || 0) + '</span><span>不确定 ' + (result.uncertain_count || 0) + '</span><button type="button" data-patch-action="copy"' + (pendingHashes.length ? '' : ' disabled') + '>复制全部待应用提交的完整 Hash</button><span id="patch-copy-message" class="message" role="status"></span></div>';
      const direction = '<p class="patch-direction">' + escapeHTML(result.source_branch || '') + ' → ' + escapeHTML(result.target_branch || '') + '</p>';
      const visibleCommits = commits.filter(commit => patchEquivalenceEl._filter === 'all' || commit.status === patchEquivalenceEl._filter);
      const rows = visibleCommits.map(commit => {
        const statusClass = commit.status === '待应用' ? ' pending' : commit.status === '已有等价补丁' ? ' equivalent' : '';
        return '<article class="patch-commit"><h4>' + escapeHTML(commit.subject || '（无提交说明）') + '</h4><div class="patch-commit-meta"><span class="patch-status' + statusClass + '">' + escapeHTML(commit.status || '不确定') + '</span><code>' + escapeHTML(commit.hash || '') + '</code></div><p class="patch-reason">' + escapeHTML(commit.reason || '') + '</p><details class="patch-diff"><summary>只读查看提交差异</summary><pre>' + escapeHTML(commit.diff_preview || '没有可显示的差异预览。') + '</pre></details></article>';
      }).join('');
      resultEl.innerHTML = direction + counts + '<div class="patch-summary" aria-label="按状态筛选">' + filterButtons + '</div>' + (rows || '<p class="muted">此筛选下没有提交。</p>');
    }

    async function copyPendingPatchHashes() {
      const result = patchEquivalenceEl._result;
      const message = document.getElementById('patch-copy-message');
      if (!result || !message) return;
      const hashes = (result.commits || []).filter(commit => commit.status === '待应用').map(commit => commit.hash).filter(Boolean);
      if (!hashes.length) {
        message.className = 'message';
        message.textContent = '没有待应用提交。';
        return;
      }
      try {
        if (navigator.clipboard && navigator.clipboard.writeText) {
          await navigator.clipboard.writeText(hashes.join('\n'));
        } else {
          const textarea = document.createElement('textarea');
          textarea.value = hashes.join('\n');
          textarea.setAttribute('readonly', '');
          textarea.style.position = 'fixed';
          textarea.style.opacity = '0';
          document.body.append(textarea);
          textarea.select();
          const copied = document.execCommand('copy');
          textarea.remove();
          if (!copied) throw new Error('浏览器未能复制到剪贴板。');
        }
        message.className = 'message success';
        message.textContent = '已复制 ' + hashes.length + ' 个完整 Hash。';
      } catch (error) {
        message.className = 'message error';
        message.textContent = '复制失败：' + error.message;
      }
    }

    function escapeHTML(value) {
      return String(value).replace(/[&<>"']/g, char => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[char]));
    }

    patchEquivalenceEl.addEventListener('submit', async event => {
      if (event.target.id !== 'patch-equivalence-form') return;
      event.preventDefault();
      await comparePatchEquivalence();
    });

    patchEquivalenceEl.addEventListener('change', event => {
      if (!event.target.closest('#patch-equivalence-form')) return;
      patchEquivalenceRequestID++;
      patchEquivalenceEl._result = null;
      const form = document.getElementById('patch-equivalence-form');
      if (form) form.querySelector('button[type="submit"]').disabled = form.elements.source.options.length < 2;
      const message = document.getElementById('patch-equivalence-message');
      const result = document.getElementById('patch-equivalence-result');
      if (result) result.innerHTML = '';
      if (message) {
        message.className = 'message';
        message.textContent = '分支已更改，请重新比较。';
      }
    });

    patchEquivalenceEl.addEventListener('click', async event => {
      const filter = event.target.closest('button[data-patch-filter]');
      if (filter) {
        patchEquivalenceEl._filter = filter.dataset.patchFilter;
        renderPatchEquivalenceResult();
        return;
      }
      const copy = event.target.closest('button[data-patch-action="copy"]');
      if (copy) await copyPendingPatchHashes();
    });

    async function loadWorktrees() {
      try {
        worktrees = await api('/api/worktrees');
        renderWorktrees();
        await loadWorktreeOverlaps();
        const previousPath = stashWorktree.value || selectedPath;
        stashWorktree.innerHTML = worktrees.map(item => '<option value="' + escapeHTML(item.path) + '">' + escapeHTML((item.branch || '分离头指针') + (item.is_main ? ' · 主工作区' : '') + ' · ' + item.path) + '</option>').join('');
        if (worktrees.some(item => item.path === previousPath)) stashWorktree.value = previousPath;
        else if (worktrees.length) stashWorktree.value = worktrees[0].path;
        const previousHistoryPath = fileHistoryWorktree.value || selectedPath;
        fileHistoryWorktree.innerHTML = worktrees.map(item => '<option value="' + escapeHTML(item.path) + '">' + escapeHTML((item.branch || '分离头指针') + (item.is_main ? ' · 主工作区' : '') + ' · ' + item.path) + '</option>').join('');
        if (worktrees.some(item => item.path === previousHistoryPath)) fileHistoryWorktree.value = previousHistoryPath;
        else if (worktrees.length) fileHistoryWorktree.value = worktrees[0].path;
        await loadFileHistoryChoices();
        if (stashWorktree.value) await loadStashPreview();
        await loadStashes();
        const main = worktrees.find(item => item.is_main);
        await loadMergedCleanup((main && main.path) || (worktrees[0] && worktrees[0].path) || '');
      } catch (error) {
        worktreesEl.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    async function loadWorktreeOverlaps() {
      try {
        worktreeOverlaps = await api('/api/worktrees/overlaps');
        renderWorktreeOverlaps();
      } catch (error) {
        worktreeOverlaps = [];
        worktreeOverlapsEl.innerHTML = '<h3>未提交改动路径重叠</h3><p class="notice">这里只提示多个工作区中相同的未提交改动路径，不代表 Git 合并冲突预测。</p><p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    worktreeOverlapsEl.addEventListener('click', async event => {
      const button = event.target.closest('button[data-overlap-file-index]');
      if (!button) return;
      await showWorktreeOverlapDiff(Number(button.dataset.overlapFileIndex), Number(button.dataset.overlapWorktreeIndex));
    });

    function setMergedMessage(text, kind) {
      mergedMessage.className = 'message' + (kind ? ' ' + kind : '');
      mergedMessage.textContent = text;
    }

    function updateMergedControls() {
      const selectedCount = selectedMergedBranches.size;
      const deletableCount = mergedBranches.filter(branch => branch.can_delete).length;
      previewSelectedBranchesButton.disabled = mergedBusy || selectedCount === 0;
      selectDeletableBranchesButton.disabled = mergedBusy || deletableCount === 0;
      clearBranchSelectionButton.disabled = mergedBusy || selectedCount === 0;
      refreshMergedButton.disabled = mergedBusy || !mergedPath || !mergedTarget.value;
      mergedTarget.disabled = mergedBusy || !mergedTarget.options.length || !mergedTarget.value;
      skipCurrentBranch.disabled = mergedBusy;
      skipProtectedBranches.disabled = mergedBusy;
    }

    function renderMergedBranches() {
      if (!mergedBranches.length) {
        mergedBranchesEl.innerHTML = '<p class="muted">没有符合条件的本地分支。</p>';
        updateMergedControls();
        return;
      }
      mergedBranchesEl.innerHTML = mergedBranches.map((branch, index) => {
        const badges = [];
        if (branch.current) badges.push('<span class="merged-badge warn">当前分支</span>');
        if (branch.default) badges.push('<span class="merged-badge warn">默认分支</span>');
        if (branch.protected) badges.push('<span class="merged-badge warn">受保护</span>');
        if (branch.checked_out) badges.push('<span class="merged-badge warn">工作区正在使用</span>');
        if (branch.working_tree_dirty) badges.push('<span class="merged-badge warn">工作区有改动</span>');
        badges.push(branch.has_unpushed_changes
          ? '<span class="merged-badge warn">未推送改动：有</span>'
          : '<span class="merged-badge safe">未推送改动：无</span>');
        const status = branch.can_delete
          ? '<span class="merged-badge safe">可安全删除</span>'
          : '<span class="merged-badge warn">保留</span>';
        const metadata = [
          branch.last_commit ? '提交 ' + escapeHTML(branch.last_commit.slice(0, 12)) : '',
          branch.commit_time ? escapeHTML(branch.commit_time) : '',
          branch.last_message ? escapeHTML(branch.last_message) : ''
        ].filter(Boolean).map(item => '<span>' + item + '</span>').join('');
        const reason = branch.reason ? '<p class="merged-branch-reason">' + escapeHTML(branch.reason) + '</p>' : '';
        const checked = selectedMergedBranches.has(branch.name) ? ' checked' : '';
        const selectionDisabled = mergedBusy || !branch.can_delete ? ' disabled' : '';
        return '<article class="merged-branch"><div class="merged-branch-head"><input class="merged-branch-select" type="checkbox" data-merged-select-index="' + index + '" aria-label="选择 ' + escapeHTML(branch.name) + '"' + checked + selectionDisabled + '><div class="merged-branch-content"><p class="merged-branch-title">' + escapeHTML(branch.name) + '</p><div class="merged-branch-meta">' + status + badges.join('') + metadata + '</div>' + reason + '</div></div></article>';
      }).join('');
      updateMergedControls();
    }

    function clearMergedPreview() {
      mergedPreviewBranches = [];
      mergedPreviewStage.hidden = true;
      mergedBranchPreviewEl.replaceChildren();
    }

    function renderMergedBranchPreview() {
      if (!mergedPreviewBranches.length) {
        mergedBranchPreviewEl.innerHTML = '<p class="muted">没有可预览的分支，请返回列表选择可删除分支。</p>';
        return;
      }
      mergedBranchPreviewEl.innerHTML = mergedPreviewBranches.map((branch, index) => {
        const badges = [];
        if (branch.default) badges.push('<span class="merged-badge warn">默认分支</span>');
        if (branch.protected) badges.push('<span class="merged-badge warn">受保护</span>');
        if (branch.checked_out) badges.push('<span class="merged-badge warn">工作区正在使用</span>');
        if (branch.working_tree_dirty) badges.push('<span class="merged-badge warn">工作区有改动</span>');
        const metadata = [
          branch.last_commit ? '提交 ' + escapeHTML(branch.last_commit.slice(0, 12)) : '',
          branch.commit_time ? escapeHTML(branch.commit_time) : '',
          branch.last_message ? escapeHTML(branch.last_message) : ''
        ].filter(Boolean).map(item => '<span>' + item + '</span>').join('');
        const disabled = mergedBusy || !branch.can_delete ? ' disabled' : '';
        return '<article class="merged-preview-branch"><p class="merged-branch-title">' + escapeHTML(branch.name) + '</p><div class="merged-branch-meta"><span class="merged-badge safe">当前检查：可安全删除</span>' + badges.join('') + metadata + '</div><div class="actions"><button type="button" class="danger" data-merged-preview-delete-index="' + index + '"' + disabled + '>删除此分支</button></div></article>';
      }).join('');
    }

    function previewSelectedMergedBranches() {
      mergedPreviewBranches = mergedBranches.filter(branch => selectedMergedBranches.has(branch.name) && branch.can_delete);
      renderMergedBranchPreview();
      mergedPreviewStage.hidden = false;
    }

    async function loadMergedCleanup(path) {
      const requestID = ++mergedTargetRequestID;
      mergedPath = path;
      mergedBranches = [];
      selectedMergedBranches.clear();
      clearMergedPreview();
      mergedTarget.replaceChildren();
      const placeholder = document.createElement('option');
      placeholder.textContent = path ? '正在读取本地分支…' : '没有可用工作区';
      placeholder.value = '';
      mergedTarget.append(placeholder);
      mergedTarget.disabled = true;
      mergedBranchesEl.innerHTML = '<p class="muted">正在读取本地分支…</p>';
      updateMergedControls();
      if (!path) {
        setMergedMessage('没有可用于检查分支的工作区。', 'error');
        return;
      }
      try {
        const branches = await api('/api/worktrees/branches?' + new URLSearchParams({path}));
        if (requestID !== mergedTargetRequestID) return;
        createBranches.innerHTML = branches.map(branch => '<option value="' + escapeHTML(branch) + '"></option>').join('');
        const previousTarget = mergedTarget.dataset.selectedTarget || '';
        const main = worktrees.find(item => item.is_main);
        const preferredTarget = [previousTarget, main && main.branch].find(value => value && branches.includes(value));
        mergedTarget.replaceChildren();
        for (const branch of branches) {
          const option = document.createElement('option');
          option.value = branch;
          option.textContent = branch;
          mergedTarget.append(option);
        }
        if (!branches.length) {
          const empty = document.createElement('option');
          empty.value = '';
          empty.textContent = '没有可用的本地分支';
          mergedTarget.append(empty);
          mergedTarget.disabled = true;
          mergedBranchesEl.innerHTML = '<p class="muted">仓库中没有可用的本地分支。</p>';
          setMergedMessage('请先创建一个本地分支作为合并目标。', 'error');
          updateMergedControls();
          return;
        }
        mergedTarget.value = preferredTarget || branches[0];
        mergedTarget.dataset.selectedTarget = mergedTarget.value;
        await refreshMergedBranches();
      } catch (error) {
        if (requestID !== mergedTargetRequestID) return;
        mergedBranchesEl.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
        setMergedMessage(error.message, 'error');
        updateMergedControls();
      }
    }

    async function refreshMergedBranches() {
      if (!mergedPath || !mergedTarget.value) return false;
      clearMergedPreview();
      const requestID = ++mergedRequestID;
      const params = new URLSearchParams({
        path: mergedPath,
        target: mergedTarget.value,
        skip_current: String(skipCurrentBranch.checked),
        skip_protected: String(skipProtectedBranches.checked)
      });
      mergedBranchesEl.innerHTML = '<p class="muted">正在检查分支…</p>';
      updateMergedControls();
      try {
        const branches = await api('/api/branches/merged?' + params);
        if (requestID !== mergedRequestID) return false;
        mergedBranches = branches;
        const eligible = new Set(branches.filter(branch => branch.can_delete).map(branch => branch.name));
        selectedMergedBranches = new Set([...selectedMergedBranches].filter(name => eligible.has(name)));
        renderMergedBranches();
        return true;
      } catch (error) {
        if (requestID !== mergedRequestID) return false;
        mergedBranches = [];
        selectedMergedBranches.clear();
        mergedBranchesEl.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
        setMergedMessage(error.message, 'error');
        updateMergedControls();
        return false;
      }
    }

    function setMergedBusy(busy) {
      mergedBusy = busy;
      renderMergedBranches();
      if (!mergedPreviewStage.hidden) renderMergedBranchPreview();
      updateMergedControls();
    }

    async function deleteMergedBranch(branchName) {
      const branch = mergedPreviewBranches.find(item => item.name === branchName && item.can_delete);
      if (!branch || mergedBusy) return;
      if (!window.confirm('确认删除已合并的本地分支“' + branchName + '”吗？\n\n删除前会再次检查安全条件。')) return;
      setMergedBusy(true);
      setMergedMessage('正在重新检查并删除分支“' + branchName + '”…');
      let result;
      try {
        result = await api('/api/branches/merged', {
          method: 'POST',
          headers: {'Content-Type':'application/json'},
          body: JSON.stringify({
            path: mergedPath,
            target: mergedTarget.value,
            branches: [branchName],
            skip_current: skipCurrentBranch.checked,
            skip_protected: skipProtectedBranches.checked
          })
        });
      } catch (error) {
        setMergedBusy(false);
        setMergedMessage(error.message, 'error');
        return;
      }
      for (const name of result.deleted || []) selectedMergedBranches.delete(name);
      const refreshed = await refreshMergedBranches();
      setMergedBusy(false);
      const lines = [];
      if ((result.deleted || []).length) lines.push('已删除：' + result.deleted.join('、'));
      if ((result.skipped || []).length) lines.push('已跳过：' + result.skipped.map(item => item.name + '（' + item.reason + '）').join('；'));
      if (!lines.length) lines.push('没有分支被删除。');
      if (!refreshed) lines.push('分支列表刷新失败，请手动刷新。');
      setMergedMessage(lines.join('\n'), result.skipped && result.skipped.length ? 'error' : refreshed ? 'success' : 'error');
    }

    refreshMergedButton.addEventListener('click', refreshMergedBranches);
    mergedTarget.addEventListener('change', () => {
      mergedTarget.dataset.selectedTarget = mergedTarget.value;
      selectedMergedBranches.clear();
      refreshMergedBranches();
    });
    skipCurrentBranch.addEventListener('change', refreshMergedBranches);
    skipProtectedBranches.addEventListener('change', refreshMergedBranches);
    selectDeletableBranchesButton.addEventListener('click', () => {
      selectedMergedBranches = new Set(mergedBranches.filter(branch => branch.can_delete).map(branch => branch.name));
      clearMergedPreview();
      renderMergedBranches();
    });
    clearBranchSelectionButton.addEventListener('click', () => {
      selectedMergedBranches.clear();
      clearMergedPreview();
      renderMergedBranches();
    });
    previewSelectedBranchesButton.addEventListener('click', previewSelectedMergedBranches);
    closeMergedPreviewButton.addEventListener('click', clearMergedPreview);
    mergedBranchesEl.addEventListener('change', event => {
      const input = event.target.closest('input[data-merged-select-index]');
      if (!input) return;
      const branch = mergedBranches[Number(input.dataset.mergedSelectIndex)];
      if (!branch || !branch.can_delete) return;
      if (input.checked) selectedMergedBranches.add(branch.name);
      else selectedMergedBranches.delete(branch.name);
      clearMergedPreview();
      updateMergedControls();
    });
    mergedBranchPreviewEl.addEventListener('click', event => {
      const button = event.target.closest('button[data-merged-preview-delete-index]');
      if (!button) return;
      const branch = mergedPreviewBranches[Number(button.dataset.mergedPreviewDeleteIndex)];
      if (branch) deleteMergedBranch(branch.name);
    });

    createForm.addEventListener('change', event => {
      if (event.target.name === 'mode') baseInput.disabled = createForm.elements.mode.value !== 'new';
    });

    createForm.addEventListener('submit', async event => {
      event.preventDefault();
      const submitButton = createForm.querySelector('button[type="submit"]');
      if (submitButton.disabled) return;
      const form = new FormData(createForm);
      submitButton.disabled = true;
      createMessage.className = 'message';
      createMessage.textContent = '正在创建工作区…';
      try {
        const result = await api('/api/worktrees', {
          method: 'POST', headers: {'Content-Type':'application/json'},
          body: JSON.stringify({branch: form.get('branch').trim(), base: form.get('base') || '', path: form.get('path'), new_branch: form.get('mode') === 'new'})
        });
        const command = 'cd -- ' + shellQuote(result.path);
        createMessage.className = 'message success';
        createMessage.textContent = '工作区已创建：' + result.path + '\n关联分支：' + result.branch + '\n切换目录：' + command;
        const copy = document.createElement('button');
        copy.type = 'button'; copy.textContent = '复制切换命令'; copy.style.marginTop = '8px';
        copy.addEventListener('click', async () => {
          await navigator.clipboard.writeText(command);
          copy.textContent = '已复制';
        });
        createMessage.appendChild(document.createElement('br'));
        createMessage.appendChild(copy);
        selectedPath = result.path;
        await loadWorktrees();
        await showStatus(result.path);
      } catch (error) {
        createMessage.className = 'message error';
        createMessage.textContent = error.message;
      } finally {
        submitButton.disabled = false;
      }
    });

    function shellQuote(value) {
      return "'" + String(value).replaceAll("'", "'\\''") + "'";
    }

    worktreesEl.addEventListener('click', async event => {
      const syncButton = event.target.closest('button[data-sync-copy], button[data-sync-copy-command]');
      if (syncButton) {
        await copySyncCheckCommands(syncButton);
        return;
      }
      const action = event.target.closest('button[data-action]');
      if (!action) return;
      const item = worktrees[Number(action.dataset.index)];
      if (!item) return;
      if (action.dataset.action === 'commit-locations') {
        await showCommitLocations(item.path, '');
        return;
      }
      if (action.dataset.action === 'patch-equivalence') {
        await showPatchEquivalence(item.path);
        return;
      }
      hidePatchEquivalence();
      if (action.dataset.action === 'status') await showStatus(item.path);
      if (action.dataset.action === 'stash-files') await showStatus(item.path, true);
      if (action.dataset.action === 'compare') await showCompare(item.path);
      if (action.dataset.action === 'pick') await showPick(item.path);
      if (action.dataset.action === 'recovery') await showRecovery(item.path);
      if (action.dataset.action === 'rename') showBranchRename(item);
      if (action.dataset.action === 'stash') {
        stashWorktree.value = item.path;
        await loadStashPreview();
        document.getElementById('stash-section').scrollIntoView({behavior:'smooth', block:'start'});
      }
      if (action.dataset.action === 'remove') await removeWorktree(item.path);
    });

    async function showRecovery(path) {
      hidePatchEquivalence();
      const requestID = ++detailsRequestID;
      reviewRequestID++;
      selectedPath = path;
      detailsSection.hidden = false;
      detailsEl.dataset.path = path;
      detailsEl.innerHTML = '<h3>找回提交 · ' + escapeHTML(path) + '</h3><p class="muted">正在读取 reflog 中可找回的提交…</p>';
      try {
        const candidates = await api('/api/worktrees/recovery?' + new URLSearchParams({path}));
        if (requestID !== detailsRequestID) return;
        detailsEl._recoveryCandidates = candidates || [];
        renderRecoveryCandidates(path);
      } catch (error) {
        if (requestID !== detailsRequestID) return;
        detailsEl.innerHTML = '<h3>找回提交 · ' + escapeHTML(path) + '</h3><p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    function renderRecoveryCandidates(path) {
      const candidates = detailsEl._recoveryCandidates || [];
      if (!candidates.length) {
        detailsEl.innerHTML = '<h3>找回提交 · ' + escapeHTML(path) + '</h3><p class="muted">没有找到可恢复的提交候选。此功能只检查当前仓库保留的 reflog 记录，并且只列出提交对象仍可读取的记录。reflog 记录可能已过期或被清理，提交对象也可能已被 Git 清理；这两种情况都无法通过此功能找回。这里无法确认原分支名。</p>';
        return;
      }
      const rows = candidates.map((candidate, index) => {
        const hash = candidate.short_hash || candidate.hash || '';
        const unreferenced = candidate.unreferenced ? '<span class="recovery-badge">未被分支引用</span>' : '';
        return '<article class="recovery-candidate"><h4>' + escapeHTML(candidate.subject || '（无提交说明）') + '</h4><div class="recovery-meta"><span>已确认提交：<code>' + escapeHTML(hash) + '</code></span><span>reflog 记录时间：' + escapeHTML(candidate.time || '未知') + '</span><span>reflog 选择器：<code>' + escapeHTML(candidate.source || '未知') + '</code></span>' + unreferenced + '</div><p class="muted">选择器表示这条 reflog 记录的位置，不能据此确认原分支名。</p><button type="button" class="primary" data-recovery-action="preview" data-recovery-index="' + index + '">预览并设置分支</button></article>';
      }).join('');
      detailsEl.innerHTML = '<h3>找回提交 · ' + escapeHTML(path) + '</h3><p class="notice">候选是 reflog 中仍可读取的提交对象。请先查看文件差异，再确认创建新分支；reflog 选择器不保证是原分支名，此操作不会移动或覆盖现有分支。</p>' + rows;
    }

    async function previewRecovery(index) {
      const candidate = detailsEl._recoveryCandidates && detailsEl._recoveryCandidates[index];
      const path = detailsEl.dataset.path;
      if (!candidate || !path) return;
      const requestID = ++detailsRequestID;
      detailsEl.innerHTML = '<h3>找回提交 · ' + escapeHTML(candidate.short_hash || candidate.hash) + '</h3><p class="muted">正在读取提交差异…</p>';
      try {
        const preview = await api('/api/worktrees/recovery/preview?' + new URLSearchParams({path, hash:candidate.hash}));
        if (requestID !== detailsRequestID) return;
        const files = preview.files || [];
        const fileRows = files.map(file => '<details class="preview-file"><summary><code>' + escapeHTML(file.path) + '</code> · ' + escapeHTML(file.status || '改动') + (file.binary ? ' · 二进制' : '') + '</summary>' + (file.binary ? '<div class="binary">二进制文件，无法显示文本差异</div>' : '<pre>' + escapeHTML(file.diff || '没有文本差异') + '</pre>') + '</details>').join('');
        const shortHash = candidate.short_hash || candidate.hash.slice(0, 12);
        detailsEl._recoveryCandidate = candidate;
        detailsEl.innerHTML = '<h3>提交预览 · ' + escapeHTML(shortHash) + '</h3><p class="notice">' + escapeHTML(preview.subject || candidate.subject || '（无提交说明）') + ' · 来源：' + escapeHTML(candidate.source || '未知') + ' · 时间：' + escapeHTML(candidate.time || '未知') + '</p>' + commitLocationsButton(preview.hash || candidate.hash) + '<div class="recovery-files">' + (fileRows || '<p class="muted">该提交没有文件差异。</p>') + '</div><form id="recovery-confirm-form" data-hash="' + escapeHTML(preview.hash || candidate.hash) + '"><label>新分支名称<input name="branch" required autocomplete="off" value="recovered/' + escapeHTML(shortHash) + '"></label><p class="notice">预览不会修改仓库。确认后会从此提交创建新分支。</p><div class="form-actions"><button class="primary" type="submit">确认找回</button><button type="button" data-recovery-action="cancel">取消</button></div><div id="recovery-message" class="message" role="status"></div></form>';
      } catch (error) {
        if (requestID !== detailsRequestID) return;
        detailsEl.innerHTML = '<h3>提交预览失败</h3><p class="message error">' + escapeHTML(error.message) + '</p><button type="button" data-recovery-action="cancel">返回候选列表</button>';
      }
    }

    async function submitRecovery(form) {
      const path = detailsEl.dataset.path;
      const hash = form.dataset.hash;
      const branch = form.elements.branch.value;
      const message = document.getElementById('recovery-message');
      const submit = form.querySelector('button[type="submit"]');
      submit.disabled = true;
      message.className = 'message';
      try {
        const branches = await api('/api/worktrees/branches?' + new URLSearchParams({path}));
        if (branches.includes(branch)) {
          message.className = 'message error';
          message.textContent = '本地分支“' + branch + '”已存在，未覆盖；请换一个名称。';
          return;
        }
      } catch (error) {
        message.className = 'message error';
        message.textContent = error.message;
        return;
      } finally {
        if (submit.isConnected) submit.disabled = false;
      }
      if (!window.confirm('确认从提交 ' + hash.slice(0, 12) + ' 创建新分支吗？\n\n新分支：' + branch + '\n不会移动或覆盖现有分支。')) return;
      submit.disabled = true;
      message.textContent = '正在创建找回分支…';
      try {
        const result = await api('/api/worktrees/recovery/recover', {
          method: 'POST',
          headers: {'Content-Type':'application/json'},
          body: JSON.stringify({path, hash, branch})
        });
        message.className = 'message success';
        message.textContent = '已创建分支 ' + result.branch + '，指向提交 ' + result.hash + '。';
      } catch (error) {
        message.className = 'message error';
        message.textContent = error.message;
      } finally {
        if (submit.isConnected) submit.disabled = false;
      }
    }

    function branchRenameImpact(currentBranch, newBranch, path) {
      const proposed = newBranch.trim() || '（尚未填写）';
      return '本地引用 refs/heads/' + currentBranch + ' 将重命名为 refs/heads/' + proposed + '。工作区 ' + path + ' 将继续使用该分支，目录、当前提交和文件内容保持不变；其他工作区及远端分支引用不变。';
    }

    function showBranchRename(item) {
      hidePatchEquivalence();
      detailsSection.hidden = false;
      selectedPath = item.path;
      detailsEl.dataset.path = item.path;
      detailsEl.innerHTML = '<h3>重命名分支 · ' + escapeHTML(item.path) + '</h3><form id="branch-rename-form" data-current-branch="' + escapeHTML(item.branch) + '"><input type="hidden" name="path" value="' + escapeHTML(item.path) + '"><div class="grid"><label>当前分支名称<input value="' + escapeHTML(item.branch) + '" readonly></label><label>新分支名称<input name="new_branch" required autocomplete="off" placeholder="输入新的本地分支名称"></label></div><p class="notice">提议名称：<code id="branch-rename-proposed">（尚未填写）</code></p><p class="notice" id="branch-rename-impact"></p><div class="form-actions"><button class="primary" type="submit">确认重命名</button></div><div id="branch-rename-message" class="message" role="status"></div></form>';
      const form = document.getElementById('branch-rename-form');
      const newBranchInput = form.elements.new_branch;
      const proposed = document.getElementById('branch-rename-proposed');
      const impact = document.getElementById('branch-rename-impact');
      const refreshImpact = () => {
        const newBranch = newBranchInput.value;
        proposed.textContent = newBranch || '（尚未填写）';
        impact.textContent = branchRenameImpact(item.branch, newBranch, item.path);
      };
      newBranchInput.addEventListener('input', refreshImpact);
      refreshImpact();
      newBranchInput.focus();
    }

    detailsEl.addEventListener('submit', async event => {
      const recoveryForm = event.target.closest('#recovery-confirm-form');
      if (recoveryForm) {
        event.preventDefault();
        await submitRecovery(recoveryForm);
        return;
      }
      const form = event.target.closest('#branch-rename-form');
      if (!form) return;
      event.preventDefault();
      const path = form.elements.path.value;
      const newBranch = form.elements.new_branch.value;
      const currentBranch = form.dataset.currentBranch;
      const impact = branchRenameImpact(currentBranch, newBranch, path);
      const confirmation = '确认重命名本地分支吗？\n\n当前名称：' + currentBranch + '\n新名称：' + newBranch + '\n\n影响：' + impact;
      if (!window.confirm(confirmation)) return;
      const submit = form.querySelector('button[type="submit"]');
      const message = document.getElementById('branch-rename-message');
      submit.disabled = true;
      message.className = 'message';
      message.textContent = '正在重命名分支…';
      try {
        const result = await api('/api/worktrees/rename', {
          method: 'POST',
          headers: {'Content-Type':'application/json'},
          body: JSON.stringify({path, new_branch: newBranch})
        });
        await loadWorktrees();
        await showStatus(path);
        detailsEl.insertAdjacentHTML('afterbegin', '<p class="message success">已将分支 ' + escapeHTML(result.old_branch) + ' 重命名为 ' + escapeHTML(result.new_branch) + '；工作区状态已刷新。</p>');
      } catch (error) {
        if (message.isConnected) {
          message.className = 'message error';
          message.textContent = error.message;
        }
      } finally {
        if (submit.isConnected) submit.disabled = false;
      }
    });

    async function showStatus(path, focusStashSearch = false) {
      hidePatchEquivalence();
      const requestID = ++detailsRequestID;
      reviewRequestID++;
      selectedPath = path;
      detailsSection.hidden = false;
      detailsEl.innerHTML = '<h3>文件状态 · ' + escapeHTML(path) + '</h3><p class="muted">正在读取…</p>';
      try {
        const result = await api('/api/worktrees/status?' + new URLSearchParams({path}));
        if (requestID !== detailsRequestID) return;
        let rows = result.files.map((file, index) => '<div class="file-row"><span><code>' + escapeHTML(file.path) + '</code> <span class="muted">' + escapeHTML(file.status) + '</span></span><button type="button" data-file-index="' + index + '">查看差异</button></div>').join('');
        detailsEl.innerHTML = '<h3>文件状态 · ' + escapeHTML(path) + '</h3>' + (rows || '<p class="muted">没有未提交改动。</p>') + '<div id="diff-output"></div>';
        detailsEl.dataset.path = path;
        detailsEl._files = result.files;
        setupStashFileSearch(path, focusStashSearch);
      } catch (error) {
        if (requestID !== detailsRequestID) return;
        detailsEl.innerHTML = '<h3>文件状态</h3><p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    function setupStashFileSearch(path, focusSearch) {
      detailsEl.insertAdjacentHTML('beforeend', '<div class="detail"><h3>查找暂存文件</h3>' +
        '<form id="stash-file-search"><label>文件路径<input type="search" name="query" placeholder="输入文件名或部分路径" required></label><button class="primary" type="submit">查找</button></form>' +
        '<p class="notice">在仓库的所有暂存中查找文件，选择版本与当前工作区比较。另存时通过浏览器下载，不会改动工作区或暂存。</p>' +
        '<div id="stash-file-results" aria-live="polite"></div><div id="stash-file-preview" aria-live="polite"></div></div>');
      const form = document.getElementById('stash-file-search');
      const results = document.getElementById('stash-file-results');
      const preview = document.getElementById('stash-file-preview');
      const input = form.elements.query;
      if (focusSearch) input.focus();
      input.addEventListener('input', () => {
        stashFileSearchRequestID++;
        stashFilePreviewRequestID++;
        results.replaceChildren();
        preview.replaceChildren();
      });
      form.addEventListener('submit', async event => {
        event.preventDefault();
        const requestID = ++stashFileSearchRequestID;
        stashFilePreviewRequestID++;
        preview.replaceChildren();
        const output = document.createElement('div');
        results.replaceChildren(output);
        output.innerHTML = '<p class="muted">正在查找暂存文件…</p>';
        try {
          const matches = await api('/api/stash-files?' + new URLSearchParams({query: input.value}));
          if (!output.isConnected || requestID !== stashFileSearchRequestID) return;
          if (!Array.isArray(matches) || matches.length === 0) {
            output.innerHTML = '<p class="muted">没有找到匹配的暂存文件。</p>';
            return;
          }
          const groups = groupStashFiles(matches);
          output.innerHTML = groups.map((group, index) => stashFileCard(group, index)).join('');
          output.querySelectorAll('[data-stash-file-group]').forEach((card, index) => {
            card._matches = groups[index];
            updateStashFileSelection(card, groups[index]);
          });
        } catch (error) {
          if (output.isConnected && requestID === stashFileSearchRequestID) {
            output.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
          }
        }
      });
      results.addEventListener('change', event => {
        const select = event.target.closest('[data-stash-file-version]');
        if (!select) return;
        const card = select.closest('[data-stash-file-group]');
        if (!card || !card._matches) return;
        stashFilePreviewRequestID++;
        updateStashFileSelection(card, card._matches);
        preview.innerHTML = '<p class="muted">版本已更改；如需比较，请重新预览。</p>';
      });
      results.addEventListener('click', async event => {
        const previewButton = event.target.closest('[data-stash-file-preview]');
        if (!previewButton) return;
        const card = previewButton.closest('[data-stash-file-group]');
        if (!card || !card._matches) return;
        const select = card.querySelector('[data-stash-file-version]');
        const match = card._matches[Number(select.value)];
        if (!match || match.deleted) return;
        const requestID = ++stashFilePreviewRequestID;
        preview.innerHTML = '<p class="muted">正在读取文件并比较…</p>';
        previewButton.disabled = true;
        try {
          const params = new URLSearchParams({
            ref: match.oid,
            file: match.path,
            version: match.version,
            path
          });
          const result = await api('/api/stash-files/preview?' + params);
          if (!preview.isConnected || !card.isConnected || requestID !== stashFilePreviewRequestID) return;
          renderStashFilePreview(preview, result);
        } catch (error) {
          if (preview.isConnected && card.isConnected && requestID === stashFilePreviewRequestID) {
            preview.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
          }
        } finally {
          if (previewButton.isConnected) previewButton.disabled = false;
        }
      });
    }

    function groupStashFiles(matches) {
      const groups = new Map();
      for (const match of matches) {
        const key = JSON.stringify([match.ref, match.oid, match.path]);
        if (!groups.has(key)) groups.set(key, []);
        groups.get(key).push(match);
      }
      return Array.from(groups.values());
    }

    function stashFileVersionLabel(version) {
      return ({worktree: '工作区版本', index: '暂存区版本', untracked: '未跟踪文件'}[version] || version || '未知版本');
    }

    function stashFileCard(matches, groupIndex) {
      const first = matches[0];
      const title = (first.ref || '暂存') + ' · ' + (first.path || '未知文件');
      const message = first.message ? ' · ' + first.message : '';
      const options = matches.map((match, index) => '<option value="' + index + '" data-version="' + escapeHTML(match.version || '') + '">' + escapeHTML(stashFileVersionLabel(match.version)) + '</option>').join('');
      return '<article class="stash-file-card" data-stash-file-group="' + groupIndex + '"><h4>' + escapeHTML(title) + '</h4>' +
        '<p class="muted">' + escapeHTML((first.branch || '未知分支') + message) + '</p>' +
        '<div class="stash-file-meta" data-stash-file-meta></div>' +
        '<div class="stash-file-controls"><label>文件版本<select data-stash-file-version>' + options + '</select></label>' +
        '<button type="button" data-stash-file-preview>与当前工作区比较</button>' +
        '<a class="button" data-stash-file-download>下载此版本</a></div>' +
        '<p class="message" data-stash-file-deleted hidden></p></article>';
    }

    function updateStashFileSelection(card, matches) {
      const select = card.querySelector('[data-stash-file-version]');
      const match = matches[Number(select.value)];
      if (!match) return;
      const date = match.date ? ' · ' + match.date : '';
      const status = match.status ? ' · 状态：' + match.status : '';
      const meta = card.querySelector('[data-stash-file-meta]');
      meta.textContent = stashFileVersionLabel(match.version) + status + ' · 分支：' + (match.branch || '未知分支') + date;
      const previewButton = card.querySelector('[data-stash-file-preview]');
      const downloadLink = card.querySelector('[data-stash-file-download]');
      const deletedMessage = card.querySelector('[data-stash-file-deleted]');
      previewButton.disabled = Boolean(match.deleted);
      downloadLink.hidden = Boolean(match.deleted);
      if (match.deleted) {
        deletedMessage.hidden = false;
        deletedMessage.textContent = '此版本记录该文件已删除，无法预览或下载。';
      } else {
        deletedMessage.hidden = true;
        deletedMessage.textContent = '';
        downloadLink.href = '/api/stash-files/download?' + new URLSearchParams({
          ref: match.oid,
          file: match.path,
          version: match.version
        });
      }
    }

    function renderStashFilePreview(container, result) {
      const size = Number(result.size || 0);
      const currentSize = Number(result.currentSize || 0);
      const currentState = result.currentExists ? '当前工作区文件大小：' + currentSize + ' 字节' : '当前工作区中不存在该文件。';
      const notes = [
        '暂存文件大小：' + size + ' 字节',
        currentState,
        size === 0 ? '此版本文件内容为空。' : '',
        result.currentExists && currentSize === 0 ? '当前工作区文件内容为空。' : ''
      ].filter(Boolean);
      let diff;
      if (result.binary) {
        diff = '<p class="binary">该文件包含二进制内容，无法显示文本差异。</p>';
      } else if (result.diff) {
        diff = '<pre>' + escapeHTML(result.diff) + '</pre>';
      } else {
        diff = '<p class="muted">没有可显示的文本差异。</p>';
      }
      container.innerHTML = '<section class="detail"><h3>与当前工作区比较</h3><p class="muted">' + escapeHTML(notes.join(' · ')) + '</p>' + diff + '</section>';
    }

    detailsEl.addEventListener('click', async event => {
      const syncButton = event.target.closest('button[data-sync-copy], button[data-sync-copy-command]');
      if (syncButton) {
        await copySyncCheckCommands(syncButton);
        return;
      }
      const locationsButton = event.target.closest('button[data-commit-locations]');
      if (locationsButton) {
        await showCommitLocations(detailsEl.dataset.path, locationsButton.dataset.commitLocations);
        return;
      }
      const recoveryButton = event.target.closest('button[data-recovery-action]');
      if (recoveryButton) {
        const action = recoveryButton.dataset.recoveryAction;
        if (action === 'preview') {
          await previewRecovery(Number(recoveryButton.dataset.recoveryIndex));
        } else if (action === 'cancel') {
          detailsRequestID++;
          renderRecoveryCandidates(detailsEl.dataset.path);
        }
        return;
      }
      const pickButton = event.target.closest('button[data-pick-action]');
      if (pickButton) {
        const action = pickButton.dataset.pickAction;
        if (action === 'preview') {
          await showPickPreview(detailsEl.dataset.path, pickButton.dataset.pickHash || '');
          return;
        }
        await handlePickAction(action, detailsEl.dataset.path, pickButton.dataset.pickHash || '');
        return;
      }
      const reviewButton = event.target.closest('button[data-review-file-index]');
      if (reviewButton) {
        const file = detailsEl._reviewFiles && detailsEl._reviewFiles[Number(reviewButton.dataset.reviewFileIndex)];
        if (file) showReviewDiff(file);
        return;
      }
      const clearReviewFilterButton = event.target.closest('button[data-review-clear-filter]');
      if (clearReviewFilterButton) {
        const select = detailsEl.querySelector('select[data-review-file-type]');
        if (select) select.value = '';
        detailsEl._reviewFileType = '';
        renderReviewRows();
        return;
      }
      const button = event.target.closest('button[data-file-index]');
      if (!button) return;
      const file = detailsEl._files && detailsEl._files[Number(button.dataset.fileIndex)];
      if (!file) return;
      const output = document.getElementById('diff-output');
      output.innerHTML = '<p class="muted">正在读取差异…</p>';
      try {
        const result = await api('/api/worktrees/diff?' + new URLSearchParams({path: detailsEl.dataset.path, file: file.path}));
        output.innerHTML = '<h3>差异 · ' + escapeHTML(result.path) + '</h3>' + (result.binary ? '<div class="binary">二进制文件，无法显示文本差异</div>' : '<pre></pre>');
        if (!result.binary) output.querySelector('pre').textContent = result.text || '没有文本差异';
      } catch (error) {
        output.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    });

    detailsEl.addEventListener('change', event => {
      const select = event.target.closest('select[data-review-file-type]');
      if (!select) return;
      detailsEl._reviewFileType = select.value;
      renderReviewRows();
    });

    function changeKinds(file) {
      const kinds = [];
      if (file.staged) kinds.push('已暂存');
      if (file.unstaged) kinds.push('未暂存');
      if (file.untracked) kinds.push('未跟踪');
      return kinds.length ? kinds.join('、') : (file.status || '改动');
    }

    async function loadStashPreview() {
      const requestID = ++stashPreviewRequestID;
      const path = stashWorktree.value;
      if (!path) {
        stashPreviewEl.innerHTML = '<p class="muted">请选择工作区以查看改动。</p>';
        return;
      }
      stashPreviewEl.innerHTML = '<p class="muted">正在读取改动预览…</p>';
      try {
        const result = await api('/api/stashes/preview?' + new URLSearchParams({path}));
        if (requestID !== stashPreviewRequestID || path !== stashWorktree.value) return;
        const files = result.files || [];
        const rows = files.map(file => '<details class="preview-file"><summary>' + escapeHTML(file.path) + ' · ' + escapeHTML(changeKinds(file)) + '</summary>' + (file.binary ? '<div class="binary">二进制文件，无法显示文本差异</div>' : '<pre>' + escapeHTML(file.diff || '没有文本差异') + '</pre>') + '</details>').join('');
        stashPreviewEl.innerHTML = '<p class="muted">' + escapeHTML(result.branch || '未知分支') + ' · ' + files.length + ' 个文件</p>' + (rows || '<p class="muted">当前工作区没有未提交改动。</p>');
      } catch (error) {
        if (requestID !== stashPreviewRequestID || path !== stashWorktree.value) return;
        stashPreviewEl.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    async function loadStashes() {
      stashListEl.innerHTML = '<p class="muted">正在读取 Git 暂存列表…</p>';
      try {
        stashes = await api('/api/stashes');
        if (!stashes.length) {
          stashListEl.innerHTML = '<p class="muted">仓库中没有暂存。</p>';
          return;
        }
        stashListEl.innerHTML = stashes.map((stash, index) => {
          const files = (stash.files || []).map(file => '<div><h4>' + escapeHTML(file.status) + ' · ' + escapeHTML(file.path) + '</h4>' + (file.binary ? '<div class="binary">二进制文件，无法显示文本差异</div>' : '<pre>' + escapeHTML(file.diff || '没有文本差异') + '</pre>') + '</div>').join('');
          const title = stash.message || stash.ref;
          const branch = stash.branch ? '来自分支 ' + stash.branch : '来源分支未知';
          const date = stash.date ? ' · ' + stash.date : '';
          return '<article class="stash-card"><div class="stash-head"><div><h4>' + escapeHTML(stash.ref) + ' · ' + escapeHTML(title) + '</h4><div class="muted">' + escapeHTML(branch + date) + ' · ' + (stash.files || []).length + ' 个文件</div></div></div><details class="stash-files"><summary>查看文件差异</summary>' + (files || '<p class="muted">没有可显示的文件差异。</p>') + '</details><div class="stash-controls"><button type="button" data-stash-action="apply" data-stash-index="' + index + '" class="primary">预览并恢复到所选工作区</button><button type="button" data-stash-action="drop" data-stash-index="' + index + '" class="danger">删除暂存</button></div></article>';
        }).join('');
      } catch (error) {
        stashListEl.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    stashWorktree.addEventListener('change', () => {
      cancelStashApply();
      loadStashPreview();
    });
    document.getElementById('refresh-stash-preview').addEventListener('click', loadStashPreview);
    document.getElementById('refresh-stashes').addEventListener('click', loadStashes);
    document.getElementById('stash-form').addEventListener('submit', async event => {
      event.preventDefault();
      const formElement = event.currentTarget;
      const form = new FormData(formElement);
      const path = stashWorktree.value;
      if (!path) return;
      stashMessage.className = 'message';
      stashMessage.textContent = '正在保存暂存…';
      try {
        const result = await api('/api/stashes', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({path, message:form.get('message'), include_untracked:form.has('include_untracked')})});
        stashMessage.className = 'message success';
        stashMessage.textContent = '已保存到 ' + result.ref + '：' + (result.message || form.get('message'));
        formElement.reset();
        await loadStashPreview();
        await loadStashes();
        await loadWorktrees();
      } catch (error) {
        stashMessage.className = 'message error';
        stashMessage.textContent = error.message;
      }
    });
    stashListEl.addEventListener('click', async event => {
      const action = event.target.closest('button[data-stash-action]');
      if (!action) return;
      const stash = stashes[Number(action.dataset.stashIndex)];
      if (!stash) return;
      if (action.dataset.stashAction === 'drop') {
        if (!window.confirm('确认删除暂存 ' + stash.ref + '（' + stash.message + '）？')) return;
        try {
          await api('/api/stashes/drop', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({ref:stash.ref})});
          stashMessage.className = 'message success';
          stashMessage.textContent = '已删除 ' + stash.ref + '。';
          await loadStashes();
        } catch (error) {
          stashMessage.className = 'message error';
          stashMessage.textContent = error.message;
        }
        return;
      }
      await prepareStashApply(stash);
    });

    stashApplyConfirmationEl.addEventListener('click', async event => {
      if (event.target.closest('[data-stash-apply-cancel]')) {
        cancelStashApply();
        return;
      }
      if (event.target.closest('[data-stash-apply-confirm]')) await confirmStashApply();
    });

    function stashIdentity(stash) {
      return stash.oid || stash.ref;
    }

    function findCurrentStash(entries, pending) {
      return entries.find(entry => stashIdentity(entry) === pending.identity);
    }

    function stashPreviewSnapshot(preview) {
      return JSON.stringify({
        path: preview.path,
        branch: preview.branch,
        files: (preview.files || []).map(file => ({
          path: file.path,
          status: file.status,
          staged: file.staged,
          unstaged: file.unstaged,
          untracked: file.untracked,
          binary: file.binary,
          diff: file.diff || ''
        }))
      });
    }

    function renderStashApplyConfirmation(message, unavailable) {
      const pending = pendingStashApply;
      if (!pending) return;
      const stash = pending.stash;
      const preview = pending.preview;
      const files = (preview && preview.files) || [];
      const rows = files.map(file => '<details class="preview-file"><summary>' + escapeHTML(file.path) + ' · ' + escapeHTML(changeKinds(file)) + '</summary>' + (file.binary ? '<div class="binary">二进制文件，无法显示文本差异</div>' : '<pre>' + escapeHTML(file.diff || '没有文本差异') + '</pre>') + '</details>').join('');
      const status = message ? '<p class="message' + (unavailable ? ' error' : '') + '" role="status">' + escapeHTML(message) + '</p>' : '';
      const changedNotice = pending.needsReconfirmation ? '<p class="notice">目标工作区的改动在确认期间发生变化。请检查下面更新后的预览，再次点击确认。</p>' : '';
      const busy = pending.busy;
      stashApplyConfirmationEl.hidden = false;
      stashApplyConfirmationEl.innerHTML = '<div class="stash-head"><h3>确认恢复暂存改动（git stash）</h3><button type="button" data-stash-apply-cancel' + (busy ? ' disabled' : '') + '>取消</button></div><dl><dt>仓库</dt><dd><code>' + escapeHTML(preview && preview.repository || '正在读取…') + '</code></dd><dt>暂存</dt><dd><code>' + escapeHTML(stash.ref) + '</code> · ' + escapeHTML(stash.message || '（无备注）') + (stash.date ? ' · ' + escapeHTML(stash.date) : '') + '</dd><dt>暂存 ID</dt><dd><code>' + escapeHTML(stash.oid || stash.ref) + '</code></dd><dt>目标工作区</dt><dd>' + escapeHTML(preview && preview.branch || '未知分支') + ' · <code>' + escapeHTML(pending.path) + '</code></dd></dl><h4>当前改动预览（已刷新）· ' + files.length + ' 个文件</h4>' + (rows || '<p class="muted">目标工作区当前没有未提交改动。</p>') + '<p class="notice">确认后只会应用暂存，不会删除原暂存。若出现冲突，暂存仍保留，请先处理目标工作区冲突。</p>' + changedNotice + status + '<div class="stash-controls"><button type="button" data-stash-apply-confirm class="primary"' + (busy || unavailable ? ' disabled' : '') + '>' + (busy ? '正在核对并应用…' : '确认应用暂存') + '</button></div>';
    }

    async function prepareStashApply(stash) {
      const path = stashWorktree.value;
      if (!path) return;
      const requestID = ++stashApplyRequestID;
      pendingStashApply = {identity: stashIdentity(stash), stash, path, preview: null, snapshot: '', busy: false, needsReconfirmation: false};
      stashApplyConfirmationEl.hidden = false;
      stashApplyConfirmationEl.innerHTML = '<h3>确认恢复暂存改动（git stash）</h3><p class="muted">正在刷新暂存列表和目标工作区改动…</p>';
      stashApplyConfirmationEl.scrollIntoView({behavior:'smooth', block:'nearest'});
      try {
        const [preview, entries] = await Promise.all([
          api('/api/stashes/preview?' + new URLSearchParams({path})),
          api('/api/stashes')
        ]);
        if (requestID !== stashApplyRequestID || !pendingStashApply) return;
        const current = findCurrentStash(entries, pendingStashApply);
        if (!current) {
          renderStashApplyConfirmation('暂存条目已不在最新列表中；未执行应用，请刷新列表后重试。', true);
          return;
        }
        pendingStashApply.stash = current;
        pendingStashApply.preview = preview;
        pendingStashApply.snapshot = stashPreviewSnapshot(preview);
        renderStashApplyConfirmation();
      } catch (error) {
        if (requestID !== stashApplyRequestID || !pendingStashApply) return;
        renderStashApplyConfirmation('无法刷新确认信息：' + error.message, true);
      }
    }

    function cancelStashApply() {
      if (pendingStashApply && pendingStashApply.busy) return;
      stashApplyRequestID++;
      pendingStashApply = null;
      stashApplyConfirmationEl.hidden = true;
      stashApplyConfirmationEl.innerHTML = '';
    }

    async function confirmStashApply() {
      const pending = pendingStashApply;
      if (!pending || pending.busy || pending.path !== stashWorktree.value) return;
      const requestID = ++stashApplyRequestID;
      pending.busy = true;
      renderStashApplyConfirmation();
      stashWorktree.disabled = true;
      stashMessage.className = 'message';
      stashMessage.textContent = '正在重新核对暂存和目标工作区…';
      try {
        const [preview, entries] = await Promise.all([
          api('/api/stashes/preview?' + new URLSearchParams({path:pending.path})),
          api('/api/stashes')
        ]);
        if (requestID !== stashApplyRequestID || pendingStashApply !== pending) return;
        const current = findCurrentStash(entries, pending);
        if (!current) {
          pending.busy = false;
          stashWorktree.disabled = false;
          renderStashApplyConfirmation('暂存条目已不在最新列表中；未执行应用，请刷新列表后重试。', true);
          return;
        }
        const changed = stashPreviewSnapshot(preview) !== pending.snapshot;
        pending.stash = current;
        pending.preview = preview;
        pending.busy = false;
        if (changed) {
          pending.snapshot = stashPreviewSnapshot(preview);
          pending.needsReconfirmation = true;
          stashWorktree.disabled = false;
          renderStashApplyConfirmation();
          stashMessage.textContent = '目标工作区改动已变化；请检查更新后的预览并再次确认。';
          return;
        }
        pending.busy = true;
        renderStashApplyConfirmation();
        stashMessage.textContent = '正在将 ' + current.ref + ' 应用到 ' + (preview.branch || '目标工作区') + '…';
        const result = await api('/api/stashes/apply', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({ref:current.ref, oid:current.oid, path:pending.path})});
        if (requestID !== stashApplyRequestID || pendingStashApply !== pending) return;
        pending.busy = false;
        stashWorktree.disabled = false;
        cancelStashApply();
        if (result.conflict) {
          showStashConflict(result);
        } else {
          stashMessage.className = 'message success';
          stashMessage.textContent = (result.message || '暂存已应用。') + ' 原暂存仍保留在暂存架中。';
        }
        await loadStashPreview();
        await loadStashes();
        await loadWorktrees();
      } catch (error) {
        if (requestID !== stashApplyRequestID || pendingStashApply !== pending) return;
        pending.busy = false;
        stashWorktree.disabled = false;
        if (error.body && (error.body.conflict || (error.body.conflict_files || []).length)) {
          cancelStashApply();
          showStashConflict(error.body);
          await loadWorktrees();
        } else {
          renderStashApplyConfirmation(error.message, true);
          stashMessage.className = 'message error';
          stashMessage.textContent = error.message;
        }
      }
    }

    function showStashConflict(result) {
      stashMessage.className = 'message error';
      const files = result.conflict_files || [];
      stashMessage.textContent = '应用时发生冲突，原暂存已保留。\n冲突文件：' + (files.length ? files.join('、') : 'Git 未返回冲突文件') + (result.message ? '\n\n' + result.message : '');
    }

    async function showPick(path) {
      hidePatchEquivalence();
      const requestID = ++detailsRequestID;
      pickPreviewRequestID++;
      reviewRequestID++;
      selectedPath = path;
      detailsSection.hidden = false;
      detailsEl.dataset.path = path;
      const targetWorktree = worktrees.find(item => item.path === path);
      const targetBranch = targetWorktree ? (targetWorktree.detached || !targetWorktree.branch ? '分离头指针' : targetWorktree.branch) : '未知分支';
      detailsEl.dataset.pickTargetBranch = targetBranch;
      detailsEl.innerHTML = '<h3>挑选其他分支提交 · 目标工作区分支：' + escapeHTML(targetBranch) + ' · ' + escapeHTML(path) + '</h3><p class="notice">查看状态和提交列表为只读操作，不修改索引或工作区；点击“应用此提交”才会写入。遇到冲突时，解决并暂存文件后继续，或放弃本次挑选。</p><div id="pick-status"></div><label>来源分支<select id="pick-branch" required><option>正在读取本地分支…</option></select></label><div id="pick-commits"><p class="muted">正在读取近期提交…</p></div><div id="pick-preview-output" aria-live="polite"></div><div id="pick-message" class="message" role="status"></div>';
      try {
        const status = await api('/api/worktrees/pick/status?' + new URLSearchParams({path}));
        if (requestID !== detailsRequestID) return;
        renderPickStatus(status);
        const branches = await api('/api/worktrees/pick/branches?' + new URLSearchParams({path}));
        if (requestID !== detailsRequestID) return;
        const select = document.getElementById('pick-branch');
        select.replaceChildren();
        for (const branch of branches) {
          const option = document.createElement('option');
          option.value = branch;
          option.textContent = branch;
          select.append(option);
        }
        if (!branches.length) {
          document.getElementById('pick-commits').innerHTML = '<p class="muted">当前仓库没有本地分支。</p>';
          return;
        }
        const current = (worktrees.find(item => item.path === path) || {}).branch;
        select.value = branches.find(branch => branch !== current) || branches[0];
        select.addEventListener('change', () => loadPickCommits(path, select.value, requestID));
        await loadPickCommits(path, select.value, requestID);
      } catch (error) {
        if (requestID !== detailsRequestID) return;
        document.getElementById('pick-commits').innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    function renderPickStatus(result) {
      const status = document.getElementById('pick-status');
      if (!status) return;
      detailsEl.dataset.pickPending = result.pending ? 'true' : 'false';
      detailsEl.querySelectorAll('[data-pick-action="apply"]').forEach(button => {
        button.disabled = result.pending;
      });
      if (!result.pending) {
        status.innerHTML = '';
        return;
      }
      const files = (result.conflict_files || []).map(file => '<li><code>' + escapeHTML(file) + '</code></li>').join('');
      const pickControls = result.operation === 'cherry-pick' ? '<div class="stash-controls"><button type="button" data-pick-action="continue" class="primary">解决并暂存后继续</button><button type="button" data-pick-action="abort" class="danger">放弃挑选</button></div>' : '<p>请先在 Git 中完成或放弃该操作，再挑选提交。</p>';
      status.innerHTML = '<div class="message error">已有未完成的 Git 操作' + (result.operation ? '（' + escapeHTML(result.operation) + '）' : '') + '。' + (result.message ? '<p>' + escapeHTML(result.message) + '</p>' : '') + (files ? '<p>冲突文件：</p><ul>' + files + '</ul>' : '') + pickControls + '</div>';
    }

    async function loadPickCommits(path, branch, requestID) {
      const listID = ++pickListRequestID;
      const list = document.getElementById('pick-commits');
      if (!list) return;
      pickPreviewRequestID++;
      const previewOutput = document.getElementById('pick-preview-output');
      if (previewOutput) previewOutput.innerHTML = '';
      list.innerHTML = '<p class="muted">正在读取 ' + escapeHTML(branch) + ' 的近期提交…</p>';
      try {
        const commits = await api('/api/worktrees/pick/commits?' + new URLSearchParams({path, branch}));
        if (requestID !== detailsRequestID || listID !== pickListRequestID) return;
        if (!commits.length) {
          list.innerHTML = '<p class="muted">该分支没有可显示的提交。</p>';
          return;
        }
        list.innerHTML = commits.map(item => {
          const files = (item.files || []).map(file => '<li>' + escapeHTML(file.status || '改动') + ' · <code>' + escapeHTML(file.path) + '</code></li>').join('');
          const hash = item.hash || '';
          return '<article class="pick-card"><h4>' + escapeHTML(item.subject || '（无提交说明）') + '</h4><div class="pick-meta"><code>' + escapeHTML(hash.slice(0, 12)) + '</code> · ' + escapeHTML(item.author || '作者未知') + ' · ' + escapeHTML(item.date || '时间未知') + '</div>' + (files ? '<ul>' + files + '</ul>' : '<p class="muted">没有变更文件信息。</p>') + '<div class="actions">' + commitLocationsButton(hash) + '<button type="button" data-pick-action="preview" data-pick-hash="' + escapeHTML(hash) + '">查看提交差异并确认</button></div></article>';
        }).join('');
      } catch (error) {
        if (requestID !== detailsRequestID || listID !== pickListRequestID) return;
        list.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    async function showPickPreview(path, hash) {
      const output = document.getElementById('pick-preview-output');
      const branchInput = document.getElementById('pick-branch');
      if (!output || !branchInput || !hash) return;
      const branch = branchInput.value;
      if (!branch) return;
      const requestID = ++pickPreviewRequestID;
      output.className = 'pick-preview-output';
      output.innerHTML = '<p class="muted">正在读取提交差异…</p>';
      try {
        const preview = await api('/api/worktrees/pick/diff?' + new URLSearchParams({path, branch, hash}));
        if (requestID !== pickPreviewRequestID || detailsEl.dataset.path !== path) return;
        const files = (preview.files || []).map(file => '<li>' + escapeHTML(file.status || '改动') + ' · <code>' + escapeHTML(file.path) + '</code></li>').join('');
        const pending = detailsEl.dataset.pickPending === 'true' ? ' disabled' : '';
        const targetBranch = detailsEl.dataset.pickTargetBranch || '未知分支';
        output.innerHTML = '<section class="detail"><h3>提交差异 · <code>' + escapeHTML((preview.hash || hash).slice(0, 12)) + '</code></h3><p class="pick-meta">' + escapeHTML(preview.subject || '（无提交说明）') + ' · ' + escapeHTML(preview.author || '作者未知') + ' · ' + escapeHTML(preview.date || '时间未知') + '</p><p class="pick-meta">来源分支：' + escapeHTML(branch) + ' → 目标工作区分支：' + escapeHTML(targetBranch) + '</p>' + (files ? '<ul>' + files + '</ul>' : '<p class="muted">没有变更文件信息。</p>') + (preview.diff ? '<pre>' + escapeHTML(preview.diff) + '</pre>' : '<p class="muted">该提交没有文本差异。</p>') + '<div class="actions"><button type="button" class="primary" data-pick-action="apply" data-pick-hash="' + escapeHTML(preview.hash || hash) + '"' + pending + '>应用此提交</button></div><p class="notice">预览不会修改仓库。确认后可应用此提交。</p></section>';
      } catch (error) {
        if (requestID !== pickPreviewRequestID) return;
        output.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    function showPickResult(result, fallback) {
      const message = document.getElementById('pick-message');
      if (!message) return;
      const files = result.conflict_files || [];
      message.className = 'message ' + (result.conflict || result.pending ? 'error' : result.applied || result.aborted ? 'success' : '');
      message.textContent = result.message || fallback || (result.applied ? '提交已应用。' : result.aborted ? '已放弃本次挑选。' : '操作已完成。');
      if (files.length) message.textContent += '\n冲突文件：\n' + files.join('\n');
      renderPickStatus(result);
    }

    async function handlePickAction(action, path, hash) {
      const message = document.getElementById('pick-message');
      if (action === 'abort' && !window.confirm('确认放弃当前挑选并恢复工作区吗？')) return;
      if (message) {
        message.className = 'message';
        message.textContent = action === 'apply' ? '正在应用提交…' : action === 'continue' ? '正在继续挑选提交…' : '正在放弃挑选…';
      }
      const endpoint = action === 'apply' ? '/api/worktrees/pick/apply' : '/api/worktrees/pick/' + action;
      const body = action === 'apply' ? {path, branch: document.getElementById('pick-branch').value, hash} : {path};
      try {
        const result = await api(endpoint, {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)});
        showPickResult(result);
      } catch (error) {
        if (error.body && (error.body.pending || error.body.conflict || (error.body.conflict_files || []).length)) {
          showPickResult(error.body, error.message);
        } else if (message) {
          message.className = 'message error';
          message.textContent = error.message;
        }
      }
      await loadWorktrees();
    }

    async function showCompare(path) {
      hidePatchEquivalence();
      const requestID = ++detailsRequestID;
      reviewRequestID++;
      mergePreviewRequestID++;
      branchDiffRequestID++;
      selectedPath = path;
      detailsSection.hidden = false;
      const worktree = worktrees.find(item => item.path === path);
      const main = worktrees.find(item => item.is_main);
      detailsEl.innerHTML = '<h3>改动审阅 · ' + escapeHTML(path) + '</h3><form id="review-form"><div class="review-controls"><label>本地基准分支<select name="base" required><option>正在读取分支…</option></select></label><div class="scope-choice"><label><input type="radio" name="scope" value="committed" checked> 已提交</label><label><input type="radio" name="scope" value="uncommitted"> 未提交</label></div><button class="primary" type="submit">查看改动</button></div></form><div id="review-output"></div><div class="detail"><h3>合并预览</h3><p class="notice">生成来源分支合入目标分支后的文件变化预览，不会执行合并或切换分支；Git 可能写入计算用对象，但不会改动引用、索引或工作区。</p><form id="merge-preview-form"><div class="merge-preview-controls"><label>来源分支<select name="source" required disabled><option>正在读取分支…</option></select></label><span aria-hidden="true">→</span><label>目标分支<select name="target" required disabled><option>正在读取分支…</option></select></label><button class="primary" type="submit" disabled>查看合并预览</button></div></form><div id="merge-preview-result" aria-live="polite"></div></div><div class="detail"><h3>分支差异与补丁</h3><p class="notice">比较本地分支默认按共同基线（merge-base）生成三点差异；可输入任意 commit-ish，也可填写 base..target 精确比较两个提交快照。此操作不会执行合并、切换分支或修改工作区。</p><form id="branch-diff-form"><div class="branch-diff-controls"><label>基准端点（分支 / tag / 提交）<input name="base" type="text" autocomplete="off" placeholder="main 或 HEAD~1"></label><label>目标端点（分支 / tag / 提交）<input name="target" type="text" autocomplete="off" placeholder="feature 或 abc123"></label><label>精确范围（可选；填写后优先使用）<input name="range" type="text" autocomplete="off" placeholder="main..feature"></label><button class="primary" type="submit" disabled>比较分支</button></div></form><div id="branch-diff-result" aria-live="polite"></div><a id="branch-diff-download" class="branch-diff-download" hidden download="branch-diff.patch">下载 Git 补丁</a><a id="branch-diff-markdown" class="branch-diff-download" hidden download="branch-diff.md">下载 Markdown 报告</a></div>';
      const form = document.getElementById('review-form');
      form.elements.base.required = false;
      form.elements.base.parentElement.firstChild.textContent = '审阅目标（本地 / 远程跟踪引用）';
      form.insertAdjacentHTML('beforebegin', '<div id="review-sync-readiness">' + renderSyncReadiness(worktree || {path}) + '</div>');
      const mergeForm = document.getElementById('merge-preview-form');
      const branchDiffForm = document.getElementById('branch-diff-form');
      mergeForm.addEventListener('submit', event => {
        event.preventDefault();
        loadMergePreview(path, mergeForm);
      });
      branchDiffForm.addEventListener('submit', event => {
        event.preventDefault();
        loadBranchDiff(path, branchDiffForm);
      });
      try {
        const [branches, reviewTargets] = await Promise.all([
          api('/api/worktrees/branches?' + new URLSearchParams({path})),
          api('/api/worktrees/review/targets?' + new URLSearchParams({path}))
        ]);
        if (requestID !== detailsRequestID) return;
        const select = form.elements.base;
        select.replaceChildren();
        const upstreamOption = document.createElement('option');
        upstreamOption.value = '';
        upstreamOption.textContent = '使用上游（未配置时无法比较）';
        select.append(upstreamOption);
        for (const target of reviewTargets) {
          const option = document.createElement('option');
          option.value = target;
          option.textContent = target;
          select.append(option);
        }
        const sourceSelect = mergeForm.elements.source;
        const targetSelect = mergeForm.elements.target;
        sourceSelect.replaceChildren();
        targetSelect.replaceChildren();
        for (const branch of branches) {
          const sourceOption = document.createElement('option');
          sourceOption.value = branch;
          sourceOption.textContent = branch;
          sourceSelect.append(sourceOption);
          const targetOption = document.createElement('option');
          targetOption.value = branch;
          targetOption.textContent = branch;
          targetSelect.append(targetOption);
        }
        const preferred = [worktree && worktree.target, main && main.branch].find(value => value && reviewTargets.includes(value));
        select.value = preferred || reviewTargets.find(branch => branch !== (worktree && worktree.branch)) || '';
        const sourceBranch = worktree && branches.includes(worktree.branch) ? worktree.branch : branches[0] || '';
        const targetBranch = main && branches.includes(main.branch) && main.branch !== sourceBranch
          ? main.branch
          : branches.find(branch => branch !== sourceBranch) || sourceBranch;
        sourceSelect.value = sourceBranch;
        targetSelect.value = targetBranch;
        sourceSelect.disabled = false;
        targetSelect.disabled = false;
        mergeForm.querySelector('button[type="submit"]').disabled = branches.length < 2;
        const diffBase = main && branches.includes(main.branch) && main.branch !== sourceBranch
          ? main.branch
          : branches.find(branch => branch !== sourceBranch) || sourceBranch;
        branchDiffForm.elements.base.value = diffBase;
        branchDiffForm.elements.target.value = sourceBranch;
        branchDiffForm.querySelector('button[type="submit"]').disabled = !branches.length;
        if (branches.length < 2) {
          document.getElementById('merge-preview-result').innerHTML = '<p class="muted">至少需要两个不同的本地分支进行预览。</p>';
        }
      } catch (error) {
        if (requestID !== detailsRequestID) return;
        document.getElementById('review-output').innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
        document.getElementById('merge-preview-result').innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
        return;
      }
      const refresh = () => loadReview(path, form.elements.base.value, form.elements.scope.value);
      form.addEventListener('submit', event => {
        event.preventDefault();
        refresh();
      });
      form.addEventListener('change', event => {
        if (event.target.name === 'base' || event.target.name === 'scope') refresh();
      });
      refresh();
    }

    async function loadMergePreview(path, form) {
      if (!form.isConnected) return;
      const source = form.elements.source.value;
      const target = form.elements.target.value;
      const resultEl = document.getElementById('merge-preview-result');
      const requestID = ++mergePreviewRequestID;
      if (!source || !target) {
        resultEl.innerHTML = '<p class="message error">请选择来源分支和目标分支。</p>';
        return;
      }
      if (source === target) {
        resultEl.innerHTML = '<p class="message error">来源分支和目标分支必须不同。</p>';
        return;
      }
      resultEl.innerHTML = '<p class="muted">正在生成只读预览…</p>';
      const submit = form.querySelector('button[type="submit"]');
      submit.disabled = true;
      try {
        const result = await api('/api/worktrees/merge-preview?' + new URLSearchParams({path, source, target}));
        if (requestID !== mergePreviewRequestID || !form.isConnected) return;
        renderMergePreview(result, resultEl);
      } catch (error) {
        if (requestID !== mergePreviewRequestID || !form.isConnected) return;
        resultEl.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      } finally {
        if (requestID === mergePreviewRequestID && form.isConnected) submit.disabled = false;
      }
    }

    async function loadBranchDiff(path, form) {
      if (!form.isConnected) return;
      const base = form.elements.base.value;
      const target = form.elements.target.value;
      const comparisonRange = form.elements.range.value.trim();
      const resultEl = document.getElementById('branch-diff-result');
      const download = document.getElementById('branch-diff-download');
      const markdownDownload = document.getElementById('branch-diff-markdown');
      const requestID = ++branchDiffRequestID;
      download.hidden = true;
      download.removeAttribute('href');
      markdownDownload.hidden = true;
      markdownDownload.removeAttribute('href');
      markdownDownload.onclick = null;
      if (!comparisonRange && (!base.trim() || !target.trim())) {
        resultEl.innerHTML = '<p class="message error">请填写基准端点和目标端点，或填写 base..target 范围。</p>';
        return;
      }
      resultEl.innerHTML = '<p class="muted">正在比较分支…</p>';
      const submit = form.querySelector('button[type="submit"]');
      submit.disabled = true;
      try {
        const query = new URLSearchParams({path});
        if (comparisonRange) query.set('range', comparisonRange);
        else {
          query.set('base', base.trim());
          query.set('target', target.trim());
        }
        const result = await api('/api/worktrees/branch-diff?' + query);
        if (requestID !== branchDiffRequestID || !form.isConnected) return;
        renderBranchDiff(result, resultEl);
        download.href = '/api/worktrees/branch-diff/patch?' + query;
        download.hidden = false;
        markdownDownload.href = '/api/worktrees/branch-diff/markdown?' + query;
        markdownDownload.onclick = event => {
          event.preventDefault();
          const note = resultEl.querySelector('#branch-diff-note').value;
          const report = result.markdown_report + (note.trim() ? '\n## 评审备注\n\n' + note + '\n' : '');
          const objectURL = URL.createObjectURL(new Blob([report], {type: 'text/markdown;charset=utf-8'}));
          const link = document.createElement('a');
          link.href = objectURL;
          link.download = 'branch-diff.md';
          document.body.append(link);
          link.click();
          link.remove();
          setTimeout(() => URL.revokeObjectURL(objectURL), 1000);
        };
        markdownDownload.hidden = false;
      } catch (error) {
        if (requestID !== branchDiffRequestID || !form.isConnected) return;
        resultEl.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      } finally {
        if (requestID === branchDiffRequestID && form.isConnected) submit.disabled = false;
      }
    }

    function gitDiffNewPath(header, files, section) {
      const prefix = 'diff --git ';
      if (!header.startsWith(prefix)) return '';
      let cursor = prefix.length;
      const encoder = new TextEncoder();
      const readPath = (expected, input = header) => {
        if (input[cursor] !== '"') {
          if (!input.startsWith(expected, cursor)) return '';
          cursor += expected.length;
          return expected;
        }
        cursor++;
        const bytes = [];
        while (cursor < input.length && input[cursor] !== '"') {
          const codePoint = input.codePointAt(cursor);
          const character = String.fromCodePoint(codePoint);
          cursor += character.length;
          if (character !== '\\') {
            bytes.push(...encoder.encode(character));
            continue;
          }
          if (cursor >= input.length) return '';
          const escaped = input[cursor++];
          const escapedBytes = {'\\': 92, '"': 34, a: 7, b: 8, t: 9, n: 10, v: 11, f: 12, r: 13};
          if (escaped in escapedBytes) bytes.push(escapedBytes[escaped]);
          else if (/[0-7]/.test(escaped)) {
            let octal = escaped;
            while (cursor < input.length && octal.length < 3 && /[0-7]/.test(input[cursor])) octal += input[cursor++];
            bytes.push(parseInt(octal, 8));
          } else bytes.push(...encoder.encode(escaped));
        }
        if (input[cursor] !== '"') return '';
        cursor++;
        return new TextDecoder().decode(new Uint8Array(bytes));
      };
      const lines = section.split('\n');
      const oldPathLine = lines.find(line => line.startsWith('rename from ') || line.startsWith('copy from '));
      const newPathLine = lines.find(line => line.startsWith('rename to ') || line.startsWith('copy to '));
      for (const file of files) {
        if (file.old_path && (!oldPathLine || !newPathLine)) continue;
        const oldPath = file.old_path || file.path;
        cursor = prefix.length;
        if (readPath('a/' + oldPath) !== 'a/' + oldPath || header[cursor] !== ' ') continue;
        cursor++;
        if (readPath('b/' + file.path) !== 'b/' + file.path || cursor !== header.length) continue;
        if (oldPathLine) {
          cursor = oldPathLine.startsWith('rename ') ? 'rename from '.length : 'copy from '.length;
          if (readPath(oldPath, oldPathLine) !== oldPath || cursor !== oldPathLine.length) continue;
        }
        if (newPathLine) {
          cursor = newPathLine.startsWith('rename ') ? 'rename to '.length : 'copy to '.length;
          if (readPath(file.path, newPathLine) !== file.path || cursor !== newPathLine.length) continue;
        }
        return file.path;
      }
      return '';
    }

    function branchDiffPatchMap(patch, files) {
      const patches = new Map();
      for (const section of patch.split(/(?=^diff --git )/m)) {
        if (!section.startsWith('diff --git ')) continue;
        const newline = section.indexOf('\n');
        const header = newline < 0 ? section : section.slice(0, newline);
        const path = gitDiffNewPath(header, files, section);
        if (path) patches.set(path, section);
      }
      return patches;
    }

    function renderBranchDiff(result, resultEl) {
      const base = result.base || '';
      const target = result.target || '';
      const comparisonMode = result.comparison_mode || 'three_dot';
      const exactEndpoints = comparisonMode === 'exact_endpoints';
      const comparisonRange = result.comparison_range || (exactEndpoints ? base + '..' + target : base + '...' + target);
      const mergeBase = result.merge_base || '';
      const baseCommits = result.base_commits || [];
      const targetCommits = result.target_commits || [];
      const insertions = Number(result.insertions) || 0;
      const deletions = Number(result.deletions) || 0;
      const files = result.files || [];
      const conflicts = result.conflict_files || [];
      const patch = result.patch || '';
      const patchFiles = branchDiffPatchMap(patch, files);
      const rows = files.map(file => {
        const filePatch = patchFiles.get(file.path) || '';
        const pathLabel = file.old_path
          ? '<code>' + escapeHTML(file.old_path) + '</code> → <code>' + escapeHTML(file.path) + '</code>'
          : '<code>' + escapeHTML(file.path) + '</code>';
        const preview = file.binary
          ? '<p class="muted">二进制文件，无法显示文本差异。</p>'
          : filePatch
            ? '<pre>' + escapeHTML(filePatch) + '</pre>'
            : '<p class="muted">没有可显示的文件差异。</p>';
        return '<details class="branch-diff-file-detail"><summary>' + pathLabel + '<span>' + escapeHTML(file.status) + (file.binary ? ' · 二进制' : '') + ' · +' + (Number(file.additions) || 0) + ' −' + (Number(file.deletions) || 0) + '</span></summary>' + preview + '</details>';
      }).join('');
      const commitList = (title, commits) => '<section class="branch-diff-commits"><h4>' + title + '（' + commits.length + '）</h4>' + (commits.length
        ? '<ul>' + commits.map(commit => '<li><code>' + escapeHTML(commit.hash) + '</code> ' + escapeHTML(commit.subject) + '</li>').join('') + '</ul>'
        : '<p class="muted">无提交。</p>') + '</section>';
      const patchPreview = patch
        ? '<details class="patch-diff branch-diff-patch"><summary>查看统一差异</summary><pre>' + escapeHTML(patch) + '</pre></details>'
        : '<p class="muted">没有文本补丁可预览。</p>';
      const rangeSummary = exactEndpoints
        ? '<span>精确范围：<code>' + escapeHTML(comparisonRange) + '</code></span>'
        : '<span>共同基线：<code>' + escapeHTML(mergeBase) + '</code></span><span>领先提交数：' + targetCommits.length + '</span><span>落后提交数：' + baseCommits.length + '</span>';
      const commitLists = exactEndpoints ? '' : commitList('基准分支提交', baseCommits) + commitList('目标分支提交', targetCommits);
      const conflictNotice = exactEndpoints ? '' : conflicts.length
        ? '<p class="message error">合并预览发现冲突：' + escapeHTML(conflicts.join('、')) + '</p>'
        : '<p class="muted">合并预览未发现冲突。</p>';
      resultEl.innerHTML = '<p class="merge-direction">方向：' + escapeHTML(base) + ' → ' + escapeHTML(target) + '</p><div class="branch-diff-summary"><strong>差异摘要</strong><span>比较方式：' + (exactEndpoints ? '精确端点' : '相对共同基线') + '</span>' + rangeSummary + '<span>变更文件：' + files.length + '</span><span>新增行：' + insertions + '</span><span>删除行：' + deletions + '</span></div>' + commitLists + '<h4>变更文件</h4>' + (rows || '<p class="muted">没有变更文件。</p>') + patchPreview + conflictNotice + '<label>评审备注<textarea id="branch-diff-note" data-review-note rows="4" aria-describedby="branch-diff-note-help"></textarea></label><p id="branch-diff-note-help" class="notice">仅在当前页的当前比较中保留，重新比较或刷新页面后清空。</p>';
      const compareURL = !exactEndpoints && typeof result.compare_url === 'string' ? result.compare_url.trim() : '';
      if (compareURL) {
        const compareLink = document.createElement('div');
        compareLink.className = 'branch-diff-compare-link';
        const link = document.createElement('a');
        link.href = compareURL;
        link.target = '_blank';
        link.rel = 'noopener noreferrer';
        link.textContent = compareURL;
        const copy = document.createElement('button');
        copy.type = 'button';
        copy.textContent = '复制 Compare 链接';
        const status = document.createElement('span');
        status.setAttribute('role', 'status');
        status.setAttribute('aria-live', 'polite');
        copy.addEventListener('click', async () => {
          try {
            await navigator.clipboard.writeText(compareURL);
            status.textContent = '已复制 Compare 链接。';
          } catch (_) {
            status.textContent = '复制失败，请手动复制 Compare 链接：' + compareURL;
          }
        });
        compareLink.append(link, copy, status);
        resultEl.prepend(compareLink);
      } else if (typeof result.compare_error === 'string' && result.compare_error.trim()) {
        const notice = document.createElement('p');
        notice.className = 'notice';
        notice.textContent = result.compare_error;
        resultEl.prepend(notice);
      }
    }

    function renderMergePreview(result, resultEl) {
      const source = result.source_branch ?? result.SourceBranch ?? result.sourceBranch ?? '';
      const sourceOID = result.source_oid ?? result.SourceOID ?? result.sourceOID ?? '';
      const target = result.target_branch ?? result.TargetBranch ?? result.targetBranch ?? '';
      const targetOID = result.target_oid ?? result.TargetOID ?? result.targetOID ?? '';
      const status = result.status ?? result.Status ?? '状态未知';
      const files = result.files ?? result.Files ?? [];
      const conflicts = result.conflicts ?? result.Conflicts ?? [];
      const rows = files.map(file => {
        const path = file.path ?? file.Path ?? '';
        const status = file.status ?? file.Status ?? '状态未知';
        return '<div class="merge-file"><code>' + escapeHTML(path) + '</code><span>状态：' + escapeHTML(status) + '</span></div>';
      }).join('');
      const conflictRows = conflicts.map(conflict => {
        const path = conflict.path ?? conflict.Path ?? '';
        const base = conflict.base ?? conflict.Base ?? '';
        const targetContent = conflict.target ?? conflict.Target ?? '';
        const sourceContent = conflict.source ?? conflict.Source ?? '';
        return '<details class="merge-conflict"><summary>冲突文件 · ' + escapeHTML(path) + '</summary><h4>目标分支内容</h4><pre>' + escapeHTML(targetContent) + '</pre><h4>来源分支内容</h4><pre>' + escapeHTML(sourceContent) + '</pre><h4>共同基线内容</h4><pre>' + escapeHTML(base) + '</pre></details>';
      }).join('');
      resultEl.innerHTML = '<p class="merge-direction">方向：' + escapeHTML(source) + ' → ' + escapeHTML(target) + '</p><p>来源提交：<code>' + escapeHTML(sourceOID) + '</code></p><p>目标提交：<code>' + escapeHTML(targetOID) + '</code></p><p>状态：' + escapeHTML(status) + '</p><h4>受影响文件（' + files.length + '）</h4>' + (rows || '<p class="muted">没有受影响的文件。</p>') + (conflicts.length ? '<h4>冲突内容（' + conflicts.length + '）</h4>' + conflictRows : '<p class="muted">没有冲突文件。</p>');
    }

    async function loadReview(path, base, scope) {
      const requestID = ++reviewRequestID;
      const output = document.getElementById('review-output');
      if (!output) return;
      output.innerHTML = '<p class="muted">正在读取改动…</p>';
      try {
        const result = await api('/api/worktrees/review?' + new URLSearchParams({path, base, scope}));
        if (requestID !== reviewRequestID) return;
        const syncPanel = document.getElementById('review-sync-readiness');
        if (syncPanel) syncPanel.innerHTML = renderSyncReadiness(worktrees.find(item => item.path === path) || {path}, result.sync);
        const files = result.files || [];
        detailsEl._reviewFiles = files;
        detailsEl._reviewSyncUncomparable = scope !== 'uncommitted' && result.sync && result.sync.status === 'uncomparable';
        detailsEl._reviewFileType = '';
        output.innerHTML = '<div class="review-summary"><span>' + escapeHTML(result.head) + ' 对比 ' + escapeHTML(result.base) + '</span><span>' + files.length + ' 个文件</span><span>+ ' + result.additions + ' / − ' + result.deletions + '</span></div><div class="review-filter"><label>文件类型<select data-review-file-type><option value="">全部类型</option><option value="code">代码</option><option value="config">配置</option><option value="docs">文档</option><option value="other">其他</option></select></label><button type="button" data-review-clear-filter>清除筛选</button></div><div id="review-file-list"></div><div id="review-diff"></div>';
        if (!files.length && detailsEl._reviewSyncUncomparable) output.querySelector('.review-summary').textContent = '同步状态无法比较；未生成可靠的分支差异，不能认定没有改动。';
        output.insertAdjacentHTML('afterbegin', '<p class="notice">本次审阅基于本地引用：' + escapeHTML(result.base) + '。未执行 fetch，远端状态未知。</p>');
        renderReviewRows();
      } catch (error) {
        if (requestID !== reviewRequestID) return;
        output.innerHTML = '<p class="message error">' + escapeHTML(error.message) + '</p>';
      }
    }

    function renderReviewRows() {
      const list = document.getElementById('review-file-list');
      if (!list) return;
      const files = detailsEl._reviewFiles || [];
      const selectedType = detailsEl._reviewFileType || '';
      const rows = files.map((file, index) => ({file, index})).filter(({file}) => !selectedType || file.type === selectedType).map(({file, index}) => '<div class="review-file"><span><code>' + escapeHTML(file.path) + '</code> · ' + escapeHTML(file.status) + (file.binary ? ' · 二进制' : '') + '</span><button type="button" data-review-file-index="' + index + '">查看差异</button></div>').join('');
      list.innerHTML = rows || '<p class="muted">' + (files.length ? '当前文件类型下没有可比较的改动。' : detailsEl._reviewSyncUncomparable ? '无法可靠比较，请按上方同步状态说明检查目标与引用。' : '没有可比较的改动。') + '</p>';
    }

    function showReviewDiff(file) {
      const output = document.getElementById('review-diff');
      if (!output) return;
      output.innerHTML = '<h4>' + escapeHTML(file.path) + '</h4>' + (file.binary ? '<div class="binary">二进制文件，无法显示文本差异</div>' : '<pre>' + escapeHTML(file.diff || '没有文本差异') + '</pre>');
    }

    async function removeWorktree(path) {
      const accepted = window.confirm('确认移除这个干净的工作区目录吗？\n\n只会移除目录，不会删除分支：' + path);
      if (!accepted) return;
      try {
        await api('/api/worktrees/remove', {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({path, confirmed:true})});
        detailsSection.hidden = true;
        createMessage.className = 'message success';
        createMessage.textContent = '工作区目录已移除，分支仍然保留。';
        await loadWorktrees();
      } catch (error) {
        createMessage.className = 'message error';
        createMessage.textContent = error.message;
      }
    }

    loadWorktrees();
  </script>
</body>
</html>`
