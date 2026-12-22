package branch_diff

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// CommitRangeResult contains a read-only comparison over an inclusive commit range.
type CommitRangeResult struct {
	Start      Commit     `json:"start"`
	End        Commit     `json:"end"`
	Commits    []Commit   `json:"commits"`
	Files      []FileStat `json:"files"`
	Insertions int        `json:"insertions"`
	Deletions  int        `json:"deletions"`
	Patch      string     `json:"patch"`
	Empty      bool       `json:"empty"`
}

// ListCommitRangeCommits returns summaries for a ref's history, latest first.
func ListCommitRangeCommits(repoPath, ref string) ([]Commit, error) {
	if err := validateRepository(repoPath); err != nil {
		return nil, err
	}
	endpoint, err := resolveCommit(repoPath, ref)
	if err != nil {
		return nil, fmt.Errorf("invalid ref: %w", err)
	}
	commits, err := readCommitSummaries(repoPath, endpoint.oid)
	if err != nil {
		return nil, fmt.Errorf("list commits: %w", err)
	}
	return commits, nil
}

// CompareCommitRange compares the inclusive history from startRef through endRef.
// The start commit's first-parent snapshot is used as the diff base; a root start
// is compared against Git's empty tree. The operation does not update repository state.
func CompareCommitRange(repoPath, startRef, endRef string) (CommitRangeResult, error) {
	if err := validateRepository(repoPath); err != nil {
		return CommitRangeResult{}, err
	}
	start, err := resolveCommit(repoPath, startRef)
	if err != nil {
		return CommitRangeResult{}, fmt.Errorf("invalid start ref: %w", err)
	}
	end, err := resolveCommit(repoPath, endRef)
	if err != nil {
		return CommitRangeResult{}, fmt.Errorf("invalid end ref: %w", err)
	}

	mergeBase, err := git(repoPath, "merge-base", start.oid, end.oid)
	if err != nil {
		return CommitRangeResult{}, fmt.Errorf("check commit range ancestry: %w", err)
	}
	if strings.TrimSpace(string(mergeBase)) != start.oid {
		return CommitRangeResult{}, fmt.Errorf("start commit %s is not an ancestor of end commit %s", start.oid, end.oid)
	}

	parentsOutput, err := git(repoPath, "rev-list", "--parents", "-n", "1", start.oid)
	if err != nil {
		return CommitRangeResult{}, fmt.Errorf("read start commit parents: %w", err)
	}
	parentFields := strings.Fields(string(parentsOutput))
	if len(parentFields) == 0 || parentFields[0] != start.oid {
		return CommitRangeResult{}, errors.New("Git returned malformed start commit parent data")
	}

	rangeRevision := end.oid
	if len(parentFields) > 1 {
		rangeRevision = parentFields[1] + ".." + end.oid
	}
	commits, err := readCommitSummaries(repoPath, "--reverse", rangeRevision)
	if err != nil {
		return CommitRangeResult{}, fmt.Errorf("list inclusive commit range: %w", err)
	}
	if len(commits) == 0 || commits[0].Hash != start.oid || commits[len(commits)-1].Hash != end.oid {
		return CommitRangeResult{}, errors.New("Git returned a commit range without the requested endpoints")
	}

	startCommit := commits[0]
	endCommit := commits[len(commits)-1]
	oldSnapshot := ""
	if len(parentFields) > 1 {
		oldSnapshot = parentFields[1]
	} else {
		emptyTree, err := git(repoPath, "hash-object", "-t", "tree", "--stdin")
		if err != nil {
			return CommitRangeResult{}, fmt.Errorf("resolve empty tree: %w", err)
		}
		oldSnapshot = strings.TrimSpace(string(emptyTree))
		if oldSnapshot == "" {
			return CommitRangeResult{}, errors.New("Git returned an empty tree without an object ID")
		}
	}

	files, err := fileStats(repoPath, oldSnapshot, end.oid)
	if err != nil {
		return CommitRangeResult{}, fmt.Errorf("read commit range file statistics: %w", err)
	}
	patch, err := git(repoPath, "--attr-source="+end.oid, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--binary", "-M", oldSnapshot, end.oid)
	if err != nil {
		return CommitRangeResult{}, fmt.Errorf("generate commit range patch: %w", err)
	}

	result := CommitRangeResult{
		Start:   startCommit,
		End:     endCommit,
		Commits: commits,
		Files:   files,
		Patch:   string(patch),
		Empty:   len(files) == 0,
	}
	for _, file := range files {
		result.Insertions += file.Additions
		result.Deletions += file.Deletions
	}
	return result, nil
}

func readCommitSummaries(repoPath string, revisions ...string) ([]Commit, error) {
	args := []string{"log", "--no-decorate", "--no-notes", "--format=%H%x00%s", "-z"}
	args = append(args, revisions...)
	output, err := git(repoPath, args...)
	if err != nil {
		return nil, err
	}
	if len(output) == 0 {
		return []Commit{}, nil
	}

	fields := bytes.Split(output, []byte{0})
	if len(fields) < 3 || len(fields[len(fields)-1]) != 0 || (len(fields)-1)%2 != 0 {
		return nil, errors.New("Git returned malformed commit summary data")
	}
	commits := make([]Commit, 0, (len(fields)-1)/2)
	for index := 0; index < len(fields)-1; index += 2 {
		hash := string(fields[index])
		if hash == "" {
			return nil, errors.New("Git returned a commit without a hash")
		}
		commits = append(commits, Commit{Hash: hash, Subject: string(fields[index+1])})
	}
	return commits, nil
}
