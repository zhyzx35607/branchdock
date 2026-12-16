// Package merged_branch_cleanup lists local branches and safely removes
// branches that have been merged into a selected local target.
package merged_branch_cleanup

import (
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

// Options controls which branches are considered for cleanup. A nil
// ProtectedBranches uses the default protected names; a non-nil slice
// replaces that default, including when it is empty.
type Options struct {
	SkipCurrent       bool
	SkipProtected     bool
	ProtectedBranches []string
}

// Branch describes a local branch and whether it can be deleted safely.
type Branch struct {
	Name               string `json:"name"`
	LastCommit         string `json:"last_commit"`
	LastMessage        string `json:"last_message"`
	CommitTime         string `json:"commit_time"`
	Merged             bool   `json:"merged"`
	HasUnpushedChanges bool   `json:"has_unpushed_changes"`
	Current            bool   `json:"current"`
	Default            bool   `json:"default"`
	Protected          bool   `json:"protected"`
	CheckedOut         bool   `json:"checked_out"`
	WorkingTreeDirty   bool   `json:"working_tree_dirty"`
	CanDelete          bool   `json:"can_delete"`
	Reason             string `json:"reason,omitempty"`
}

// Skip describes a requested branch deletion that was not performed.
type Skip struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// DeleteResult reports successful deletions and branches retained for safety.
type DeleteResult struct {
	Deleted []string `json:"deleted"`
	Skipped []Skip   `json:"skipped"`
}

type branchRecord struct {
	Branch
	ref      string
	upstream string
}

type worktree struct {
	path   string
	branch string
}

// List returns local branches and their cleanup eligibility relative to
// target. repoPath may be any directory inside a non-bare worktree.
func List(repoPath, target string, opts Options) ([]Branch, error) {
	root, current, worktrees, err := inspectRepository(repoPath)
	if err != nil {
		return nil, err
	}
	targetCommit, targetBranch, targetIsObjectID, err := resolveTarget(root, target)
	if err != nil {
		return nil, err
	}
	records, err := listRecords(root)
	if err != nil {
		return nil, err
	}
	protected, defaults, err := protectedSet(root, opts)
	if err != nil {
		return nil, err
	}
	for i := range records {
		record := &records[i]
		record.Current = record.Name == current
		record.Default = defaults[record.Name]
		record.Protected = protected[record.Name]
		for _, wt := range worktrees {
			if wt.branch != record.Name {
				continue
			}
			record.CheckedOut = true
			dirty, err := worktreeDirty(wt.path)
			if err != nil {
				return nil, fmt.Errorf("check worktree for branch %q: %w", record.Name, err)
			}
			record.WorkingTreeDirty = record.WorkingTreeDirty || dirty
		}
		record.HasUnpushedChanges, err = hasUnpushedChanges(root, *record, targetCommit)
		if err != nil {
			return nil, fmt.Errorf("inspect unpushed commits for branch %q: %w", record.Name, err)
		}
		record.Merged, err = isAncestor(root, record.ref, targetCommit)
		if err != nil {
			return nil, fmt.Errorf("check whether branch %q is merged into target: %w", record.Name, err)
		}
		record.CanDelete, record.Reason, err = deletionEligibility(*record, targetCommit, targetBranch, targetIsObjectID, opts)
		if err != nil {
			return nil, err
		}
	}
	branches := make([]Branch, 0, len(records))
	for _, record := range records {
		branches = append(branches, record.Branch)
	}
	sort.Slice(branches, func(i, j int) bool { return branches[i].Name < branches[j].Name })
	return branches, nil
}

// Delete deletes only selected local branches that remain safe cleanup
// candidates when each deletion is revalidated. The selected target is never
// eligible for deletion.
func Delete(repoPath, target string, names []string, opts Options) (DeleteResult, error) {
	result := DeleteResult{Deleted: []string{}, Skipped: []Skip{}}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true

		// Re-read the repository, target ref, branch state, and merge relation
		// immediately before each deletion rather than relying on a prior list.
		branches, err := List(repoPath, target, opts)
		if err != nil {
			return result, err
		}
		var candidate *Branch
		for i := range branches {
			if branches[i].Name == name {
				candidate = &branches[i]
				break
			}
		}
		if candidate == nil {
			result.Skipped = append(result.Skipped, Skip{Name: name, Reason: "分支不存在"})
			continue
		}
		if !candidate.CanDelete {
			result.Skipped = append(result.Skipped, Skip{Name: name, Reason: candidate.Reason})
			continue
		}

		// Use Git's branch command so it also refuses branches checked out in a
		// worktree. The target ancestry was checked above, since -d only checks
		// the current branch/upstream and may not reflect the selected target.
		if _, err := runGit(repoPath, "branch", "-D", "--", name); err != nil {
			// A concurrent checkout/ref update can make the deletion unsafe or
			// stale after List; report it as skipped rather than force another try.
			result.Skipped = append(result.Skipped, Skip{Name: name, Reason: "删除前分支状态已变化或已在工作区中检出"})
			continue
		}
		result.Deleted = append(result.Deleted, name)
	}
	return result, nil
}

func inspectRepository(repoPath string) (string, string, []worktree, error) {
	if strings.TrimSpace(repoPath) == "" {
		return "", "", nil, errors.New("repository path is required")
	}
	rootOutput, err := runGit(repoPath, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", nil, fmt.Errorf("resolve Git worktree: %w", err)
	}
	root := strings.TrimSpace(rootOutput)
	if root == "" {
		return "", "", nil, errors.New("Git returned an empty worktree path")
	}
	currentOutput, err := runGit(root, "symbolic-ref", "--quiet", "--short", "HEAD")
	current := strings.TrimSpace(currentOutput)
	if err != nil && currentOutput != "" {
		return "", "", nil, fmt.Errorf("read current branch: %w", err)
	}
	worktreeOutput, err := runGit(root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", "", nil, fmt.Errorf("list Git worktrees: %w", err)
	}
	return root, current, parseWorktrees(worktreeOutput), nil
}

func resolveTarget(root, target string) (commit, localBranch string, targetIsObjectID bool, err error) {
	if strings.TrimSpace(target) == "" || target != strings.TrimSpace(target) || strings.ContainsAny(target, "\r\n\x00") {
		return "", "", false, errors.New("a valid target branch or commit is required")
	}
	resolved := target
	if strings.HasPrefix(target, "refs/heads/") {
		branch := strings.TrimPrefix(target, "refs/heads/")
		if branch != "" {
			if _, refErr := runGit(root, "show-ref", "--verify", "--quiet", target); refErr == nil {
				localBranch = branch
			}
		}
	} else {
		if _, refErr := runGit(root, "show-ref", "--verify", "--quiet", "refs/heads/"+target); refErr == nil {
			localBranch = target
			resolved = "refs/heads/" + target
		}
	}
	output, err := runGit(root, "rev-parse", "--verify", "--end-of-options", resolved+"^{commit}")
	if err != nil {
		return "", "", false, fmt.Errorf("target %q does not resolve to a commit: %w", target, err)
	}
	commit = strings.TrimSpace(output)
	if commit == "" {
		return "", "", false, fmt.Errorf("target %q does not resolve to a commit", target)
	}
	if localBranch == "" {
		localBranch, err = localBranchForRemoteTarget(root, target)
		if err != nil {
			return "", "", false, err
		}
	}
	if localBranch == "" {
		localBranch, err = branchNamedByTargetExpression(root, target, commit)
		if err != nil {
			return "", "", false, err
		}
	}
	return commit, localBranch, localBranch == "" && isObjectID(target) && strings.HasPrefix(commit, strings.ToLower(target)), nil
}

func localBranchForRemoteTarget(root, target string) (string, error) {
	fullRef, err := runGit(root, "rev-parse", "--symbolic-full-name", "--verify", target)
	if err != nil {
		return "", nil
	}
	remoteRef := strings.TrimPrefix(strings.TrimSpace(fullRef), "refs/remotes/")
	if remoteRef == strings.TrimSpace(fullRef) {
		return "", nil
	}
	remotesOutput, err := runGit(root, "remote")
	if err != nil {
		return "", fmt.Errorf("list Git remotes: %w", err)
	}
	remotes := strings.Fields(remotesOutput)
	sort.Slice(remotes, func(i, j int) bool { return len(remotes[i]) > len(remotes[j]) })
	for _, remote := range remotes {
		prefix := remote + "/"
		if !strings.HasPrefix(remoteRef, prefix) {
			continue
		}
		branch := strings.TrimPrefix(remoteRef, prefix)
		if branch == "" {
			return "", nil
		}
		if _, err := runGit(root, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
			return branch, nil
		}
		return "", nil
	}
	return "", nil
}

func branchNamedByTargetExpression(root, target, targetCommit string) (string, error) {
	branches, err := listRecords(root)
	if err != nil {
		return "", err
	}
	for _, branch := range branches {
		for _, ref := range []string{branch.Name, branch.ref} {
			if !strings.HasPrefix(target, ref) {
				continue
			}
			suffix := strings.TrimPrefix(target, ref)
			if suffix == "" || !(strings.HasPrefix(suffix, "^") || strings.HasPrefix(suffix, "~") || strings.HasPrefix(suffix, "@{")) {
				continue
			}
			if branch.LastCommit == targetCommit {
				return branch.Name, nil
			}
		}
	}
	return "", nil
}

func listRecords(root string) ([]branchRecord, error) {
	output, err := runGit(root, "for-each-ref", "--format=%(refname:strip=2)%00%(refname)%00%(objectname)%00%(subject)%00%(committerdate:iso-strict)%00%(upstream)", "refs/heads")
	if err != nil {
		return nil, fmt.Errorf("list local branches: %w", err)
	}
	records := make([]branchRecord, 0)
	for _, line := range strings.Split(strings.TrimRight(output, "\n"), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\x00")
		if len(fields) != 6 {
			return nil, fmt.Errorf("parse local branch metadata: unexpected Git output")
		}
		records = append(records, branchRecord{
			Branch: Branch{
				Name:        fields[0],
				LastCommit:  fields[2],
				LastMessage: fields[3],
				CommitTime:  fields[4],
			},
			ref:      fields[1],
			upstream: fields[5],
		})
	}
	return records, nil
}

func hasUnpushedChanges(root string, branch branchRecord, targetCommit string) (bool, error) {
	base := branch.upstream
	if base == "" {
		base = targetCommit
	}
	output, err := runGit(root, "rev-list", "--count", branch.ref, "^"+base)
	if err != nil {
		return false, fmt.Errorf("count commits ahead of %s: %w", base, err)
	}
	return strings.TrimSpace(output) != "0", nil
}

func deletionEligibility(branch branchRecord, targetCommit, targetBranch string, targetIsObjectID bool, opts Options) (bool, string, error) {
	if branch.Name == targetBranch {
		return false, "不能删除所选目标分支", nil
	}
	if targetIsObjectID && branch.LastCommit == targetCommit {
		return false, "不能删除目标提交对应的分支", nil
	}
	if branch.Current {
		if opts.SkipCurrent {
			return false, "当前分支已设置为跳过", nil
		}
		return false, "当前工作分支不能删除", nil
	}
	if branch.CheckedOut {
		return false, "分支正在其他工作区中检出", nil
	}
	if branch.WorkingTreeDirty {
		return false, "分支工作区有未提交改动", nil
	}
	if opts.SkipProtected && branch.Protected {
		return false, "受保护分支已设置为跳过", nil
	}
	if branch.HasUnpushedChanges {
		if branch.upstream == "" {
			return false, "分支有未合并到目标分支的提交，且未配置上游分支", nil
		}
		return false, "分支有尚未推送到上游的提交", nil
	}
	if !branch.Merged {
		return false, "分支尚未合并到目标分支", nil
	}
	return true, "", nil
}

func isObjectID(value string) bool {
	if len(value) < 4 || len(value) > 64 {
		return false
	}
	for _, character := range value {
		if !(character >= '0' && character <= '9') && !(character >= 'a' && character <= 'f') && !(character >= 'A' && character <= 'F') {
			return false
		}
	}
	return true
}

func isAncestor(root, commit, target string) (bool, error) {
	cmd := exec.Command("git", "-C", root, "merge-base", "--is-ancestor", commit, target)
	output, err := cmd.CombinedOutput()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("git merge-base --is-ancestor: %w: %s", err, strings.TrimSpace(string(output)))
}

func parseWorktrees(output string) []worktree {
	worktrees := make([]worktree, 0)
	var current worktree
	for _, field := range strings.Split(output, "\x00") {
		if field == "" {
			if current.path != "" {
				worktrees = append(worktrees, current)
				current = worktree{}
			}
			continue
		}
		if strings.HasPrefix(field, "worktree ") {
			if current.path != "" {
				worktrees = append(worktrees, current)
			}
			current = worktree{path: strings.TrimPrefix(field, "worktree ")}
		} else if strings.HasPrefix(field, "branch refs/heads/") {
			current.branch = strings.TrimPrefix(field, "branch refs/heads/")
		}
	}
	if current.path != "" {
		worktrees = append(worktrees, current)
	}
	return worktrees
}

func worktreeDirty(path string) (bool, error) {
	output, err := runGit(path, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return false, err
	}
	return output != "", nil
}

func protectedSet(root string, opts Options) (map[string]bool, map[string]bool, error) {
	branches := opts.ProtectedBranches
	if branches == nil {
		branches = []string{"main", "master", "develop"}
	}
	protected := make(map[string]bool, len(branches))
	for _, branch := range branches {
		protected[branch] = true
	}
	defaults := make(map[string]bool)
	remoteHeads, err := runGit(root, "for-each-ref", "--format=%(refname)%00%(symref)", "refs/remotes")
	if err != nil {
		return nil, nil, fmt.Errorf("list remote default branches: %w", err)
	}
	for _, line := range strings.Split(strings.TrimRight(remoteHeads, "\n"), "\n") {
		fields := strings.SplitN(line, "\x00", 2)
		if len(fields) != 2 || fields[1] == "" || !strings.HasSuffix(fields[0], "/HEAD") {
			continue
		}
		remotePrefix := strings.TrimSuffix(fields[0], "/HEAD") + "/"
		if !strings.HasPrefix(fields[1], remotePrefix) {
			continue
		}
		defaultBranch := strings.TrimPrefix(fields[1], remotePrefix)
		defaults[defaultBranch] = true
		protected[defaultBranch] = true
	}
	return protected, defaults, nil
}

func runGit(directory string, args ...string) (string, error) {
	commandArgs := append([]string{"-C", directory}, args...)
	cmd := exec.Command("git", commandArgs...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return string(output), nil
}
