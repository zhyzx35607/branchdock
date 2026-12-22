package git

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// BranchStatus describes a local branch relative to a selected target branch.
type BranchStatus struct {
	Branch            string `json:"branch"`
	Target            string `json:"target"`
	Ahead             int    `json:"ahead"`
	Behind            int    `json:"behind"`
	Merged            bool   `json:"merged"`
	Upstream          string `json:"upstream"`
	Changes           int    `json:"changes"`
	Dirty             bool   `json:"dirty"`
	LastCommit        string `json:"last_commit"`
	LastCommitMessage string `json:"last_commit_message"`
	LastCommitTime    string `json:"last_commit_time"`
}

type branchWorktree struct {
	path   string
	branch string
}

// ListBranchStatuses lists local branches and compares each one with target.
// Worktree changes are reported for branches currently checked out in a
// worktree; branches without a worktree have no working-tree changes.
func ListBranchStatuses(repoPath, target string) ([]BranchStatus, error) {
	if strings.TrimSpace(repoPath) == "" {
		return nil, errors.New("repository path must not be empty")
	}
	if _, err := run(repoPath, "rev-parse", "--git-dir"); err != nil {
		return nil, fmt.Errorf("open Git repository: %w", err)
	}

	targetBranch, err := resolveLocalBranch(repoPath, target)
	if err != nil {
		return nil, fmt.Errorf("invalid target branch: %w", err)
	}
	branches, err := listBranchRefs(repoPath)
	if err != nil {
		return nil, err
	}
	worktrees, err := listBranchWorktrees(repoPath)
	if err != nil {
		return nil, err
	}

	statuses := make([]BranchStatus, 0, len(branches))
	for _, branch := range branches {
		ahead, behind, err := aheadBehind(repoPath, targetBranch.oid, branch.oid)
		if err != nil {
			return nil, fmt.Errorf("compare branch %q with target %q: %w", branch.name, targetBranch.name, err)
		}
		status := BranchStatus{
			Branch:            branch.name,
			Target:            targetBranch.name,
			Ahead:             ahead,
			Behind:            behind,
			Merged:            ahead == 0,
			Upstream:          branch.upstream,
			LastCommit:        branch.oid,
			LastCommitMessage: branch.subject,
			LastCommitTime:    branch.commitTime,
		}
		if worktree, ok := worktrees[branch.name]; ok {
			status.Changes, err = worktreeChangeCount(repoPath, worktree.path)
			if err != nil {
				return nil, fmt.Errorf("inspect worktree for branch %q: %w", branch.name, err)
			}
			status.Dirty = status.Changes > 0
		}
		statuses = append(statuses, status)
	}
	sort.Slice(statuses, func(i, j int) bool {
		return statuses[i].Branch < statuses[j].Branch
	})
	return statuses, nil
}

type branchRef struct {
	name       string
	oid        string
	subject    string
	commitTime string
	upstream   string
}

func listBranchRefs(repoPath string) ([]branchRef, error) {
	output, err := run(repoPath, "for-each-ref", "--format=%(refname:strip=2)%00%(objectname)%00%(committerdate:iso-strict)%00%(subject)%00%(upstream:short)", "refs/heads")
	if err != nil {
		return nil, fmt.Errorf("list local branches: %w", err)
	}
	branches := make([]branchRef, 0)
	for _, line := range strings.Split(strings.TrimRight(string(output), "\n"), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\x00")
		if len(fields) != 5 || fields[0] == "" || fields[1] == "" {
			return nil, errors.New("Git returned malformed local branch metadata")
		}
		branches = append(branches, branchRef{name: fields[0], oid: fields[1], commitTime: fields[2], subject: fields[3], upstream: fields[4]})
	}
	return branches, nil
}

func listBranchWorktrees(repoPath string) (map[string]branchWorktree, error) {
	output, err := run(repoPath, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, fmt.Errorf("list Git worktrees: %w", err)
	}
	worktrees := make(map[string]branchWorktree)
	var current branchWorktree
	for _, field := range bytes.Split(output, []byte{0}) {
		value := string(field)
		if value == "" {
			if current.path != "" {
				if current.branch != "" {
					worktrees[current.branch] = current
				}
				current = branchWorktree{}
			}
			continue
		}
		switch {
		case strings.HasPrefix(value, "worktree "):
			if current.path != "" {
				if current.branch != "" {
					worktrees[current.branch] = current
				}
			}
			current = branchWorktree{path: strings.TrimPrefix(value, "worktree ")}
		case strings.HasPrefix(value, "branch refs/heads/"):
			current.branch = strings.TrimPrefix(value, "branch refs/heads/")
		}
	}
	if current.path != "" && current.branch != "" {
		worktrees[current.branch] = current
	}
	return worktrees, nil
}

func worktreeChangeCount(repoPath, worktreePath string) (int, error) {
	output, err := run(repoPath, "-C", worktreePath, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return 0, err
	}
	if len(output) == 0 {
		return 0, nil
	}
	fields := bytes.Split(output, []byte{0})
	if len(fields) < 2 || len(fields[len(fields)-1]) != 0 {
		return 0, errors.New("Git returned malformed NUL-delimited worktree status")
	}
	fields = fields[:len(fields)-1]
	changes := 0
	for index := 0; index < len(fields); index++ {
		entry := fields[index]
		if len(entry) < 3 || entry[2] != ' ' {
			return 0, errors.New("Git returned an incomplete worktree status entry")
		}
		changes++
		if bytes.ContainsAny(entry[:2], "RC") {
			index++
			if index >= len(fields) {
				return 0, errors.New("Git returned an incomplete rename/copy status entry")
			}
		}
	}
	return changes, nil
}
