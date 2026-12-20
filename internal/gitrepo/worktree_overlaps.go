package gitrepo

import "sort"

func (r *Repo) OverlappingWorktreeChanges() ([]OverlappingWorktreeFile, error) {
	worktrees, err := r.listWorktrees()
	if err != nil {
		return nil, err
	}

	changesByPath := make(map[string]map[string]WorktreeFileChange)
	for _, worktree := range worktrees {
		status, err := r.Status(worktree.Path)
		if err != nil {
			return nil, err
		}
		for _, file := range status.Files {
			if changesByPath[file.Path] == nil {
				changesByPath[file.Path] = make(map[string]WorktreeFileChange)
			}
			changesByPath[file.Path][worktree.Path] = WorktreeFileChange{
				WorktreePath: worktree.Path,
				Branch:       worktree.Branch,
				Status:       file.Status,
				Staged:       file.Staged,
				Unstaged:     file.Unstaged,
				Untracked:    file.Untracked,
			}
		}
	}

	overlaps := make([]OverlappingWorktreeFile, 0)
	for path, worktreeChanges := range changesByPath {
		if len(worktreeChanges) < 2 {
			continue
		}
		changes := make([]WorktreeFileChange, 0, len(worktreeChanges))
		for _, change := range worktreeChanges {
			changes = append(changes, change)
		}
		sort.Slice(changes, func(i, j int) bool {
			if changes[i].WorktreePath != changes[j].WorktreePath {
				return changes[i].WorktreePath < changes[j].WorktreePath
			}
			return changes[i].Branch < changes[j].Branch
		})
		overlaps = append(overlaps, OverlappingWorktreeFile{Path: path, Worktrees: changes})
	}
	sort.Slice(overlaps, func(i, j int) bool {
		return overlaps[i].Path < overlaps[j].Path
	})
	return overlaps, nil
}
