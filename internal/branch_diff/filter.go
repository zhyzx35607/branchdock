package branch_diff

import (
	"fmt"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/branch_review"
)

// Filter returns matching files, their line totals, and their combined patch.
// TotalFiles and comparison, commit, and conflict metadata describe the original
// comparison. Patches use the comparison's resolved commit snapshots.
func (result Result) Filter(repoPath string, filter branch_review.FileFilter) (Result, error) {
	if result.TotalFiles < len(result.Files) {
		result.TotalFiles = len(result.Files)
	}
	if len(filter.Paths) == 0 && len(filter.Extensions) == 0 && (filter.Type == "" || filter.Type == "all") {
		return result, nil
	}

	filtered := result
	filtered.Files = make([]FileStat, 0, len(result.Files))
	filtered.Insertions = 0
	filtered.Deletions = 0
	for _, file := range result.Files {
		if filter.Matches(file.Path, file.OldPath) {
			filtered.Files = append(filtered.Files, file)
			filtered.Insertions += file.Additions
			filtered.Deletions += file.Deletions
		}
	}
	filtered.Empty = len(filtered.Files) == 0
	if len(filtered.Files) == len(result.Files) {
		return filtered, nil
	}

	var patch strings.Builder
	for _, file := range filtered.Files {
		filePatch, err := result.FilePatch(repoPath, file.Path)
		if err != nil {
			return Result{}, fmt.Errorf("filter comparison patch for %q: %w", file.Path, err)
		}
		patch.WriteString(filePatch)
	}
	filtered.Patch = patch.String()
	return filtered, nil
}
