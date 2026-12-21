package working_tree_patch

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

type Source string

const (
	SourceStaged   Source = "staged"
	SourceUnstaged Source = "unstaged"
)

type File struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
}

type StatusFile struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Status    string `json:"status"`
	Staged    bool   `json:"staged"`
	Unstaged  bool   `json:"unstaged"`
	Untracked bool   `json:"untracked"`
}

type Status struct {
	Files []StatusFile `json:"files"`
}

type Result struct {
	Source         Source   `json:"source"`
	Files          []File   `json:"files"`
	Patch          string   `json:"patch"`
	UntrackedFiles []string `json:"untracked_files"`
	Empty          bool     `json:"empty"`
}

type NetResult struct {
	Head           string   `json:"head"`
	Files          []File   `json:"files"`
	Patch          string   `json:"patch"`
	UntrackedFiles []string `json:"untracked_files"`
	Empty          bool     `json:"empty"`
}

type changedFile struct {
	path    string
	oldPath string
	status  string
}

func List(repoPath string) (Status, error) {
	if strings.TrimSpace(repoPath) == "" {
		return Status{}, errors.New("repository path must not be empty")
	}
	output, err := git(repoPath, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return Status{}, fmt.Errorf("read worktree status: %w", err)
	}
	files, err := parseStatus(output)
	if err != nil {
		return Status{}, err
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].Path != files[j].Path {
			return files[i].Path < files[j].Path
		}
		return files[i].OldPath < files[j].OldPath
	})
	return Status{Files: files}, nil
}

func Export(repoPath string, source Source, selected []string) (Result, error) {
	if strings.TrimSpace(repoPath) == "" {
		return Result{}, errors.New("repository path must not be empty")
	}
	if source != SourceStaged && source != SourceUnstaged {
		return Result{}, fmt.Errorf("unsupported working-tree patch source %q", source)
	}
	if len(selected) == 0 {
		return Result{}, errors.New("at least one file path must be selected")
	}
	for _, path := range selected {
		if path == "" || strings.ContainsRune(path, '\x00') {
			return Result{}, errors.New("selected file paths must not be empty or contain NUL")
		}
	}

	status, err := List(repoPath)
	if err != nil {
		return Result{}, err
	}
	selectedSet := make(map[string]struct{}, len(selected))
	for _, path := range selected {
		selectedSet[path] = struct{}{}
	}
	untracked := make([]string, 0)
	for _, file := range status.Files {
		if file.Untracked && matchesSelection(selectedSet, file.Path) {
			untracked = append(untracked, file.Path)
		}
	}

	args := diffArgs(source, "--name-status", "-z", "-M")
	statusOutput, err := git(repoPath, args...)
	if err != nil {
		return Result{}, fmt.Errorf("read %s file changes: %w", source, err)
	}
	changed, err := parseNameStatus(statusOutput)
	if err != nil {
		return Result{}, err
	}
	filtered := make([]changedFile, 0, len(changed))
	for _, file := range changed {
		if matchesSelection(selectedSet, file.path) || matchesSelection(selectedSet, file.oldPath) {
			filtered = append(filtered, file)
		}
	}
	changed = filtered

	result := Result{
		Source:         source,
		Files:          make([]File, 0, len(changed)),
		UntrackedFiles: untracked,
		Empty:          len(changed) == 0,
	}
	if len(changed) == 0 {
		return result, nil
	}

	pathspecs := make([]string, 0, len(changed)*2)
	seenPathspecs := make(map[string]struct{}, len(changed)*2)
	for _, file := range changed {
		result.Files = append(result.Files, File{Path: file.path, OldPath: file.oldPath, Status: file.status})
		for _, path := range []string{file.path, file.oldPath} {
			if path == "" {
				continue
			}
			if _, exists := seenPathspecs[path]; exists {
				continue
			}
			seenPathspecs[path] = struct{}{}
			pathspecs = append(pathspecs, path)
		}
	}

	numstatArgs := diffArgs(source, "--numstat", "-z", "-M")
	numstatArgs = appendPathspecs(numstatArgs, pathspecs)
	numstatOutput, err := git(repoPath, numstatArgs...)
	if err != nil {
		return Result{}, fmt.Errorf("read %s file statistics: %w", source, err)
	}
	if err := applyNumStats(result.Files, numstatOutput); err != nil {
		return Result{}, err
	}

	patchArgs := diffArgs(source, "--binary", "--full-index", "-M")
	patchArgs = appendPathspecs(patchArgs, pathspecs)
	patch, err := git(repoPath, patchArgs...)
	if err != nil {
		return Result{}, fmt.Errorf("generate %s patch: %w", source, err)
	}
	result.Patch = string(patch)
	return result, nil
}

func ExportNet(repoPath string) (NetResult, error) {
	if strings.TrimSpace(repoPath) == "" {
		return NetResult{}, errors.New("repository path must not be empty")
	}

	headOutput, err := git(repoPath, "rev-parse", "--verify", "--quiet", "--end-of-options", "HEAD^{commit}")
	if err != nil {
		return NetResult{}, fmt.Errorf("resolve HEAD: %w", err)
	}
	head := strings.TrimSpace(string(headOutput))
	if head == "" || strings.ContainsAny(head, "\r\n\t ") {
		return NetResult{}, errors.New("Git returned an invalid HEAD commit identifier")
	}

	status, err := List(repoPath)
	if err != nil {
		return NetResult{}, err
	}
	result := NetResult{
		Head:           head,
		Files:          []File{},
		UntrackedFiles: []string{},
	}
	for _, file := range status.Files {
		if file.Untracked {
			result.UntrackedFiles = append(result.UntrackedFiles, file.Path)
		}
	}

	nameStatus, err := git(repoPath, netDiffArgs(head, "--name-status", "-z", "--no-renames")...)
	if err != nil {
		return NetResult{}, fmt.Errorf("read net file changes: %w", err)
	}
	changed, err := parseNameStatus(nameStatus)
	if err != nil {
		return NetResult{}, err
	}
	result.Files = make([]File, 0, len(changed))
	for _, file := range changed {
		result.Files = append(result.Files, File{Path: file.path, Status: file.status})
	}

	numstat, err := git(repoPath, netDiffArgs(head, "--numstat", "-z", "--no-renames")...)
	if err != nil {
		return NetResult{}, fmt.Errorf("read net file statistics: %w", err)
	}
	if err := applyNumStats(result.Files, numstat); err != nil {
		return NetResult{}, err
	}

	patch, err := git(repoPath, netDiffArgs(head,
		"--binary",
		"--full-index",
		"--no-renames",
		"--unified=3",
		"--ignore-submodules=none",
		"--src-prefix=a/",
		"--dst-prefix=b/",
	)...)
	if err != nil {
		return NetResult{}, fmt.Errorf("generate net patch: %w", err)
	}
	result.Patch = string(patch)
	result.Empty = len(result.Files) == 0
	return result, nil
}

func netDiffArgs(head string, options ...string) []string {
	args := []string{"--literal-pathspecs", "diff", "--no-ext-diff", "--no-textconv", "--no-color"}
	args = append(args, options...)
	return append(args, head, "--")
}

func diffArgs(source Source, options ...string) []string {
	args := []string{"--literal-pathspecs", "diff", "--no-ext-diff", "--no-textconv", "--no-color"}
	args = append(args, options...)
	if source == SourceStaged {
		args = append(args, "--cached")
	}
	return args
}

func appendPathspecs(args, paths []string) []string {
	if len(paths) == 0 {
		return args
	}
	args = append(args, "--")
	return append(args, paths...)
}

func matchesSelection(selected map[string]struct{}, path string) bool {
	if path == "" {
		return false
	}
	_, exists := selected[path]
	return exists
}

func parseStatus(output []byte) ([]StatusFile, error) {
	if len(output) == 0 {
		return []StatusFile{}, nil
	}
	fields := bytes.Split(output, []byte{0})
	if len(fields) < 2 || len(fields[len(fields)-1]) != 0 {
		return nil, errors.New("Git returned malformed NUL-delimited status data")
	}
	fields = fields[:len(fields)-1]
	files := make([]StatusFile, 0, len(fields))
	for index := 0; index < len(fields); index++ {
		entry := fields[index]
		if len(entry) < 3 || entry[2] != ' ' {
			return nil, errors.New("Git returned an incomplete status entry")
		}
		x, y := entry[0], entry[1]
		file := StatusFile{
			Path:      string(entry[3:]),
			Status:    string(entry[:2]),
			Staged:    x != ' ' && x != '?',
			Unstaged:  y != ' ',
			Untracked: x == '?' && y == '?',
		}
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			if index+1 >= len(fields) {
				return nil, errors.New("Git returned an incomplete rename/copy status entry")
			}
			file.OldPath = string(fields[index+1])
			index++
		}
		files = append(files, file)
	}
	return files, nil
}

func parseNameStatus(output []byte) ([]changedFile, error) {
	if len(output) == 0 {
		return []changedFile{}, nil
	}
	fields := bytes.Split(output, []byte{0})
	if len(fields) < 2 || len(fields[len(fields)-1]) != 0 {
		return nil, errors.New("Git returned malformed NUL-delimited name-status data")
	}
	fields = fields[:len(fields)-1]
	files := make([]changedFile, 0, len(fields)/2)
	for index := 0; index < len(fields); {
		status := string(fields[index])
		index++
		if status == "" || index >= len(fields) {
			return nil, errors.New("Git returned an incomplete name-status entry")
		}
		file := changedFile{path: string(fields[index]), status: status}
		index++
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if index >= len(fields) {
				return nil, errors.New("Git returned an incomplete rename/copy entry")
			}
			file.oldPath = file.path
			file.path = string(fields[index])
			index++
		}
		files = append(files, file)
	}
	return files, nil
}

func applyNumStats(files []File, output []byte) error {
	if len(output) == 0 {
		if len(files) != 0 {
			return errors.New("Git returned file statuses without numstat entries")
		}
		return nil
	}
	fields := bytes.Split(output, []byte{0})
	if len(fields) < 2 || len(fields[len(fields)-1]) != 0 {
		return errors.New("Git returned malformed NUL-delimited numstat data")
	}
	fields = fields[:len(fields)-1]
	fileIndexes := make(map[string]int, len(files))
	for index, file := range files {
		fileIndexes[file.Path] = index
	}
	for index := 0; index < len(fields); index++ {
		parts := bytes.SplitN(fields[index], []byte{'\t'}, 3)
		if len(parts) != 3 {
			return errors.New("Git returned an incomplete numstat entry")
		}
		path := string(parts[2])
		if path == "" {
			if index+2 >= len(fields) {
				return errors.New("Git returned an incomplete rename numstat entry")
			}
			path = string(fields[index+2])
			index += 2
		}
		fileIndex, exists := fileIndexes[path]
		if !exists {
			return fmt.Errorf("Git returned statistics for unknown path %q", path)
		}
		if bytes.Equal(parts[0], []byte("-")) || bytes.Equal(parts[1], []byte("-")) {
			files[fileIndex].Binary = true
			continue
		}
		additions, err := parseCount(parts[0], path, "additions")
		if err != nil {
			return err
		}
		deletions, err := parseCount(parts[1], path, "deletions")
		if err != nil {
			return err
		}
		files[fileIndex].Additions = additions
		files[fileIndex].Deletions = deletions
	}
	return nil
}

func parseCount(value []byte, path, kind string) (int, error) {
	count, err := strconv.Atoi(string(value))
	if err != nil {
		return 0, fmt.Errorf("parse %s for %q: %w", kind, path, err)
	}
	return count, nil
}

func git(repoPath string, args ...string) ([]byte, error) {
	commandArgs := append([]string{"-C", repoPath}, args...)
	command := exec.Command("git", commandArgs...)
	command.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err == nil {
		return output, nil
	}
	message := strings.TrimSpace(stderr.String())
	if message == "" {
		message = err.Error()
	}
	return nil, fmt.Errorf("git %s: %s: %w", strings.Join(args, " "), message, err)
}
