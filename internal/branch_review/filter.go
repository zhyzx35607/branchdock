package branch_review

import (
	"path"
	"strings"
)

// FileFilter selects changed files by path fragment, extension, and category.
// Values within Paths or Extensions are alternatives. Each populated category
// must match. Empty values are ignored.
type FileFilter struct {
	Paths      []string `json:"paths,omitempty"`
	Extensions []string `json:"extensions,omitempty"`
	Type       FileType `json:"type,omitempty"`
}

// Matches reports whether a changed file satisfies the filter. Path fragments
// and extensions can match either name of a renamed file. Extensions accept a
// leading dot and are compared without regard to case.
func (filter FileFilter) Matches(filePath, oldPath string) bool {
	if filter.Type != "" && filter.Type != "all" && ClassifyFileType(filePath) != filter.Type {
		return false
	}

	pathMatches := true
	for _, fragment := range filter.Paths {
		fragment = strings.TrimSpace(fragment)
		if fragment == "" {
			continue
		}
		pathMatches = false
		if strings.Contains(filePath, fragment) || strings.Contains(oldPath, fragment) {
			pathMatches = true
			break
		}
	}
	if !pathMatches {
		return false
	}

	extensionMatches := true
	for _, extension := range filter.Extensions {
		extension = strings.TrimPrefix(strings.TrimSpace(extension), ".")
		if extension == "" {
			continue
		}
		extensionMatches = false
		if strings.EqualFold(path.Ext(filePath), "."+extension) || strings.EqualFold(path.Ext(oldPath), "."+extension) {
			extensionMatches = true
			break
		}
	}
	return extensionMatches
}

// Filter returns a review containing matching files and their line totals.
// TotalFiles and branch synchronization metadata describe the original review.
func (summary Summary) Filter(filter FileFilter) Summary {
	if summary.TotalFiles < len(summary.Files) {
		summary.TotalFiles = len(summary.Files)
	}
	if len(filter.Paths) == 0 && len(filter.Extensions) == 0 && (filter.Type == "" || filter.Type == "all") {
		return summary
	}

	filtered := summary
	filtered.Files = make([]File, 0, len(summary.Files))
	filtered.Additions = 0
	filtered.Deletions = 0
	for _, file := range summary.Files {
		if filter.Matches(file.Path, file.OldPath) {
			filtered.Files = append(filtered.Files, file)
			filtered.Additions += file.Additions
			filtered.Deletions += file.Deletions
		}
	}
	return filtered
}
