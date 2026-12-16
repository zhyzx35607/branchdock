// Package git contains read-only helpers for inspecting Git repositories.
package git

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

const (
	StatusAdded    = "A"
	StatusCopied   = "C"
	StatusDeleted  = "D"
	StatusModified = "M"
	StatusRenamed  = "R"
	StatusType     = "T"
)

// FileChange describes one file changed between the merge base and target.
// Path is the path in the target tree. OldPath is populated for renames and
// copies.
type FileChange struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
}

// DiffSummary contains aggregate statistics for the changed files.
type DiffSummary struct {
	FilesChanged int `json:"files_changed"`
	Insertions   int `json:"insertions"`
	Deletions    int `json:"deletions"`
}

// CommitSummary describes a commit reachable from only one compared branch.
type CommitSummary struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
}

// Comparison is a three-dot comparison of two local branches. Ahead and
// Behind describe target relative to base: Ahead is the number of commits
// reachable only from target, and Behind is the number reachable only from
// base.
type Comparison struct {
	Base          string          `json:"base"`
	Target        string          `json:"target"`
	MergeBase     string          `json:"merge_base"`
	Ahead         int             `json:"ahead"`
	Behind        int             `json:"behind"`
	AheadCommits  []CommitSummary `json:"ahead_commits"`
	BehindCommits []CommitSummary `json:"behind_commits"`
	ChangedFiles  []string        `json:"changed_files"`
	Files         []FileChange    `json:"files"`
	FilesChanged  int             `json:"files_changed"`
	Insertions    int             `json:"insertions"`
	Deletions     int             `json:"deletions"`
	DiffSummary   DiffSummary     `json:"diff_summary"`
}

// BranchComparison and Result are compatibility names for Comparison.
type BranchComparison = Comparison
type Result = Comparison
type CompareResult = Comparison

// CompareBranches compares two local branches without checking out either
// branch or changing the repository's refs, index, or worktree.
//
// Branches may be supplied as names such as "feature/api" or as
// refs/heads/... references. Other ref namespaces are rejected.
func CompareBranches(repoPath, base, target string) (Comparison, error) {
	if strings.TrimSpace(repoPath) == "" {
		return Comparison{}, errors.New("repository path must not be empty")
	}
	if _, err := run(repoPath, "rev-parse", "--git-dir"); err != nil {
		return Comparison{}, fmt.Errorf("open Git repository: %w", err)
	}

	baseBranch, err := resolveLocalBranch(repoPath, base)
	if err != nil {
		return Comparison{}, fmt.Errorf("invalid base branch: %w", err)
	}
	targetBranch, err := resolveLocalBranch(repoPath, target)
	if err != nil {
		return Comparison{}, fmt.Errorf("invalid target branch: %w", err)
	}

	mergeBaseOutput, err := run(repoPath, "merge-base", baseBranch.oid, targetBranch.oid)
	if err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) && exitError.ExitCode() == 1 {
			return Comparison{}, errors.New("两个分支没有共同基线，无法生成比较")
		}
		return Comparison{}, fmt.Errorf("find merge base: %w", err)
	}
	mergeBase := strings.TrimSpace(string(mergeBaseOutput))
	if mergeBase == "" {
		return Comparison{}, errors.New("两个分支没有共同基线，无法生成比较")
	}

	aheadCommits, err := commitSummaries(repoPath, baseBranch.oid+".."+targetBranch.oid)
	if err != nil {
		return Comparison{}, fmt.Errorf("read target-only commits: %w", err)
	}
	behindCommits, err := commitSummaries(repoPath, targetBranch.oid+".."+baseBranch.oid)
	if err != nil {
		return Comparison{}, fmt.Errorf("read base-only commits: %w", err)
	}
	files, err := changedFiles(repoPath, mergeBase, targetBranch.oid)
	if err != nil {
		return Comparison{}, fmt.Errorf("read changed files: %w", err)
	}

	changedPaths := make([]string, 0, len(files))
	insertions, deletions := 0, 0
	for _, file := range files {
		changedPaths = append(changedPaths, file.Path)
		insertions += file.Additions
		deletions += file.Deletions
	}
	summary := DiffSummary{
		FilesChanged: len(files),
		Insertions:   insertions,
		Deletions:    deletions,
	}

	return Comparison{
		Base:          baseBranch.name,
		Target:        targetBranch.name,
		MergeBase:     mergeBase,
		Ahead:         len(aheadCommits),
		Behind:        len(behindCommits),
		AheadCommits:  aheadCommits,
		BehindCommits: behindCommits,
		ChangedFiles:  changedPaths,
		Files:         files,
		FilesChanged:  summary.FilesChanged,
		Insertions:    summary.Insertions,
		Deletions:     summary.Deletions,
		DiffSummary:   summary,
	}, nil
}

// Compare is an alias for CompareBranches.
func Compare(repoPath, base, target string) (Comparison, error) {
	return CompareBranches(repoPath, base, target)
}

// CompareBranch is an alias for CompareBranches.
func CompareBranch(repoPath, base, target string) (Comparison, error) {
	return CompareBranches(repoPath, base, target)
}

type localBranch struct {
	name string
	oid  string
}

type parsedNameStatus struct {
	path    string
	oldPath string
	status  string
}

func resolveLocalBranch(repoPath, input string) (localBranch, error) {
	name := input
	switch {
	case strings.HasPrefix(name, "refs/heads/"):
		name = strings.TrimPrefix(name, "refs/heads/")
	case strings.HasPrefix(name, "refs/"):
		return localBranch{}, errors.New("only local branch refs are accepted")
	}
	if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\r\n\x00") {
		return localBranch{}, errors.New("branch name is empty or malformed")
	}

	ref := "refs/heads/" + name
	if _, err := run(repoPath, "check-ref-format", ref); err != nil {
		return localBranch{}, fmt.Errorf("invalid branch name %q", input)
	}
	oidOutput, err := run(repoPath, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return localBranch{}, fmt.Errorf("找不到本地分支 %q", input)
	}
	oid := strings.TrimSpace(string(oidOutput))
	if oid == "" {
		return localBranch{}, fmt.Errorf("找不到本地分支 %q", input)
	}
	return localBranch{name: name, oid: oid}, nil
}

func aheadBehind(repoPath, baseOID, targetOID string) (ahead, behind int, err error) {
	output, err := run(repoPath, "rev-list", "--left-right", "--count", baseOID+"..."+targetOID)
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(string(output))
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
	return ahead, behind, nil
}

func commitSummaries(repoPath, revisionRange string) ([]CommitSummary, error) {
	output, err := run(repoPath, "log", "--no-decorate", "--no-notes", "--format=%H%x00%s", "-z", revisionRange)
	if err != nil {
		return nil, err
	}
	if len(output) == 0 {
		return []CommitSummary{}, nil
	}

	fields := bytes.Split(output, []byte{0})
	if len(fields) < 3 || len(fields[len(fields)-1]) != 0 || len(fields)%2 != 1 {
		return nil, errors.New("Git returned malformed commit summary data")
	}
	fields = fields[:len(fields)-1]
	commits := make([]CommitSummary, 0, len(fields)/2)
	for index := 0; index < len(fields); index += 2 {
		hash := string(fields[index])
		if hash == "" {
			return nil, errors.New("Git returned a commit without a hash")
		}
		commits = append(commits, CommitSummary{
			Hash:    hash,
			Subject: string(fields[index+1]),
		})
	}
	return commits, nil
}

func changedFiles(repoPath, oldTree, newTree string) ([]FileChange, error) {
	statusOutput, err := run(repoPath, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--name-status", "-z", "-M", oldTree, newTree)
	if err != nil {
		return nil, err
	}
	statuses, err := parseNameStatuses(statusOutput)
	if err != nil {
		return nil, err
	}
	files := make(map[string]FileChange, len(statuses))
	for _, item := range statuses {
		files[item.path] = FileChange{
			Path:    item.path,
			OldPath: item.oldPath,
			Status:  item.status,
		}
	}

	numstatOutput, err := run(repoPath, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--numstat", "-z", "-M", oldTree, newTree)
	if err != nil {
		return nil, err
	}
	if err := applyNumStats(files, numstatOutput); err != nil {
		return nil, err
	}

	result := make([]FileChange, 0, len(files))
	for _, file := range files {
		result = append(result, file)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Path != result[j].Path {
			return result[i].Path < result[j].Path
		}
		return result[i].OldPath < result[j].OldPath
	})
	return result, nil
}

func parseNameStatuses(output []byte) ([]parsedNameStatus, error) {
	if len(output) == 0 {
		return []parsedNameStatus{}, nil
	}
	fields := bytes.Split(output, []byte{0})
	if len(fields) < 2 || len(fields[len(fields)-1]) != 0 {
		return nil, errors.New("Git returned malformed NUL-delimited name-status data")
	}
	fields = fields[:len(fields)-1]
	statuses := make([]parsedNameStatus, 0, len(fields)/2)
	for index := 0; index < len(fields); {
		code := string(fields[index])
		index++
		if code == "" || index >= len(fields) {
			return nil, errors.New("Git returned an incomplete name-status entry")
		}
		oldPath := string(fields[index])
		index++
		path := oldPath
		if strings.HasPrefix(code, "R") || strings.HasPrefix(code, "C") {
			if index >= len(fields) {
				return nil, errors.New("Git returned an incomplete rename/copy entry")
			}
			path = string(fields[index])
			index++
		} else {
			oldPath = ""
		}
		statuses = append(statuses, parsedNameStatus{path: path, oldPath: oldPath, status: code})
	}
	return statuses, nil
}

func applyNumStats(files map[string]FileChange, output []byte) error {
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
		file, ok := files[path]
		if !ok {
			return fmt.Errorf("Git returned statistics for unknown path %q", path)
		}
		if bytes.Equal(parts[0], []byte("-")) || bytes.Equal(parts[1], []byte("-")) {
			file.Binary = true
		} else {
			additions, err := strconv.Atoi(string(parts[0]))
			if err != nil {
				return fmt.Errorf("parse additions for %q: %w", path, err)
			}
			deletions, err := strconv.Atoi(string(parts[1]))
			if err != nil {
				return fmt.Errorf("parse deletions for %q: %w", path, err)
			}
			file.Additions = additions
			file.Deletions = deletions
		}
		files[path] = file
	}
	return nil
}

func run(repoPath string, args ...string) ([]byte, error) {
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
