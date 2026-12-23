// Package branch_diff compares local Git branches without changing their
// worktrees, refs, or index.
package branch_diff

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/branch_review"
	"github.com/zhyzx35607/branchdock/internal/merge_preview"
)

const (
	ComparisonModeThreeDot       = "three_dot"
	ComparisonModeExactEndpoints = "exact_endpoints"
)

// FileStat summarizes the changes to one file between the compared snapshots.
type FileStat struct {
	Path        string                 `json:"path"`
	OldPath     string                 `json:"old_path,omitempty"`
	Type        branch_review.FileType `json:"type"`
	Status      string                 `json:"status"`
	Additions   int                    `json:"additions"`
	Deletions   int                    `json:"deletions"`
	Binary      bool                   `json:"binary"`
	ViewURL     string                 `json:"view_url,omitempty"`
	ViewError   string                 `json:"view_error,omitempty"`
	ViewCommand string                 `json:"view_command,omitempty"`
}

// Commit summarizes one commit on either side of the merge base.
type Commit struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
}

// Result contains a read-only comparison between two Git snapshots.
type Result struct {
	Base                       string     `json:"base"`
	Target                     string     `json:"target"`
	ComparisonMode             string     `json:"comparison_mode"`
	ComparisonRange            string     `json:"comparison_range"`
	ReadOnly                   bool       `json:"read_only"`
	UncommittedChangesIncluded bool       `json:"uncommitted_changes_included"`
	MergeBase                  string     `json:"merge_base"`
	Commits                    int        `json:"commits"`
	BaseCommits                []Commit   `json:"base_commits"`
	TargetCommits              []Commit   `json:"target_commits"`
	Files                      []FileStat `json:"files"`
	TotalFiles                 int        `json:"total_files"`
	Insertions                 int        `json:"insertions"`
	Deletions                  int        `json:"deletions"`
	Patch                      string     `json:"patch"`
	Empty                      bool       `json:"empty"`
	Conflicted                 bool       `json:"conflicted"`
	ConflictFiles              []string   `json:"conflict_files"`
	baseOID                    string
	targetOID                  string
	diffBaseOID                string
}

type localBranch struct {
	name string
	oid  string
}

type fileStatus struct {
	path    string
	oldPath string
	status  string
}

// Compare compares the changes on target since the branches' merge base with
// the base branch. Both arguments must identify local branches, optionally
// prefixed with refs/heads/.
func Compare(repoPath, base, target string) (Result, error) {
	if err := validateRepository(repoPath); err != nil {
		return Result{}, err
	}

	baseBranch, err := resolveLocalBranch(repoPath, base)
	if err != nil {
		return Result{}, fmt.Errorf("invalid base branch: %w", err)
	}
	targetBranch, err := resolveLocalBranch(repoPath, target)
	if err != nil {
		return Result{}, fmt.Errorf("invalid target branch: %w", err)
	}
	return compareResolved(repoPath, baseBranch, targetBranch)
}

// CompareRefs compares the exact commit snapshots named by baseRef and
// targetRef. Unlike Compare, it does not use a merge base or preview a merge.
// Refs may be any commit-ish accepted by Git, including branches, tags, and
// commit IDs. Uncommitted worktree and index changes are not included.
func CompareRefs(repoPath, baseRef, targetRef string) (Result, error) {
	if err := validateRepository(repoPath); err != nil {
		return Result{}, err
	}
	base, err := resolveCommit(repoPath, baseRef)
	if err != nil {
		return Result{}, fmt.Errorf("invalid base ref: %w", err)
	}
	target, err := resolveCommit(repoPath, targetRef)
	if err != nil {
		return Result{}, fmt.Errorf("invalid target ref: %w", err)
	}
	return compareEndpoints(repoPath, base, target)
}

func validateRepository(repoPath string) error {
	if strings.TrimSpace(repoPath) == "" {
		return errors.New("repository path must not be empty")
	}
	if _, err := git(repoPath, "rev-parse", "--git-dir"); err != nil {
		return fmt.Errorf("open Git repository: %w", err)
	}
	return nil
}

func compareResolved(repoPath string, baseBranch, targetBranch localBranch) (Result, error) {
	mergeBaseOutput, err := git(repoPath, "merge-base", baseBranch.oid, targetBranch.oid)
	if err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) && exitError.ExitCode() == 1 {
			return Result{}, errors.New("两个分支没有共同基线，无法生成差异")
		}
		return Result{}, fmt.Errorf("find merge base: %w", err)
	}
	mergeBase := strings.TrimSpace(string(mergeBaseOutput))
	if mergeBase == "" {
		return Result{}, errors.New("两个分支没有共同基线，无法生成差异")
	}

	baseCommits, err := commitsBetween(repoPath, mergeBase, baseBranch.oid)
	if err != nil {
		return Result{}, fmt.Errorf("list base branch commits: %w", err)
	}
	targetCommits, err := commitsBetween(repoPath, mergeBase, targetBranch.oid)
	if err != nil {
		return Result{}, fmt.Errorf("list target branch commits: %w", err)
	}

	files, err := fileStats(repoPath, mergeBase, targetBranch.oid)
	if err != nil {
		return Result{}, fmt.Errorf("read branch file statistics: %w", err)
	}
	patch, err := git(repoPath, "--attr-source="+targetBranch.oid, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--binary", "-M", mergeBase, targetBranch.oid)
	if err != nil {
		return Result{}, fmt.Errorf("generate branch patch: %w", err)
	}
	result := Result{
		Base:                       baseBranch.name,
		Target:                     targetBranch.name,
		ComparisonMode:             ComparisonModeThreeDot,
		ComparisonRange:            baseBranch.name + "..." + targetBranch.name,
		ReadOnly:                   true,
		UncommittedChangesIncluded: false,
		MergeBase:                  mergeBase,
		Commits:                    len(targetCommits),
		BaseCommits:                baseCommits,
		TargetCommits:              targetCommits,
		Files:                      files,
		TotalFiles:                 len(files),
		Patch:                      string(patch),
		Empty:                      len(files) == 0,
		ConflictFiles:              make([]string, 0),
		baseOID:                    baseBranch.oid,
		targetOID:                  targetBranch.oid,
		diffBaseOID:                mergeBase,
	}
	for _, file := range files {
		result.Insertions += file.Additions
		result.Deletions += file.Deletions
	}

	preview, err := merge_preview.PreviewResolved(repoPath, targetBranch.name, targetBranch.oid, baseBranch.name, baseBranch.oid)
	if err != nil {
		return Result{}, fmt.Errorf("preview target branch merge into base: %w", err)
	}
	for _, conflict := range preview.Conflicts {
		result.ConflictFiles = append(result.ConflictFiles, conflict.Path)
	}
	result.Conflicted = len(result.ConflictFiles) > 0
	return result, nil
}

func compareEndpoints(repoPath string, base, target commitEndpoint) (Result, error) {
	files, err := fileStats(repoPath, base.oid, target.oid)
	if err != nil {
		return Result{}, fmt.Errorf("read endpoint file statistics: %w", err)
	}
	patch, err := git(repoPath, "--attr-source="+target.oid, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--binary", "-M", base.oid, target.oid)
	if err != nil {
		return Result{}, fmt.Errorf("generate endpoint patch: %w", err)
	}
	result := Result{
		Base:                       base.name,
		Target:                     target.name,
		ComparisonMode:             ComparisonModeExactEndpoints,
		ComparisonRange:            base.name + ".." + target.name,
		ReadOnly:                   true,
		UncommittedChangesIncluded: false,
		BaseCommits:                make([]Commit, 0),
		TargetCommits:              make([]Commit, 0),
		Files:                      files,
		TotalFiles:                 len(files),
		Patch:                      string(patch),
		Empty:                      len(files) == 0,
		ConflictFiles:              make([]string, 0),
		baseOID:                    base.oid,
		targetOID:                  target.oid,
		diffBaseOID:                base.oid,
	}
	for _, file := range files {
		result.Insertions += file.Additions
		result.Deletions += file.Deletions
	}
	return result, nil
}

// FilePatch returns the patch for one path in this comparison snapshot.
func (result Result) FilePatch(repoPath, path string) (string, error) {
	if result.targetOID == "" {
		return "", errors.New("comparison does not contain resolved branch commits")
	}
	if path == "" {
		return "", errors.New("file path must not be empty")
	}
	var selected *FileStat
	for _, file := range result.Files {
		if file.Path == path || file.OldPath == path {
			selected = &file
			break
		}
	}
	if selected == nil {
		return "", fmt.Errorf("file %q is not part of this comparison", path)
	}
	diffBase := result.diffBaseOID
	if diffBase == "" {
		diffBase = result.MergeBase
	}
	if diffBase == "" {
		return "", errors.New("comparison does not contain a resolved base commit")
	}
	args := []string{"--attr-source=" + result.targetOID, "--literal-pathspecs", "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--binary", "-M", diffBase, result.targetOID, "--"}
	if selected.OldPath != "" && selected.OldPath != selected.Path {
		args = append(args, selected.OldPath)
	}
	args = append(args, selected.Path)
	output, err := git(repoPath, args...)
	if err != nil {
		return "", fmt.Errorf("generate file patch: %w", err)
	}
	return string(output), nil
}

type commitEndpoint struct {
	name string
	oid  string
}

func resolveCommit(repoPath, input string) (commitEndpoint, error) {
	if input == "" || strings.TrimSpace(input) != input || strings.ContainsAny(input, "\r\n\x00") {
		return commitEndpoint{}, errors.New("ref is empty or malformed")
	}
	output, err := git(repoPath, "rev-parse", "--verify", "--quiet", "--end-of-options", input+"^{commit}")
	if err != nil {
		return commitEndpoint{}, fmt.Errorf("ref %q does not identify a commit", input)
	}
	return commitEndpoint{name: input, oid: strings.TrimSpace(string(output))}, nil
}

func commitsBetween(repoPath, mergeBase, branch string) ([]Commit, error) {
	output, err := git(repoPath, "log", "--reverse", "--format=%H%x00%s", mergeBase+".."+branch)
	if err != nil {
		return nil, err
	}
	if len(output) == 0 {
		return []Commit{}, nil
	}

	lines := bytes.Split(bytes.TrimSuffix(output, []byte{'\n'}), []byte{'\n'})
	commits := make([]Commit, 0, len(lines))
	for _, line := range lines {
		fields := bytes.SplitN(line, []byte{0}, 2)
		if len(fields) != 2 || len(fields[0]) == 0 {
			return nil, errors.New("Git returned malformed commit data")
		}
		commits = append(commits, Commit{Hash: string(fields[0]), Subject: string(fields[1])})
	}
	return commits, nil
}

func resolveLocalBranch(repoPath, input string) (localBranch, error) {
	name := input
	if strings.HasPrefix(name, "refs/heads/") {
		name = strings.TrimPrefix(name, "refs/heads/")
	} else if strings.HasPrefix(name, "refs/") {
		return localBranch{}, errors.New("only local branch refs are accepted")
	}
	if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\r\n\x00") {
		return localBranch{}, errors.New("branch name is empty or malformed")
	}
	ref := "refs/heads/" + name
	if _, err := git(repoPath, "check-ref-format", ref); err != nil {
		return localBranch{}, fmt.Errorf("invalid branch name %q", input)
	}
	oidOutput, err := git(repoPath, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return localBranch{}, fmt.Errorf("local branch %q does not exist", input)
	}
	return localBranch{name: name, oid: strings.TrimSpace(string(oidOutput))}, nil
}

func fileStats(repoPath, oldTree, newTree string) ([]FileStat, error) {
	attributeSource := "--attr-source=" + newTree
	statusOutput, err := git(repoPath, attributeSource, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--name-status", "-z", "-M", oldTree, newTree)
	if err != nil {
		return nil, err
	}
	statuses, err := parseNameStatuses(statusOutput)
	if err != nil {
		return nil, err
	}
	files := make(map[string]FileStat, len(statuses))
	for _, item := range statuses {
		files[item.path] = FileStat{Path: item.path, OldPath: item.oldPath, Type: branch_review.ClassifyFileType(item.path), Status: item.status}
	}

	numstatOutput, err := git(repoPath, attributeSource, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--numstat", "-z", "-M", oldTree, newTree)
	if err != nil {
		return nil, err
	}
	if err := applyNumStats(files, numstatOutput); err != nil {
		return nil, err
	}

	result := make([]FileStat, 0, len(files))
	for _, file := range files {
		result = append(result, file)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, nil
}

func parseNameStatuses(output []byte) ([]fileStatus, error) {
	if len(output) == 0 {
		return []fileStatus{}, nil
	}
	fields := bytes.Split(output, []byte{0})
	if len(fields) < 2 || len(fields[len(fields)-1]) != 0 {
		return nil, errors.New("Git returned malformed NUL-delimited name-status data")
	}
	fields = fields[:len(fields)-1]
	statuses := make([]fileStatus, 0, len(fields)/2)
	for i := 0; i < len(fields); {
		code := string(fields[i])
		i++
		if code == "" || i >= len(fields) {
			return nil, errors.New("Git returned an incomplete name-status entry")
		}
		oldPath := ""
		path := string(fields[i])
		i++
		if strings.HasPrefix(code, "R") || strings.HasPrefix(code, "C") {
			if i >= len(fields) {
				return nil, errors.New("Git returned an incomplete rename/copy entry")
			}
			oldPath = path
			path = string(fields[i])
			i++
		}
		statuses = append(statuses, fileStatus{path: path, oldPath: oldPath, status: statusLabel(code)})
	}
	return statuses, nil
}

func applyNumStats(files map[string]FileStat, output []byte) error {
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
	for i := 0; i < len(fields); i++ {
		parts := bytes.SplitN(fields[i], []byte{'\t'}, 3)
		if len(parts) != 3 {
			return errors.New("Git returned an incomplete numstat entry")
		}
		path := string(parts[2])
		oldPath := ""
		if path == "" {
			if i+2 >= len(fields) {
				return errors.New("Git returned an incomplete rename numstat entry")
			}
			oldPath = string(fields[i+1])
			path = string(fields[i+2])
			i += 2
		}
		file, ok := files[path]
		if !ok {
			return fmt.Errorf("Git returned statistics for unknown path %q", path)
		}
		if oldPath != "" && file.OldPath != oldPath {
			return fmt.Errorf("Git returned unexpected old path %q for %q", oldPath, path)
		}
		if bytes.Equal(parts[0], []byte("-")) || bytes.Equal(parts[1], []byte("-")) {
			file.Binary = true
		} else {
			var err error
			file.Additions, err = strconv.Atoi(string(parts[0]))
			if err != nil {
				return fmt.Errorf("parse additions for %q: %w", path, err)
			}
			file.Deletions, err = strconv.Atoi(string(parts[1]))
			if err != nil {
				return fmt.Errorf("parse deletions for %q: %w", path, err)
			}
		}
		files[path] = file
	}
	return nil
}

func statusLabel(code string) string {
	if code == "" {
		return "修改"
	}
	switch code[0] {
	case 'A':
		return "新增"
	case 'D':
		return "删除"
	case 'R':
		return "重命名"
	case 'C':
		return "复制"
	case 'T':
		return "类型变更"
	default:
		return "修改"
	}
}

func git(repoPath string, args ...string) ([]byte, error) {
	commandArgs := append([]string{"-C", repoPath}, args...)
	command := exec.Command("git", commandArgs...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	command.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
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
