// Package branch_review reads committed and uncommitted changes in a Git
// worktree for the workspace review page and CLI.
package branch_review

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/sync_readiness"
)

// Scope selects which changes to show.
type Scope string

// FileType is a stable, coarse classification of a changed file.
type FileType string

const (
	FileTypeCode   FileType = "code"
	FileTypeConfig FileType = "config"
	FileTypeDocs   FileType = "docs"
	FileTypeOther  FileType = "other"

	// ScopeCommitted compares the selected target branch with committed changes
	// on the current branch, using Git's three-dot (merge-base) comparison.
	ScopeCommitted Scope = "committed"
	// ScopeUncommitted compares the current worktree, including staged,
	// unstaged, and untracked files, with HEAD.
	ScopeUncommitted Scope = "uncommitted"
)

// Summary contains a review of one selected scope in a worktree.
type Summary struct {
	Base       string                `json:"base"`
	Head       string                `json:"head"`
	Scope      Scope                 `json:"scope"`
	Sync       sync_readiness.Status `json:"sync"`
	Additions  int                   `json:"additions"`
	Deletions  int                   `json:"deletions"`
	TotalFiles int                   `json:"total_files"`
	Files      []File                `json:"files"`
}

// File is one changed file and its unified diff.
type File struct {
	Path        string   `json:"path"`
	OldPath     string   `json:"old_path,omitempty"`
	Type        FileType `json:"type"`
	Status      string   `json:"status"`
	Additions   int      `json:"additions"`
	Deletions   int      `json:"deletions"`
	Binary      bool     `json:"binary"`
	Diff        string   `json:"diff,omitempty"`
	ViewURL     string   `json:"view_url,omitempty"`
	ViewError   string   `json:"view_error,omitempty"`
	ViewCommand string   `json:"view_command,omitempty"`
}

type nameStatus struct {
	path   string
	old    string
	status string
}

// ListBranches returns local branches available to the selected worktree.
func ListBranches(worktreePath string) ([]string, error) {
	root, err := worktreeRoot(worktreePath)
	if err != nil {
		return nil, err
	}
	output, err := git(root, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil, fmt.Errorf("读取本地分支失败：%w", err)
	}
	branches := make([]string, 0)
	for _, branch := range strings.Split(strings.TrimSpace(output), "\n") {
		if branch != "" {
			branches = append(branches, branch)
		}
	}
	sort.Strings(branches)
	return branches, nil
}

func ReviewTargets(worktreePath string) ([]string, error) {
	root, err := worktreeRoot(worktreePath)
	if err != nil {
		return nil, err
	}
	output, err := git(root, "for-each-ref", "--format=%(refname) %(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, fmt.Errorf("读取审阅目标失败：%w", err)
	}
	targets := make([]string, 0)
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 1 {
			targets = append(targets, strings.TrimPrefix(fields[0], "refs/heads/"))
		}
	}
	sort.Strings(targets)
	return targets, nil
}

// Review compares a worktree with a local branch or remote-tracking reference. Committed changes use
// base...HEAD; uncommitted changes use HEAD to the current worktree and include
// untracked files. The latter intentionally does not include committed changes.
func Review(worktreePath, base string, scope Scope) (Summary, error) {
	root, err := worktreeRoot(worktreePath)
	if err != nil {
		return Summary{}, err
	}
	if strings.TrimSpace(base) != base || strings.ContainsAny(base, "\r\n\x00") {
		return Summary{}, errors.New("请选择有效的目标分支或远程跟踪引用")
	}
	if scope != ScopeCommitted && scope != ScopeUncommitted {
		return Summary{}, fmt.Errorf("不支持的比较范围 %q", scope)
	}
	syncStatus, err := sync_readiness.Inspect(root, "", base)
	if err != nil {
		return Summary{}, fmt.Errorf("读取分支同步状态失败：%w", err)
	}
	if base == "" {
		base = syncStatus.Target
	}
	summary := Summary{Base: base, Head: syncStatus.Current, Scope: scope, Sync: syncStatus, Files: []File{}}
	if scope == ScopeCommitted && syncStatus.Status == "uncomparable" {
		return summary, nil
	}
	if scope == ScopeUncommitted {
		if _, err := git(root, "rev-parse", "--verify", "HEAD^{commit}"); err != nil {
			return summary, nil
		}
	}
	baseRef := syncStatus.TargetRef

	var changed []nameStatus
	if scope == ScopeCommitted {
		changed, err = committedFiles(root, baseRef+"...HEAD")
	} else {
		changed, err = uncommittedFiles(root)
	}
	if err != nil {
		return Summary{}, err
	}

	for _, item := range changed {
		file := File{Path: item.path, OldPath: item.old, Type: ClassifyFileType(item.path), Status: item.status}
		var diff string
		if scope == ScopeUncommitted && item.status == "新增" {
			// New files have no HEAD entry, so Git needs the no-index form to
			// produce their diff against an empty file. Keep a ./ prefix so Git
			// does not interpret a file named "-" as standard input.
			filePath := "." + string(filepath.Separator) + filepath.FromSlash(item.path)
			diff, err = gitAllowDiffExitOne(root, "diff", "--no-index", "--no-ext-diff", "--no-textconv", "--no-color", "--", "/dev/null", filePath)
		} else {
			args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "-M"}
			if scope == ScopeCommitted {
				args = append(args, baseRef+"...HEAD")
			} else {
				args = append(args, "HEAD")
			}
			args = append(args, "--", ":(literal)"+item.path)
			if item.old != "" {
				args = append(args, ":(literal)"+item.old)
			}
			diff, err = git(root, args...)
		}
		if err != nil {
			return Summary{}, fmt.Errorf("读取文件 %q 的差异失败：%w", item.path, err)
		}
		file.Diff = diff
		file.Binary = isBinary(diff)
		if !file.Binary {
			file.Additions, file.Deletions = countChangedLines(diff)
		}
		summary.Additions += file.Additions
		summary.Deletions += file.Deletions
		summary.Files = append(summary.Files, file)
	}
	sort.Slice(summary.Files, func(i, j int) bool { return summary.Files[i].Path < summary.Files[j].Path })
	summary.TotalFiles = len(summary.Files)
	return summary, nil
}

// ClassifyFileType assigns a stable category based on a path and its extension.
func ClassifyFileType(filePath string) FileType {
	normalized := strings.Trim(strings.ReplaceAll(filePath, "\\", "/"), "/")
	lowerPath := strings.ToLower(normalized)
	parts := strings.Split(lowerPath, "/")
	base := path.Base(lowerPath)
	extension := path.Ext(base)

	for _, part := range parts[:len(parts)-1] {
		switch part {
		case "doc", "docs", "documentation", "guide", "guides":
			return FileTypeDocs
		case "config", "configs", ".vscode", ".idea":
			return FileTypeConfig
		}
	}
	if strings.HasPrefix(lowerPath, ".github/workflows/") {
		return FileTypeConfig
	}
	if isConfigFileName(base) {
		return FileTypeConfig
	}
	switch extension {
	case ".conf", ".cfg", ".ini", ".toml", ".yaml", ".yml", ".json", ".properties", ".xml", ".env", ".lock", ".tf", ".tfvars", ".nix":
		return FileTypeConfig
	case ".go", ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".py", ".pyi", ".java", ".c", ".h", ".cc", ".hh", ".cpp", ".hpp", ".cs", ".fs", ".rs", ".rb", ".php", ".swift", ".kt", ".kts", ".scala", ".sc", ".sh", ".bash", ".zsh", ".fish", ".sql", ".html", ".htm", ".css", ".scss", ".sass", ".less", ".vue", ".svelte", ".dart", ".lua", ".pl", ".pm", ".r", ".m", ".mm", ".ex", ".exs", ".erl", ".hrl", ".hs", ".lhs", ".clj", ".cljs", ".cljc", ".ipynb":
		return FileTypeCode
	case ".md", ".markdown", ".mdown", ".rst", ".adoc", ".asciidoc", ".txt", ".pdf", ".doc", ".docx", ".rtf":
		return FileTypeDocs
	}
	if isDocumentationFileName(base) {
		return FileTypeDocs
	}
	return FileTypeOther
}

func isConfigFileName(base string) bool {
	if strings.HasPrefix(base, ".env.") {
		return true
	}
	switch base {
	case ".env", ".gitignore", ".gitattributes", ".editorconfig", ".dockerignore", ".npmrc", ".nvmrc", "dockerfile", "containerfile", "makefile", "justfile", "go.mod", "go.sum", "cargo.toml", "cargo.lock", "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "requirements.txt", "pyproject.toml", "gemfile", "gemfile.lock", "composer.json", "tsconfig.json", "cmakelists.txt":
		return true
	default:
		return false
	}
}

func isDocumentationFileName(base string) bool {
	for _, prefix := range []string{"readme", "changelog", "contributing", "license", "authors", "notice", "code_of_conduct", "security"} {
		if base == prefix || strings.HasPrefix(base, prefix+".") {
			return true
		}
	}
	return false
}

func worktreeRoot(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("工作区路径不能为空")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("解析工作区路径失败：%w", err)
	}
	selected, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("读取工作区路径失败：%w", err)
	}
	selected, err = filepath.Abs(selected)
	if err != nil {
		return "", fmt.Errorf("解析工作区路径失败：%w", err)
	}
	root, err := git(selected, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("路径 %q 不是有效的 Git 工作区：%w", path, err)
	}
	root, err = filepath.Abs(strings.TrimSpace(root))
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("读取 Git 工作区根目录失败：%w", err)
	}
	if filepath.Clean(selected) != filepath.Clean(root) {
		return "", errors.New("请选择 Git 工作区根目录进行审阅")
	}
	return root, nil
}

func committedFiles(root, revision string) ([]nameStatus, error) {
	output, err := git(root, "diff", "--no-ext-diff", "--no-textconv", "--name-status", "-z", "-M", revision)
	if err != nil {
		return nil, fmt.Errorf("读取已提交改动失败：%w", err)
	}
	return parseNameStatus(output), nil
}

func uncommittedFiles(root string) ([]nameStatus, error) {
	output, err := git(root, "diff", "--no-ext-diff", "--no-textconv", "--name-status", "-z", "-M", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("读取未提交改动失败：%w", err)
	}
	files := parseNameStatus(output)
	tracked := make(map[string]bool, len(files))
	for _, file := range files {
		tracked[file.path] = true
		if file.old != "" {
			tracked[file.old] = true
		}
	}
	untrackedOutput, err := git(root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, fmt.Errorf("读取未跟踪文件失败：%w", err)
	}
	for _, path := range strings.Split(untrackedOutput, "\x00") {
		if path != "" && !tracked[path] {
			files = append(files, nameStatus{path: path, status: "新增"})
		}
	}
	return files, nil
}

func parseNameStatus(output string) []nameStatus {
	fields := strings.Split(output, "\x00")
	files := make([]nameStatus, 0, len(fields)/2)
	for i := 0; i < len(fields); i++ {
		status := fields[i]
		if status == "" || i+1 >= len(fields) {
			continue
		}
		first := fields[i+1]
		i++
		entry := nameStatus{path: first, status: statusLabel(status)}
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if i+1 >= len(fields) {
				continue
			}
			entry.old = first
			entry.path = fields[i+1]
			i++
		}
		files = append(files, entry)
	}
	return files
}

func statusLabel(status string) string {
	switch status[0] {
	case 'A':
		return "新增"
	case 'D':
		return "删除"
	case 'R':
		return "重命名"
	case 'C':
		return "复制"
	default:
		return "修改"
	}
}

func countChangedLines(diff string) (additions, deletions int) {
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			additions++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			deletions++
		}
	}
	return additions, deletions
}

func isBinary(diff string) bool {
	return strings.Contains(diff, "Binary files ") || strings.Contains(diff, "GIT binary patch")
}

func git(root string, args ...string) (string, error) {
	commandArgs := append([]string{"--no-optional-locks", "-C", root}, args...)
	cmd := exec.Command("git", commandArgs...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s：%s", strings.Join(args, " "), strings.TrimSpace(string(output)))
	}
	return string(output), nil
}

func gitAllowDiffExitOne(root string, args ...string) (string, error) {
	commandArgs := append([]string{"--no-optional-locks", "-C", root}, args...)
	cmd := exec.Command("git", commandArgs...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	output, err := cmd.CombinedOutput()
	if err == nil {
		return string(output), nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return string(output), nil
	}
	return "", fmt.Errorf("git %s：%s", strings.Join(args, " "), strings.TrimSpace(string(output)))
}
