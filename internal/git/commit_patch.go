package git

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// CommitPatch contains the metadata and format-patch output for one commit.
// Patch is an mbox-formatted patch that can be applied with git am.
type CommitPatch struct {
	Hash    string
	Subject string
	Message string
	Files   []CommitPatchFile
	Patch   []byte
}

// CommitPatchFile describes one path changed by a commit. OldPath is populated
// for renames and copies; Path is the destination path.
type CommitPatchFile struct {
	Path    string
	OldPath string
	Status  string
}

// ExportCommitPatch exports one commit as an mbox patch without changing the
// repository's refs, index, or worktree.
func ExportCommitPatch(repoPath, revision string) (CommitPatch, error) {
	if strings.TrimSpace(repoPath) == "" {
		return CommitPatch{}, errors.New("repository path must not be empty")
	}
	if revision == "" || strings.TrimSpace(revision) != revision || strings.ContainsRune(revision, '\x00') {
		return CommitPatch{}, errors.New("revision is empty or malformed")
	}

	resolved, err := run(repoPath, "rev-parse", "--verify", "--quiet", "--end-of-options", revision+"^{commit}")
	if err != nil {
		return CommitPatch{}, fmt.Errorf("resolve commit: %w", err)
	}
	hash := strings.TrimSpace(string(resolved))
	if hash == "" {
		return CommitPatch{}, errors.New("Git returned an empty commit hash")
	}

	metadata, err := readCommitMetadata(repoPath, hash)
	if err != nil {
		return CommitPatch{}, fmt.Errorf("read commit metadata: %w", err)
	}
	if metadata.parentCount > 1 {
		return CommitPatch{}, errors.New("暂不支持导出合并提交补丁")
	}

	fileOutput, err := run(repoPath, "diff-tree", "--root", "--no-commit-id", "--name-status", "-z", "-r", "-M", hash)
	if err != nil {
		return CommitPatch{}, fmt.Errorf("read commit files: %w", err)
	}
	files, err := parseCommitPatchFiles(fileOutput)
	if err != nil {
		return CommitPatch{}, fmt.Errorf("parse commit files: %w", err)
	}

	patch, err := run(
		repoPath,
		"format-patch", "-1", "--stdout", "--no-stat", "--no-signature", "--no-notes",
		"--no-ext-diff", "--no-textconv", hash,
	)
	if err != nil {
		return CommitPatch{}, fmt.Errorf("format commit patch: %w", err)
	}

	return CommitPatch{
		Hash:    hash,
		Subject: metadata.subject,
		Message: metadata.message,
		Files:   files,
		Patch:   patch,
	}, nil
}

type commitPatchMetadata struct {
	parentCount int
	subject     string
	message     string
}

func readCommitMetadata(repoPath, hash string) (commitPatchMetadata, error) {
	output, err := run(repoPath, "cat-file", "commit", hash)
	if err != nil {
		return commitPatchMetadata{}, err
	}
	headerEnd := bytes.Index(output, []byte("\n\n"))
	if headerEnd < 0 {
		return commitPatchMetadata{}, errors.New("Git returned a malformed commit object")
	}
	parentCount := 0
	for _, line := range bytes.Split(output[:headerEnd], []byte{'\n'}) {
		if bytes.HasPrefix(line, []byte("parent ")) {
			parentCount++
		}
	}

	message := output[headerEnd+2:]
	separator := bytes.IndexByte(message, '\n')
	if separator < 0 {
		return commitPatchMetadata{
			parentCount: parentCount,
			subject:     string(message),
		}, nil
	}
	subject := string(message[:separator])
	body := message[separator+1:]
	if len(body) > 0 && body[0] == '\n' {
		body = body[1:]
	}
	return commitPatchMetadata{
		parentCount: parentCount,
		subject:     subject,
		message:     string(body),
	}, nil
}

func parseCommitPatchFiles(output []byte) ([]CommitPatchFile, error) {
	if len(output) == 0 {
		return []CommitPatchFile{}, nil
	}
	fields := bytes.Split(output, []byte{0})
	if len(fields) < 2 || len(fields[len(fields)-1]) != 0 {
		return nil, errors.New("Git returned malformed NUL-delimited name-status data")
	}
	fields = fields[:len(fields)-1]
	files := make([]CommitPatchFile, 0, len(fields)/2)
	for index := 0; index < len(fields); {
		status := string(fields[index])
		index++
		if status == "" || index >= len(fields) {
			return nil, errors.New("Git returned an incomplete name-status entry")
		}
		oldPath := string(fields[index])
		index++
		path := oldPath
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			if index >= len(fields) {
				return nil, errors.New("Git returned an incomplete rename/copy entry")
			}
			path = string(fields[index])
			index++
		} else {
			oldPath = ""
		}
		files = append(files, CommitPatchFile{Path: path, OldPath: oldPath, Status: status})
	}
	return files, nil
}
