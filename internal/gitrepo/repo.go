package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type Repo struct {
	root string
	main string
}

func CheckGit() error {
	if _, err := exec.LookPath("git"); err != nil {
		return errors.New("未找到 Git，请先安装 Git 并确认 git 命令可用")
	}
	if _, err := run("", "git", "--version"); err != nil {
		return fmt.Errorf("无法运行 Git：%w", err)
	}
	return nil
}

func Open(path string) (*Repo, error) {
	if err := CheckGit(); err != nil {
		return nil, err
	}
	root, err := run(path, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%q 不是 Git 工作区：%w", path, err)
	}
	root, err = filepath.Abs(strings.TrimSpace(root))
	if err != nil {
		return nil, err
	}
	root = filepath.Clean(root)
	worktrees, err := run(root, "git", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	parsed := parseWorktrees(worktrees)
	if len(parsed) == 0 {
		return nil, errors.New("仓库没有可用的 Git 工作区")
	}
	return &Repo{root: root, main: parsed[0].Path}, nil
}

func (r *Repo) Root() string {
	return r.root
}

func (r *Repo) List() ([]Worktree, error) {
	output, err := run(r.root, "git", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	worktrees := parseWorktrees(output)
	if len(worktrees) == 0 {
		return nil, errors.New("仓库没有可用的 Git 工作区")
	}
	main := worktrees[0]
	for i := range worktrees {
		worktree := &worktrees[i]
		status, err := r.Status(worktree.Path)
		if err != nil {
			return nil, err
		}
		worktree.Changes = len(status.Files)
		upstream, err := run(worktree.Path, "git", "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}")
		if err == nil {
			worktree.Target = strings.TrimSpace(upstream)
		} else if main.Branch != "" {
			worktree.Target = main.Branch
		} else {
			worktree.Target = main.Head
		}
		setWorktreeSummary(worktree, status)
	}
	sort.SliceStable(worktrees, func(i, j int) bool {
		if worktrees[i].IsMain != worktrees[j].IsMain {
			return worktrees[i].IsMain
		}
		return worktrees[i].Path < worktrees[j].Path
	})
	return worktrees, nil
}

const (
	worktreeSummaryReady       = "ready"
	worktreeSummaryClean       = "clean"
	worktreeSummaryUnavailable = "unavailable"
)

func setWorktreeSummary(worktree *Worktree, status Status) {
	worktree.SummaryStatus = worktreeSummaryUnavailable
	worktree.SummaryMessage = "无法计算与目标分支的变更摘要。"
	worktree.Ahead = 0
	worktree.Behind = 0
	worktree.ChangedFiles = 0
	worktree.Insertions = 0
	worktree.Deletions = 0

	head, err := resolveCommit(worktree.Path, "HEAD")
	if err != nil {
		return
	}
	target, err := resolveCommit(worktree.Path, worktree.Target)
	if err != nil {
		return
	}

	counts, err := run(worktree.Path, "git", "--no-optional-locks", "rev-list", "--left-right", "--count", head+"..."+target)
	if err != nil {
		return
	}
	fields := strings.Fields(counts)
	if len(fields) != 2 {
		return
	}
	ahead, err := strconv.Atoi(fields[0])
	if err != nil {
		return
	}
	behind, err := strconv.Atoi(fields[1])
	if err != nil {
		return
	}
	changedFiles, insertions, deletions, err := worktreeDiffStats(worktree.Path, target, status)
	if err != nil {
		return
	}

	worktree.Ahead = ahead
	worktree.Behind = behind
	worktree.ChangedFiles = changedFiles
	worktree.Insertions = insertions
	worktree.Deletions = deletions
	if ahead == 0 && behind == 0 && changedFiles == 0 {
		worktree.SummaryStatus = worktreeSummaryClean
		worktree.SummaryMessage = "与目标分支一致，无提交或文件差异。"
		return
	}
	worktree.SummaryStatus = worktreeSummaryReady
	worktree.SummaryMessage = "与目标分支存在提交或文件差异。"
}

func resolveCommit(path, revision string) (string, error) {
	commit, err := run(path, "git", "--no-optional-locks", "rev-parse", "--verify", "--end-of-options", revision+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(commit), nil
}

func worktreeDiffStats(path, target string, status Status) (changedFiles, insertions, deletions int, err error) {
	tracked, err := run(path, "git", "--no-optional-locks", "-c", "diff.autoRefreshIndex=false", "diff", "--numstat", "--no-renames", "-z", "--no-ext-diff", "--no-color", target, "--")
	if err != nil {
		return 0, 0, 0, err
	}
	changedFiles, insertions, deletions, err = parseNumstat(tracked)
	if err != nil {
		return 0, 0, 0, err
	}

	for _, file := range status.Files {
		if !file.Untracked {
			continue
		}
		output, diffErr := runAllowExitOne(path, "git", "--no-optional-locks", "diff", "--numstat", "--no-index", "--no-ext-diff", "--no-color", "--", os.DevNull, file.Path)
		if diffErr != nil {
			return 0, 0, 0, diffErr
		}
		fileChanged, fileInsertions, fileDeletions, parseErr := parseSingleNumstat(output)
		if parseErr != nil {
			return 0, 0, 0, parseErr
		}
		if fileChanged {
			changedFiles++
			insertions += fileInsertions
			deletions += fileDeletions
		}
	}
	return changedFiles, insertions, deletions, nil
}

func parseNumstat(output string) (changedFiles, insertions, deletions int, err error) {
	for _, record := range bytes.Split([]byte(output), []byte{0}) {
		if len(record) == 0 {
			continue
		}
		firstTab := bytes.IndexByte(record, '\t')
		if firstTab < 0 {
			return 0, 0, 0, errors.New("Git 返回了无效的 numstat 结果")
		}
		secondTabOffset := bytes.IndexByte(record[firstTab+1:], '\t')
		if secondTabOffset < 0 {
			return 0, 0, 0, errors.New("Git 返回了无效的 numstat 结果")
		}
		secondTab := firstTab + 1 + secondTabOffset
		added, addErr := parseNumstatCount(string(record[:firstTab]))
		removed, removeErr := parseNumstatCount(string(record[firstTab+1 : secondTab]))
		if addErr != nil || removeErr != nil {
			return 0, 0, 0, errors.New("Git 返回了无效的 numstat 行数")
		}
		changedFiles++
		insertions += added
		deletions += removed
	}
	return changedFiles, insertions, deletions, nil
}

func parseSingleNumstat(output string) (changed bool, insertions, deletions int, err error) {
	if output == "" {
		return false, 0, 0, nil
	}
	firstTab := strings.IndexByte(output, '\t')
	if firstTab < 0 {
		return false, 0, 0, errors.New("Git 返回了无效的 numstat 结果")
	}
	secondTabOffset := strings.IndexByte(output[firstTab+1:], '\t')
	if secondTabOffset < 0 {
		return false, 0, 0, errors.New("Git 返回了无效的 numstat 结果")
	}
	secondTab := firstTab + 1 + secondTabOffset
	insertions, err = parseNumstatCount(output[:firstTab])
	if err != nil {
		return false, 0, 0, err
	}
	deletions, err = parseNumstatCount(output[firstTab+1 : secondTab])
	if err != nil {
		return false, 0, 0, err
	}
	return true, insertions, deletions, nil
}

func parseNumstatCount(value string) (int, error) {
	if value == "-" {
		return 0, nil
	}
	return strconv.Atoi(value)
}

func (r *Repo) ListWorktrees() ([]Worktree, error) {
	worktrees, err := r.List()
	if err != nil {
		return nil, err
	}
	for i := range worktrees {
		worktree := &worktrees[i]
		worktree.Dirty = worktree.Changes > 0
		worktree.Main = worktree.IsMain
		worktree.Current = samePath(worktree.Path, r.root)
	}
	return worktrees, nil
}

// ListWorktreesAgainstBase returns every registered worktree and the commits
// reachable from that worktree's HEAD but not from base.  base must name a
// local branch, either as "feature/name" or as refs/heads/feature/name.
//
// The query only reads Git state.  It does not check out a branch, update a
// ref, or write an index lock.  A worktree may be detached, in which case its
// Branch field remains empty while its valid HEAD is still compared.
func (r *Repo) ListWorktreesAgainstBase(base string) ([]Worktree, error) {
	baseName, baseOID, err := resolveLocalBase(r.root, base)
	if err != nil {
		return nil, fmt.Errorf("invalid local base %q: %w", base, err)
	}

	worktrees, err := r.listWorktrees()
	if err != nil {
		return nil, err
	}
	for index := range worktrees {
		worktree := &worktrees[index]
		headOID, err := resolveCommit(worktree.Path, "HEAD")
		if err != nil {
			return nil, fmt.Errorf("无法解析工作区 %q 的 HEAD：%w", worktree.Path, err)
		}
		if worktree.Head == "" {
			worktree.Head = headOID
		}

		behind, ahead, err := worktreeAheadBehind(worktree.Path, baseOID, headOID)
		if err != nil {
			return nil, fmt.Errorf("无法比较工作区 %q 与基准分支 %q：%w", worktree.Path, baseName, err)
		}
		aheadCommits, err := worktreeCommitSummaries(worktree.Path, baseOID, headOID)
		if err != nil {
			return nil, fmt.Errorf("无法读取工作区 %q 的未合入提交：%w", worktree.Path, err)
		}
		status, err := r.Status(worktree.Path)
		if err != nil {
			return nil, fmt.Errorf("无法读取工作区 %q 的未提交文件：%w", worktree.Path, err)
		}

		worktree.BaseRef = baseName
		worktree.Target = baseName
		worktree.Ahead = ahead
		worktree.Behind = behind
		worktree.AheadCommits = aheadCommits
		worktree.UncommittedFiles = status.Files
		worktree.Changes = len(status.Files)
		worktree.Dirty = len(status.Files) != 0
		worktree.Main = worktree.IsMain
		worktree.Current = samePath(worktree.Path, r.root)
	}
	sort.SliceStable(worktrees, func(i, j int) bool {
		if worktrees[i].IsMain != worktrees[j].IsMain {
			return worktrees[i].IsMain
		}
		return worktrees[i].Path < worktrees[j].Path
	})
	return worktrees, nil
}

// resolveLocalBase validates that input names an existing local branch and
// resolves it to a commit object.  Keeping the ref namespace explicit avoids
// accidentally accepting remote branches, tags, or arbitrary commit-ish
// expressions for this worktree query.
func resolveLocalBase(repoPath, input string) (name, oid string, err error) {
	name = input
	switch {
	case strings.HasPrefix(name, "refs/heads/"):
		name = strings.TrimPrefix(name, "refs/heads/")
	case strings.HasPrefix(name, "refs/"):
		return "", "", errors.New("only local branch refs are accepted")
	}
	if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\r\n\x00") {
		return "", "", errors.New("branch name is empty or malformed")
	}

	ref := "refs/heads/" + name
	if _, err := run(repoPath, "git", "check-ref-format", ref); err != nil {
		return "", "", fmt.Errorf("invalid branch name %q", input)
	}
	output, err := run(repoPath, "git", "--no-optional-locks", "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", "", fmt.Errorf("local branch %q was not found", input)
	}
	oid = strings.TrimSpace(output)
	if oid == "" {
		return "", "", fmt.Errorf("local branch %q was not found", input)
	}
	return name, oid, nil
}

func worktreeAheadBehind(path, baseOID, headOID string) (behind, ahead int, err error) {
	output, err := run(path, "git", "--no-optional-locks", "rev-list", "--left-right", "--count", baseOID+"..."+headOID)
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(output)
	if len(fields) != 2 {
		return 0, 0, errors.New("Git returned malformed ahead/behind counts")
	}
	behind, err = strconv.Atoi(fields[0])
	if err != nil {
		return 0, 0, fmt.Errorf("parse behind count: %w", err)
	}
	ahead, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, fmt.Errorf("parse ahead count: %w", err)
	}
	return behind, ahead, nil
}

func worktreeCommitSummaries(path, baseOID, headOID string) ([]Commit, error) {
	output, err := run(path, "git", "--no-optional-locks", "log", "--no-decorate", "--no-notes", "--format=%H%x00%s", "-z", baseOID+".."+headOID)
	if err != nil {
		return nil, err
	}
	if len(output) == 0 {
		return []Commit{}, nil
	}

	fields := bytes.Split([]byte(output), []byte{0})
	if len(fields) < 3 || len(fields[len(fields)-1]) != 0 || len(fields)%2 != 1 {
		return nil, errors.New("Git returned malformed commit summary data")
	}
	fields = fields[:len(fields)-1]
	commits := make([]Commit, 0, len(fields)/2)
	for index := 0; index < len(fields); index += 2 {
		hash := string(fields[index])
		if hash == "" {
			return nil, errors.New("Git returned a commit without a hash")
		}
		commits = append(commits, Commit{Hash: hash, Subject: string(fields[index+1])})
	}
	return commits, nil
}

func (r *Repo) Create(branch, base, path string, newBranch bool) (string, error) {
	if strings.TrimSpace(branch) == "" {
		return "", errors.New("分支名称不能为空")
	}
	if _, err := run(r.root, "git", "check-ref-format", "--branch", branch); err != nil {
		return "", fmt.Errorf("分支名称无效：%w", err)
	}
	if path == "" {
		slug := strings.ReplaceAll(branch, "/", string(filepath.Separator))
		baseName := filepath.Base(r.root)
		path = filepath.Join(filepath.Dir(r.root), baseName+"-worktrees", slug)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	path = filepath.Clean(path)
	if samePath(path, r.main) {
		return "", errors.New("工作区目录不能是主工作区目录")
	}
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("工作区目录已存在（包括符号链接），未覆盖：%s", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("检查工作区目录失败，未创建工作区：%w", err)
	}
	path, err = resolveProspectivePath(path)
	if err != nil {
		return "", fmt.Errorf("无法确认工作区目录的实际位置，未创建工作区：%w", err)
	}
	worktrees, err := r.listWorktrees()
	if err != nil {
		return "", fmt.Errorf("无法检查现有工作区，未创建工作区：%w", err)
	}
	for _, worktree := range worktrees {
		if pathWithin(worktree.Path, path) {
			return "", fmt.Errorf("工作区目录位于现有工作区内，未创建：%s；请改用现有工作区之外的目录", path)
		}
	}
	if newBranch {
		if _, err := run(r.root, "git", "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
			return "", fmt.Errorf("分支 %q 已存在，未创建工作区；请更换分支名称，或选择“使用已有分支”", branch)
		}
		if base == "" {
			base = "HEAD"
		}
		resolvedBase, err := run(r.root, "git", "rev-parse", "--verify", base+"^{commit}")
		if err != nil {
			return "", fmt.Errorf("基准提交或分支无效 %q：%w", base, err)
		}
		base = strings.TrimSpace(resolvedBase)
	} else {
		for _, worktree := range worktrees {
			if worktree.Branch == branch {
				return "", fmt.Errorf("分支 %q 已在工作区 %s 检出，未创建工作区；请使用该工作区或选择其他分支", branch, worktree.Path)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("创建工作区父目录失败，未登记工作区；请修复目录权限后重试：%w", err)
	}

	args := []string{"worktree", "add"}
	if newBranch {
		args = append(args, "-b", branch, path, base)
	} else {
		args = append(args, path, branch)
	}
	if _, err := run(r.root, "git", args...); err != nil {
		registered, stateErr := r.hasWorktree(path)
		if stateErr != nil {
			return "", fmt.Errorf("创建工作区失败，无法确认目标是否已登记；请先检查 `git worktree list` 和 %s，再决定是否重试：%w（状态检查失败：%v）", path, err, stateErr)
		}
		if registered {
			return "", fmt.Errorf("创建工作区失败，但目标已登记为工作区，可能已产生部分改动；请先检查 %s，再决定是否保留或移除：%w", path, err)
		}
		if _, statErr := os.Lstat(path); statErr == nil {
			return "", fmt.Errorf("创建工作区失败；目标未登记，但目录仍存在且可能含部分文件，请先检查或清理 %s 后重试：%w", path, err)
		}
		return "", fmt.Errorf("创建工作区失败；目标未登记，父目录可能已创建，请检查 %s 后修复原因并重试：%w", filepath.Dir(path), err)
	}
	return path, nil
}

func (r *Repo) Status(path string) (Status, error) {
	if err := r.requireWorktree(path); err != nil {
		return Status{}, err
	}
	output, err := run(path, "git", "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return Status{}, err
	}
	return Status{Files: parseStatus(output)}, nil
}

func (r *Repo) Diff(path, file string) (Diff, error) {
	if err := r.requireWorktree(path); err != nil {
		return Diff{}, err
	}
	if err := validFile(file); err != nil {
		return Diff{}, err
	}
	status, err := r.Status(path)
	if err != nil {
		return Diff{}, err
	}
	untracked := false
	for _, item := range status.Files {
		if item.Path == file {
			untracked = item.Untracked
			break
		}
	}
	var output string
	if untracked {
		output, err = runAllowExitOne(path, "git", "diff", "--no-index", "--no-ext-diff", "--no-color", "--", os.DevNull, file)
	} else {
		output, err = run(path, "git", "diff", "--no-ext-diff", "--no-color", "HEAD", "--", file)
	}
	if err != nil {
		return Diff{}, err
	}
	diff := Diff{Path: file}
	if isBinaryDiff(output) {
		diff.Binary = true
	} else {
		diff.Text = output
	}
	return diff, nil
}

// FileHistory returns commits that changed file, newest first. A limit of zero
// returns the complete history.
func (r *Repo) FileHistory(worktreePath, filePath string, limit int) ([]FileHistoryEntry, error) {
	if err := r.requireWorktree(worktreePath); err != nil {
		return nil, err
	}
	if err := validFile(filePath); err != nil {
		return nil, err
	}
	if limit < 0 {
		return nil, errors.New("历史条数不能小于 0")
	}

	args := []string{"--no-optional-locks", "log", "--follow", "--format=%H%x00%s%x00%an%x00%aI", "--name-status", "-z", "--find-renames"}
	if limit > 0 {
		args = append(args, fmt.Sprintf("--max-count=%d", limit))
	}
	args = append(args, "--", ":(literal)"+filePath)
	output, err := run(worktreePath, "git", args...)
	if err != nil {
		return nil, err
	}
	return parseFileHistory(output), nil
}

// ReadFileAtCommit returns the raw blob contents at commitHash. filePath must
// be the path at that commit, which lets callers use paths from file history
// entries when a file has been renamed.
func (r *Repo) ReadFileAtCommit(worktreePath, commitHash, filePath string) (HistoricalFile, error) {
	if err := r.requireWorktree(worktreePath); err != nil {
		return HistoricalFile{}, err
	}
	if !validCommitHash(commitHash) {
		return HistoricalFile{}, errors.New("提交必须是有效的 Git commit hash")
	}
	if err := validFile(filePath); err != nil {
		return HistoricalFile{}, err
	}

	resolved, err := run(worktreePath, "git", "--no-optional-locks", "rev-parse", "--verify", "--end-of-options", commitHash+"^{commit}")
	if err != nil {
		return HistoricalFile{}, fmt.Errorf("找不到提交 %q：%w", commitHash, err)
	}
	resolved = strings.TrimSpace(resolved)

	tree, err := run(worktreePath, "git", "--no-optional-locks", "ls-tree", "-rz", "--full-tree", resolved, "--", ":(literal)"+filePath)
	if err != nil {
		return HistoricalFile{}, fmt.Errorf("无法读取提交 %s 的文件目录：%w", resolved, err)
	}

	var blobObject string
	for _, entry := range bytes.Split([]byte(tree), []byte{0}) {
		separator := bytes.IndexByte(entry, '\t')
		if separator < 0 || string(entry[separator+1:]) != filePath {
			continue
		}
		metadata := strings.Fields(string(entry[:separator]))
		if len(metadata) != 3 {
			return HistoricalFile{}, fmt.Errorf("无法读取提交 %s 中文件 %q 的目录项", resolved, filePath)
		}
		if metadata[1] != "blob" {
			return HistoricalFile{}, fmt.Errorf("路径 %q 在提交 %s 中不是文件内容", filePath, resolved)
		}
		blobObject = metadata[2]
		break
	}
	if blobObject == "" {
		return HistoricalFile{}, fmt.Errorf("文件 %q 不存在于提交 %s 中", filePath, resolved)
	}

	data, err := run(worktreePath, "git", "--no-optional-locks", "cat-file", "blob", blobObject)
	if err != nil {
		return HistoricalFile{}, fmt.Errorf("无法读取提交 %s 中的文件 %q：%w", resolved, filePath, err)
	}
	return HistoricalFile{Commit: resolved, Path: filePath, Data: []byte(data)}, nil
}

// CommitFileDiff returns the patch for file in commit. The file path is
// resolved through the file's rename history so callers can pass its current
// path when asking about an earlier commit.
func (r *Repo) CommitFileDiff(worktreePath, commit, filePath string) (Diff, error) {
	if err := r.requireWorktree(worktreePath); err != nil {
		return Diff{}, err
	}
	if err := validFile(filePath); err != nil {
		return Diff{}, err
	}
	if !validCommitHash(commit) {
		return Diff{}, errors.New("提交必须是有效的 Git commit hash")
	}
	resolved, err := run(worktreePath, "git", "rev-parse", "--verify", commit+"^{commit}")
	if err != nil {
		return Diff{}, fmt.Errorf("找不到提交 %q：%w", commit, err)
	}
	resolved = strings.TrimSpace(resolved)

	history, err := r.FileHistory(worktreePath, filePath, 0)
	if err != nil {
		return Diff{}, err
	}
	historicalPath := ""
	previousPath := ""
	for _, entry := range history {
		if entry.Hash == resolved {
			historicalPath = entry.Path
			previousPath = entry.PreviousPath
			break
		}
	}
	if historicalPath == "" {
		return Diff{}, fmt.Errorf("提交 %s 没有修改文件 %q", resolved, filePath)
	}

	args := []string{"--no-optional-locks", "show", "--no-ext-diff", "--no-color", "--find-renames", "--binary", "--format=", resolved, "--", ":(literal)" + historicalPath}
	if previousPath != "" {
		args = append(args, ":(literal)"+previousPath)
	}
	output, err := run(worktreePath, "git", args...)
	if err != nil {
		return Diff{}, err
	}
	diff := Diff{Path: historicalPath}
	if isBinaryDiff(output) {
		diff.Binary = true
	} else {
		diff.Text = output
	}
	return diff, nil
}

func (r *Repo) Compare(path, target string) (Comparison, error) {
	if err := r.requireWorktree(path); err != nil {
		return Comparison{}, err
	}
	if strings.TrimSpace(target) == "" {
		return Comparison{}, errors.New("目标分支不能为空")
	}
	if _, err := run(path, "git", "rev-parse", "--verify", target+"^{commit}"); err != nil {
		return Comparison{}, fmt.Errorf("找不到目标分支或提交 %q：%w", target, err)
	}
	comparison := Comparison{Target: target, Commits: []Commit{}, Files: []ComparedFile{}}
	logOutput, err := run(path, "git", "log", "--format=%H%x00%s", target+"..HEAD")
	if err != nil {
		return Comparison{}, err
	}
	for _, line := range strings.Split(strings.TrimSpace(logOutput), "\n") {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, "\x00", 2)
		if len(fields) == 2 {
			comparison.Commits = append(comparison.Commits, Commit{Hash: fields[0], Subject: fields[1]})
		}
	}

	nameOutput, err := run(path, "git", "diff", "--name-status", "-z", target+"...HEAD")
	if err != nil {
		return Comparison{}, err
	}
	for _, entry := range parseNameStatus(nameOutput) {
		output, err := run(path, "git", "diff", "--no-ext-diff", "--no-color", target+"...HEAD", "--", entry.Path)
		if err != nil {
			return Comparison{}, err
		}
		file := ComparedFile{Path: entry.Path, Status: entry.Status}
		if isBinaryDiff(output) {
			file.Binary = true
		} else {
			file.Diff = output
		}
		comparison.Files = append(comparison.Files, file)
	}
	return comparison, nil
}

func (r *Repo) Remove(path string, confirmed bool) error {
	if !confirmed {
		return errors.New("未移除工作区：需要明确确认；确认目标路径后重试")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("未移除工作区：无法解析目标路径：%w", err)
	}
	path = filepath.Clean(path)
	if samePath(path, r.main) {
		return errors.New("未移除工作区：不能移除主工作区")
	}
	if samePath(path, r.root) {
		return errors.New("未移除工作区：不能移除当前工作区；请从其他工作区启动后重试")
	}
	if err := r.requireWorktree(path); err != nil {
		return fmt.Errorf("未移除工作区：%w；请确认目标是当前仓库已登记的关联工作区", err)
	}
	status, err := r.Status(path)
	if err != nil {
		return fmt.Errorf("未移除工作区：无法确认工作区状态，请检查 Git 状态后重试：%w", err)
	}
	if len(status.Files) != 0 {
		return fmt.Errorf("未移除工作区：仍有 %d 个文件存在未提交改动；请先提交、保存或移走这些改动后重试", len(status.Files))
	}
	ignored, err := ignoredEntryCount(path)
	if err != nil {
		return fmt.Errorf("未移除工作区：无法检查被忽略的本地文件，请检查工作区内容后重试：%w", err)
	}
	if ignored != 0 {
		return fmt.Errorf("未移除工作区：发现 %d 项被忽略的本地内容（常规状态检查不会显示）；请先备份或移走后重试", ignored)
	}
	if _, err := run(r.root, "git", "worktree", "remove", path); err != nil {
		registered, stateErr := r.hasWorktree(path)
		if stateErr != nil {
			return fmt.Errorf("移除工作区失败，无法确认当前是否仍登记；请先检查 `git worktree list` 和 %s，再决定是否重试：%w（状态检查失败：%v）", path, err, stateErr)
		}
		if registered {
			return fmt.Errorf("移除工作区失败；目标仍登记，未完成移除；请检查 Git 错误并确认工作区状态后重试：%w", err)
		}
		if _, statErr := os.Lstat(path); statErr == nil {
			return fmt.Errorf("移除工作区命令失败；目标已不再登记，但目录仍存在；请检查并备份 %s 后再手动清理：%w", path, err)
		}
		return fmt.Errorf("移除工作区命令失败；目标已不再登记且目录不存在，移除实际已完成；请确认分支仍保留：%w", err)
	}
	return nil
}

func (r *Repo) listWorktrees() ([]Worktree, error) {
	output, err := run(r.root, "git", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	worktrees := parseWorktrees(output)
	if len(worktrees) == 0 {
		return nil, errors.New("仓库没有可用的 Git 工作区")
	}
	return worktrees, nil
}

func (r *Repo) hasWorktree(path string) (bool, error) {
	worktrees, err := r.listWorktrees()
	if err != nil {
		return false, err
	}
	for _, worktree := range worktrees {
		if samePath(worktree.Path, path) {
			return true, nil
		}
	}
	return false, nil
}

func ignoredEntryCount(path string) (int, error) {
	output, err := run(path, "git", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored=matching")
	if err != nil {
		return 0, err
	}
	count := 0
	for _, entry := range strings.Split(output, "\x00") {
		if strings.HasPrefix(entry, "!!") {
			count++
		}
	}
	return count, nil
}

func resolveProspectivePath(path string) (string, error) {
	current := path
	missing := []string{}
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			resolved, err = filepath.Abs(resolved)
			if err != nil {
				return "", err
			}
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func pathWithin(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func (r *Repo) requireWorktree(path string) error {
	if path == "" {
		return errors.New("工作区目录不能为空")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	path = filepath.Clean(path)
	output, err := run(path, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("不是有效的 Git 工作区：%s", path)
	}
	root, err := filepath.Abs(strings.TrimSpace(output))
	if err != nil {
		return err
	}
	if filepath.Clean(root) != path {
		return fmt.Errorf("目录不是 Git 工作区根目录：%s", path)
	}
	worktrees, err := run(r.root, "git", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	for _, worktree := range parseWorktrees(worktrees) {
		if samePath(worktree.Path, path) {
			return nil
		}
	}
	return fmt.Errorf("目录不属于当前仓库的关联工作区：%s", path)
}

func run(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		if stderr.Len() > 0 {
			return "", fmt.Errorf("%s", strings.TrimSpace(stderr.String()))
		}
		return "", err
	}
	return string(output), nil
}

func runAllowExitOne(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err == nil {
		return string(output), nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return string(output), nil
	}
	if stderr.Len() > 0 {
		return "", fmt.Errorf("%s", strings.TrimSpace(stderr.String()))
	}
	return "", err
}

func parseWorktrees(output string) []Worktree {
	worktrees := []Worktree{}
	var current *Worktree
	for _, field := range strings.Split(output, "\x00") {
		if field == "" {
			if current != nil {
				worktrees = append(worktrees, *current)
				current = nil
			}
			continue
		}
		if strings.HasPrefix(field, "worktree ") {
			if current != nil {
				worktrees = append(worktrees, *current)
			}
			path := strings.TrimPrefix(field, "worktree ")
			abs, _ := filepath.Abs(path)
			current = &Worktree{Path: filepath.Clean(abs)}
			continue
		}
		if current == nil {
			continue
		}
		switch {
		case strings.HasPrefix(field, "HEAD "):
			current.Head = strings.TrimPrefix(field, "HEAD ")
		case strings.HasPrefix(field, "branch "):
			current.Branch = strings.TrimPrefix(strings.TrimPrefix(field, "branch "), "refs/heads/")
		case field == "detached":
			current.Detached = true
		}
	}
	if current != nil {
		worktrees = append(worktrees, *current)
	}
	for i := range worktrees {
		worktrees[i].IsMain = samePath(worktrees[i].Path, worktrees[0].Path)
	}
	return worktrees
}

func parseStatus(output string) []FileChange {
	fields := strings.Split(output, "\x00")
	files := make([]FileChange, 0, len(fields))
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 3 {
			continue
		}
		x, y := entry[0], entry[1]
		path := entry[3:]
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			// With `status --porcelain -z`, the first path in a rename or
			// copy record is the destination. The following NUL-delimited
			// path is the source and only needs to be consumed here.
			if i+1 < len(fields) {
				i++
			}
		}
		files = append(files, FileChange{
			Path:      path,
			Status:    string([]byte{x, y}),
			Staged:    x != ' ' && x != '?',
			Unstaged:  y != ' ',
			Untracked: x == '?' && y == '?',
		})
	}
	return files
}

type nameStatus struct {
	Path   string
	Status string
}

func parseFileHistory(output string) []FileHistoryEntry {
	fields := strings.Split(output, "\x00")
	entries := make([]FileHistoryEntry, 0)
	for index := 0; index+4 < len(fields); {
		if fields[index] == "" {
			index++
			continue
		}
		entry := FileHistoryEntry{
			Hash:    fields[index],
			Subject: fields[index+1],
			Author:  fields[index+2],
			Date:    fields[index+3],
		}
		index += 4

		if index >= len(fields) {
			break
		}
		status := strings.TrimLeft(fields[index], "\r\n")
		index++
		if status == "" || !strings.ContainsRune("ACDMRTUXB", rune(status[0])) || index >= len(fields) {
			continue
		}
		entry.Status = string(status[0])
		entry.Path = fields[index]
		index++
		if entry.Status == "R" || entry.Status == "C" {
			if index >= len(fields) {
				break
			}
			entry.PreviousPath = entry.Path
			entry.Path = fields[index]
			index++
		}
		entries = append(entries, entry)
	}
	return entries
}

func validCommitHash(hash string) bool {
	if len(hash) < 7 || len(hash) > 64 {
		return false
	}
	for _, character := range hash {
		if !((character >= '0' && character <= '9') || (character >= 'a' && character <= 'f') || (character >= 'A' && character <= 'F')) {
			return false
		}
	}
	return true
}

func parseNameStatus(output string) []nameStatus {
	fields := strings.Split(output, "\x00")
	files := make([]nameStatus, 0, len(fields)/2)
	for i := 0; i < len(fields); i++ {
		status := fields[i]
		if len(status) == 0 {
			continue
		}
		if i+1 >= len(fields) {
			break
		}
		path := fields[i+1]
		i++
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if i+1 < len(fields) {
				i++
				path = fields[i]
			}
		}
		files = append(files, nameStatus{Path: path, Status: status})
	}
	return files
}

func validFile(file string) error {
	if file == "" || filepath.IsAbs(file) {
		return errors.New("文件路径必须是工作区内的相对路径")
	}
	clean := filepath.Clean(file)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return errors.New("文件路径必须位于工作区内")
	}
	return nil
}

func isBinaryDiff(output string) bool {
	for _, line := range strings.Split(output, "\n") {
		if line == "GIT binary patch" || strings.HasPrefix(line, "Binary files ") {
			return true
		}
	}
	return false
}

func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return errA == nil && errB == nil && filepath.Clean(absA) == filepath.Clean(absB)
}
