package stash_files

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/zhyzx35607/branchdock/internal/stash_shelf"
)

type Match struct {
	Ref     string    `json:"ref"`
	OID     string    `json:"oid"`
	Path    string    `json:"path"`
	Version string    `json:"version"`
	Status  string    `json:"status"`
	Branch  string    `json:"branch"`
	Message string    `json:"message"`
	Date    time.Time `json:"date"`
	Deleted bool      `json:"deleted"`
}

type PreviewResult struct {
	Match         Match  `json:"match"`
	Size          int    `json:"size"`
	CurrentExists bool   `json:"current_exists"`
	CurrentSize   int    `json:"current_size"`
	Binary        bool   `json:"binary"`
	Diff          string `json:"diff,omitempty"`
}

type stashSnapshot struct {
	base      string
	worktree  string
	index     string
	untracked string
}

type fileChange struct {
	path    string
	status  string
	version string
}

func Search(repoRoot, query string) ([]Match, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("搜索内容不能为空")
	}
	root, entries, err := openStashes(repoRoot)
	if err != nil {
		return nil, err
	}
	matches := make([]Match, 0)
	for _, entry := range entries {
		snapshot, err := readSnapshot(root, entry.OID)
		if err != nil {
			return nil, fmt.Errorf("读取 %s 的提交快照失败：%w", entry.Ref, err)
		}
		date, err := time.Parse("2006-01-02 15:04:05 -0700", entry.Date)
		if err != nil {
			return nil, fmt.Errorf("解析 %s 的暂存时间失败：%w", entry.Ref, err)
		}
		changes, err := snapshotChanges(root, snapshot)
		if err != nil {
			return nil, fmt.Errorf("读取 %s 的文件版本失败：%w", entry.Ref, err)
		}
		for _, change := range changes {
			if !strings.Contains(strings.ToLower(change.path), strings.ToLower(query)) {
				continue
			}
			matches = append(matches, Match{
				Ref: entry.Ref, OID: entry.OID, Path: change.path, Version: change.version,
				Status: change.status, Branch: entry.Branch, Message: entry.Message, Date: date,
				Deleted: change.status == "D",
			})
		}
	}
	return matches, nil
}

func Preview(repoRoot, ref, file, version, targetPath string) (PreviewResult, error) {
	match, data, root, err := lookup(repoRoot, ref, file, version)
	if err != nil {
		return PreviewResult{}, err
	}
	result := PreviewResult{Match: match, Size: len(data)}
	currentRoot, err := openTargetWorktree(root, targetPath)
	if err != nil {
		return PreviewResult{}, err
	}
	current, exists, err := readCurrentFile(currentRoot, file)
	if err != nil {
		return PreviewResult{}, err
	}
	result.CurrentExists = exists
	result.CurrentSize = len(current)
	if match.Deleted {
		return result, nil
	}
	result.Binary = isBinary(data) || isBinary(current)
	if result.Binary {
		return result, nil
	}
	result.Diff, err = textDiff(data, current)
	if err != nil {
		return PreviewResult{}, err
	}
	return result, nil
}

func Read(repoRoot, ref, file, version string) ([]byte, error) {
	match, data, _, err := lookup(repoRoot, ref, file, version)
	if err == nil && match.Deleted {
		return nil, fmt.Errorf("暂存中的 %q 是已删除版本，没有文件内容可导出", file)
	}
	return data, err
}

func Save(repoRoot, ref, file, version, out string) error {
	if strings.TrimSpace(out) == "" {
		return errors.New("另存路径不能为空")
	}
	data, err := Read(repoRoot, ref, file, version)
	if err != nil {
		return err
	}
	output, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("目标文件已存在，未覆盖：%s", out)
		}
		return fmt.Errorf("创建另存文件失败：%w", err)
	}
	if _, err := output.Write(data); err != nil {
		_ = output.Close()
		_ = os.Remove(out)
		return fmt.Errorf("写入另存文件失败：%w", err)
	}
	if err := output.Close(); err != nil {
		_ = os.Remove(out)
		return fmt.Errorf("关闭另存文件失败：%w", err)
	}
	return nil
}

func lookup(repoRoot, ref, file, version string) (Match, []byte, string, error) {
	if err := validateRepoPath(file); err != nil {
		return Match{}, nil, "", err
	}
	if version != "worktree" && version != "index" && version != "untracked" {
		return Match{}, nil, "", errors.New("文件版本必须是 worktree、index 或 untracked")
	}
	root, entries, err := openStashes(repoRoot)
	if err != nil {
		return Match{}, nil, "", err
	}
	var entry stash_shelf.Stash
	for _, candidate := range entries {
		if candidate.Ref == ref || candidate.OID == ref {
			entry = candidate
			break
		}
	}
	if entry.OID == "" {
		return Match{}, nil, "", fmt.Errorf("暂存 %q 不在当前暂存栈中", ref)
	}
	snapshot, err := readSnapshot(root, entry.OID)
	if err != nil {
		return Match{}, nil, "", err
	}
	changes, err := snapshotChanges(root, snapshot)
	if err != nil {
		return Match{}, nil, "", err
	}
	date, err := time.Parse("2006-01-02 15:04:05 -0700", entry.Date)
	if err != nil {
		return Match{}, nil, "", fmt.Errorf("解析 %s 的暂存时间失败：%w", entry.Ref, err)
	}
	for _, change := range changes {
		if change.path != file || change.version != version {
			continue
		}
		match := Match{
			Ref: entry.Ref, OID: entry.OID, Path: file, Version: version,
			Status: change.status, Branch: entry.Branch, Message: entry.Message,
			Date: date, Deleted: change.status == "D",
		}
		if match.Deleted {
			return match, nil, root, nil
		}
		data, err := readBlob(root, versionTree(snapshot, version), file)
		if err != nil {
			return Match{}, nil, "", err
		}
		return match, data, root, nil
	}
	return Match{}, nil, "", fmt.Errorf("%s 中找不到文件 %q 的 %s 版本", entry.Ref, file, version)
}

func openStashes(repoRoot string) (string, []stash_shelf.Stash, error) {
	entries, err := stash_shelf.List(repoRoot)
	if err != nil {
		return "", nil, err
	}
	rootOutput, err := git(repoRoot, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", nil, fmt.Errorf("读取仓库根目录失败：%w", err)
	}
	root, err := filepath.Abs(strings.TrimSpace(rootOutput))
	if err != nil {
		return "", nil, err
	}
	if canonical, err := filepath.EvalSymlinks(root); err == nil {
		root = canonical
	}
	return filepath.Clean(root), entries, nil
}

func readSnapshot(root, oid string) (stashSnapshot, error) {
	output, err := git(root, "rev-list", "--parents", "-n", "1", oid)
	if err != nil {
		return stashSnapshot{}, err
	}
	fields := strings.Fields(output)
	if len(fields) < 2 {
		return stashSnapshot{}, errors.New("暂存缺少基准提交")
	}
	snapshot := stashSnapshot{base: fields[1], worktree: fields[0]}
	if len(fields) >= 3 {
		snapshot.index = fields[2]
	}
	if len(fields) >= 4 {
		snapshot.untracked = fields[3]
	}
	return snapshot, nil
}

func snapshotChanges(root string, snapshot stashSnapshot) ([]fileChange, error) {
	changes := make([]fileChange, 0)
	worktree, err := diffChanges(root, snapshot.base, snapshot.worktree)
	if err != nil {
		return nil, err
	}
	for _, change := range worktree {
		changes = append(changes, fileChange{path: change.path, status: change.status, version: "worktree"})
	}
	if snapshot.index != "" {
		index, err := diffChanges(root, snapshot.base, snapshot.index)
		if err != nil {
			return nil, err
		}
		for _, change := range index {
			changes = append(changes, fileChange{path: change.path, status: change.status, version: "index"})
		}
	}
	if snapshot.untracked != "" {
		output, err := git(root, "ls-tree", "-r", "-z", "--full-tree", "--name-only", snapshot.untracked)
		if err != nil {
			return nil, err
		}
		for _, file := range strings.Split(output, "\x00") {
			if file != "" {
				changes = append(changes, fileChange{path: file, status: "?", version: "untracked"})
			}
		}
	}
	sort.SliceStable(changes, func(i, j int) bool {
		if changes[i].path != changes[j].path {
			return changes[i].path < changes[j].path
		}
		return versionOrder(changes[i].version) < versionOrder(changes[j].version)
	})
	return changes, nil
}

func diffChanges(root, from, to string) ([]fileChange, error) {
	output, err := gitBytes(root, "diff", "--no-ext-diff", "--no-textconv", "--name-status", "-z", "-M", from, to)
	if err != nil {
		return nil, err
	}
	fields := bytes.Split(output, []byte{0})
	changes := make([]fileChange, 0, len(fields)/2)
	for index := 0; index < len(fields); index++ {
		status := string(fields[index])
		if status == "" || index+1 >= len(fields) {
			continue
		}
		file := string(fields[index+1])
		index++
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if index+1 >= len(fields) {
				return nil, errors.New("Git 返回了无法解析的文件重命名记录")
			}
			index++
			file = string(fields[index])
		}
		changes = append(changes, fileChange{path: file, status: status})
	}
	return changes, nil
}

func readBlob(root, tree, file string) ([]byte, error) {
	output, err := gitBytes(root, "ls-tree", "-r", "-z", "--full-tree", tree, "--", ":(literal)"+file)
	if err != nil {
		return nil, err
	}
	for _, record := range bytes.Split(output, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		separator := bytes.IndexByte(record, '\t')
		if separator < 0 || string(record[separator+1:]) != file {
			continue
		}
		fields := strings.Fields(string(record[:separator]))
		if len(fields) != 3 || fields[1] != "blob" {
			return nil, fmt.Errorf("暂存中的 %q 不是普通文件", file)
		}
		return gitBytes(root, "cat-file", "blob", fields[2])
	}
	return nil, fmt.Errorf("Git 对象中找不到文件 %q", file)
}

func versionTree(snapshot stashSnapshot, version string) string {
	switch version {
	case "worktree":
		return snapshot.worktree
	case "index":
		return snapshot.index
	case "untracked":
		return snapshot.untracked
	default:
		return ""
	}
}

func openTargetWorktree(repoRoot, targetPath string) (string, error) {
	if strings.TrimSpace(targetPath) == "" {
		targetPath = repoRoot
	}
	targetOutput, err := git(targetPath, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", errors.New("比较目标不是有效的 Git 工作区")
	}
	targetRoot, err := filepath.Abs(strings.TrimSpace(targetOutput))
	if err != nil {
		return "", err
	}
	if canonical, err := filepath.EvalSymlinks(targetRoot); err == nil {
		targetRoot = canonical
	}
	if filepath.Clean(targetRoot) != filepath.Clean(repoRoot) {
		common, err := commonGitDir(repoRoot)
		if err != nil {
			return "", err
		}
		targetCommon, err := commonGitDir(targetRoot)
		if err != nil || filepath.Clean(common) != filepath.Clean(targetCommon) {
			return "", errors.New("比较目标工作区不属于当前仓库")
		}
	}
	if !sameDirectory(targetRoot, targetPath) {
		return "", errors.New("请指定比较目标工作区根目录")
	}
	return filepath.Clean(targetRoot), nil
}

func commonGitDir(root string) (string, error) {
	output, err := git(root, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common := strings.TrimSpace(output)
	if !filepath.IsAbs(common) {
		common = filepath.Join(root, common)
	}
	common, err = filepath.Abs(filepath.Clean(common))
	if err != nil {
		return "", err
	}
	if canonical, err := filepath.EvalSymlinks(common); err == nil {
		common = canonical
	}
	return filepath.Clean(common), nil
}

func sameDirectory(root, requested string) bool {
	absolute, err := filepath.Abs(requested)
	if err != nil {
		return false
	}
	if canonical, err := filepath.EvalSymlinks(absolute); err == nil {
		absolute = canonical
	}
	return filepath.Clean(root) == filepath.Clean(absolute)
}

func readCurrentFile(root, file string) ([]byte, bool, error) {
	currentPath := root
	parts := strings.Split(file, "/")
	for index, part := range parts {
		currentPath = filepath.Join(currentPath, part)
		info, err := os.Lstat(currentPath)
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("读取当前工作区文件失败：%w", err)
		}
		if index < len(parts)-1 {
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return nil, false, errors.New("当前工作区文件路径包含非目录或符号链接")
			}
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(currentPath)
			return []byte(link), true, err
		}
		if !info.Mode().IsRegular() {
			return nil, false, nil
		}
		data, err := os.ReadFile(currentPath)
		if err != nil {
			return nil, false, fmt.Errorf("读取当前工作区文件失败：%w", err)
		}
		return data, true, nil
	}
	return nil, false, nil
}

func textDiff(stored, current []byte) (string, error) {
	oldFile, err := os.CreateTemp("", "branchdock-stash-old-*")
	if err != nil {
		return "", err
	}
	oldPath := oldFile.Name()
	defer os.Remove(oldPath)
	if _, err := oldFile.Write(stored); err != nil {
		_ = oldFile.Close()
		return "", err
	}
	if err := oldFile.Close(); err != nil {
		return "", err
	}
	newFile, err := os.CreateTemp("", "branchdock-stash-current-*")
	if err != nil {
		return "", err
	}
	newPath := newFile.Name()
	defer os.Remove(newPath)
	if _, err := newFile.Write(current); err != nil {
		_ = newFile.Close()
		return "", err
	}
	if err := newFile.Close(); err != nil {
		return "", err
	}
	oldName := filepath.Base(oldPath)
	newName := filepath.Base(newPath)
	command := exec.Command("git", "diff", "--no-index", "--no-ext-diff", "--no-textconv", "--no-color", "--no-prefix", "--", oldName, newName)
	command.Dir = filepath.Dir(oldPath)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		var exitError *exec.ExitError
		if !errors.As(err, &exitError) || exitError.ExitCode() != 1 {
			return "", fmt.Errorf("生成文件差异失败：%s", strings.TrimSpace(stderr.String()))
		}
	}
	diff := string(output)
	diff = strings.Replace(diff, "diff --git "+oldName+" "+newName, "diff --git 暂存版本 当前工作区", 1)
	diff = strings.Replace(diff, "--- "+oldName+"\n", "--- 暂存版本\n", 1)
	diff = strings.Replace(diff, "+++ "+newName+"\n", "+++ 当前工作区\n", 1)
	return diff, nil
}

func validateRepoPath(file string) error {
	if file == "" || strings.ContainsRune(file, 0) || strings.Contains(file, "\\") || path.IsAbs(file) || filepath.IsAbs(file) {
		return errors.New("文件必须是仓库内的相对路径")
	}
	clean := path.Clean(file)
	if clean == "." || clean == ".." || clean != file || strings.HasPrefix(clean, "../") || filepath.VolumeName(file) != "" {
		return errors.New("文件路径无效或越出仓库")
	}
	return nil
}

func isBinary(data []byte) bool {
	return bytes.IndexByte(data, 0) >= 0
}

func versionOrder(version string) int {
	switch version {
	case "worktree":
		return 0
	case "index":
		return 1
	default:
		return 2
	}
}

func git(dir string, args ...string) (string, error) {
	output, err := gitBytes(dir, args...)
	return string(output), err
}

func gitBytes(dir string, args ...string) ([]byte, error) {
	commandArgs := append([]string{"-C", dir}, args...)
	command := exec.Command("git", commandArgs...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return output, errors.New(message)
	}
	return output, nil
}
