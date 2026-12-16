package git

import (
	"errors"
	"fmt"
	"strings"
)

// ExportCommitRangePatch returns a binary-capable Git patch for the changes
// between the commits named by an explicit two-dot revision range.
func ExportCommitRangePatch(repoPath, revisionRange string) ([]byte, error) {
	if strings.TrimSpace(repoPath) == "" {
		return nil, errors.New("repository path must not be empty")
	}
	base, target, err := parseTwoDotRange(revisionRange)
	if err != nil {
		return nil, err
	}
	if _, err := run(repoPath, "rev-parse", "--git-dir"); err != nil {
		return nil, fmt.Errorf("open Git repository: %w", err)
	}

	baseOID, err := resolveCommit(repoPath, base)
	if err != nil {
		return nil, fmt.Errorf("invalid base revision %q: %w", base, err)
	}
	targetOID, err := resolveCommit(repoPath, target)
	if err != nil {
		return nil, fmt.Errorf("invalid target revision %q: %w", target, err)
	}

	patch, err := run(repoPath,
		"diff",
		"--binary",
		"--full-index",
		"--no-ext-diff",
		"--no-textconv",
		"--no-color",
		"--no-renames",
		"--no-relative",
		"--unified=3",
		"--ignore-submodules=none",
		"--submodule=short",
		"--src-prefix=a/",
		"--dst-prefix=b/",
		baseOID,
		targetOID,
		"--",
	)
	if err != nil {
		return nil, fmt.Errorf("export commit range patch: %w", err)
	}
	if len(patch) == 0 {
		return nil, fmt.Errorf("revision range %q has no changes", revisionRange)
	}
	return patch, nil
}

func parseTwoDotRange(revisionRange string) (string, string, error) {
	if revisionRange == "" || strings.TrimSpace(revisionRange) != revisionRange || strings.ContainsAny(revisionRange, " \t\r\n\x00") {
		return "", "", errors.New("revision range must be a non-empty two-dot range")
	}
	if strings.Contains(revisionRange, "...") || strings.Count(revisionRange, "..") != 1 {
		return "", "", errors.New("revision range must use exactly one two-dot operator (base..target)")
	}
	parts := strings.SplitN(revisionRange, "..", 2)
	if parts[0] == "" || parts[1] == "" {
		return "", "", errors.New("revision range must include both base and target revisions")
	}
	return parts[0], parts[1], nil
}

func resolveCommit(repoPath, revision string) (string, error) {
	output, err := run(repoPath, "rev-parse", "--verify", "--quiet", "--end-of-options", revision+"^{commit}")
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(string(output))
	if commit == "" || strings.ContainsAny(commit, "\r\n\t ") {
		return "", errors.New("Git returned an invalid commit identifier")
	}
	return commit, nil
}
