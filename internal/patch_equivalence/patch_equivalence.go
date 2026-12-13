// Package patch_equivalence compares commits unique to one local branch with
// another branch, using Git's patch-equivalence analysis.
package patch_equivalence

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"unicode/utf8"
)

const (
	StatusPending    = "待应用"
	StatusEquivalent = "已有等价补丁"
	StatusUncertain  = "不确定"

	diffPreviewLimit = 12000
)

// Commit describes a commit that is reachable from the source branch but not
// from the target branch.
type Commit struct {
	Hash        string `json:"hash"`
	Subject     string `json:"subject"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
	DiffPreview string `json:"diff_preview"`
}

// Result summarizes the source-only commits and their patch-equivalence
// status against the target branch.
type Result struct {
	SourceBranch    string   `json:"source_branch"`
	TargetBranch    string   `json:"target_branch"`
	Commits         []Commit `json:"commits"`
	PendingCount    int      `json:"pending_count"`
	EquivalentCount int      `json:"equivalent_count"`
	UncertainCount  int      `json:"uncertain_count"`
}

type sourceCommit struct {
	hash    string
	parents []string
	subject string
}

// Compare classifies commits unique to sourceBranch by whether their patches
// are already represented in targetBranch. It only reads repository data.
// Branch arguments must be local branch names or refs/heads/... references.
func Compare(repoPath, sourceBranch, targetBranch string) (Result, error) {
	sourceRef, sourceName, err := localBranchRef(repoPath, sourceBranch)
	if err != nil {
		return Result{}, fmt.Errorf("来源分支无效：%w", err)
	}
	targetRef, targetName, err := localBranchRef(repoPath, targetBranch)
	if err != nil {
		return Result{}, fmt.Errorf("目标分支无效：%w", err)
	}

	commits, err := listSourceCommits(repoPath, targetRef, sourceRef)
	if err != nil {
		return Result{}, fmt.Errorf("读取来源分支提交失败：%w", err)
	}
	cherryStatuses, err := cherryStatuses(repoPath, targetRef, sourceRef)
	if err != nil {
		return Result{}, fmt.Errorf("判断补丁等价性失败：%w", err)
	}

	result := Result{
		SourceBranch: sourceName,
		TargetBranch: targetName,
		Commits:      make([]Commit, 0, len(commits)),
	}
	for _, source := range commits {
		preview, err := diffPreview(repoPath, source.hash)
		if err != nil {
			return Result{}, fmt.Errorf("读取提交 %s 的差异预览失败：%w", shortHash(source.hash), err)
		}
		item := Commit{
			Hash:        source.hash,
			Subject:     source.subject,
			DiffPreview: preview,
		}
		switch {
		case len(source.parents) > 1:
			item.Status = StatusUncertain
			item.Reason = "合并提交无法通过 git cherry 可靠判断补丁等价性。"
			result.UncertainCount++
		case cherryStatuses[source.hash] == '-':
			item.Status = StatusEquivalent
			item.Reason = "目标分支中已存在等价补丁。"
			result.EquivalentCount++
		case cherryStatuses[source.hash] == '+':
			item.Status = StatusPending
			item.Reason = "目标分支中未发现等价补丁。"
			result.PendingCount++
		default:
			item.Status = StatusUncertain
			item.Reason = "Git 未返回该提交的补丁等价性结果。"
			result.UncertainCount++
		}
		result.Commits = append(result.Commits, item)
	}
	return result, nil
}

func localBranchRef(repoPath, input string) (string, string, error) {
	name := input
	if strings.HasPrefix(name, "refs/heads/") {
		name = strings.TrimPrefix(name, "refs/heads/")
	} else if strings.HasPrefix(name, "refs/") {
		return "", "", errors.New("仅接受本地分支名或 refs/heads/... 引用")
	}
	if name == "" {
		return "", "", errors.New("分支名称不能为空")
	}
	ref := "refs/heads/" + name
	if _, err := git(repoPath, "check-ref-format", ref); err != nil {
		return "", "", fmt.Errorf("分支名称格式无效：%q", input)
	}
	if _, err := git(repoPath, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
		return "", "", fmt.Errorf("找不到本地分支 %q", input)
	}
	return ref, name, nil
}

func listSourceCommits(repoPath, targetRef, sourceRef string) ([]sourceCommit, error) {
	output, err := git(repoPath, "log", "--reverse", "--topo-order", "--format=%H%x00%P%x00%s%x1e", targetRef+".."+sourceRef)
	if err != nil {
		return nil, err
	}
	commits := make([]sourceCommit, 0)
	for _, record := range strings.Split(output, "\x1e") {
		record = strings.Trim(record, "\r\n\x00")
		if record == "" {
			continue
		}
		fields := strings.SplitN(record, "\x00", 3)
		if len(fields) != 3 || fields[0] == "" {
			return nil, errors.New("Git 返回了无法解析的提交记录")
		}
		commits = append(commits, sourceCommit{
			hash:    fields[0],
			parents: strings.Fields(fields[1]),
			subject: fields[2],
		})
	}
	return commits, nil
}

func cherryStatuses(repoPath, targetRef, sourceRef string) (map[string]byte, error) {
	output, err := git(repoPath, "cherry", "-v", targetRef, sourceRef)
	if err != nil {
		return nil, err
	}
	statuses := make(map[string]byte)
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		status := fields[0]
		if status != "+" && status != "-" {
			continue
		}
		fullHash, err := git(repoPath, "rev-parse", "--verify", "--quiet", fields[1]+"^{commit}")
		if err != nil {
			return nil, fmt.Errorf("解析 git cherry 提交编号 %q 失败", fields[1])
		}
		statuses[strings.TrimSpace(fullHash)] = status[0]
	}
	return statuses, nil
}

func diffPreview(repoPath, hash string) (string, error) {
	output, err := git(repoPath, "show", "--format=", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--binary", "--first-parent", hash)
	if err != nil {
		return "", err
	}
	if len(output) <= diffPreviewLimit {
		return output, nil
	}
	preview := output[:diffPreviewLimit]
	for !utf8.ValidString(preview) {
		preview = preview[:len(preview)-1]
	}
	return preview + "\n（差异预览已截断）", nil
}

func git(repoPath string, args ...string) (string, error) {
	gitArgs := append([]string{"-C", repoPath}, args...)
	command := exec.Command("git", gitArgs...)
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(output.String())
		if message != "" {
			return "", fmt.Errorf("%s", message)
		}
		return "", err
	}
	return output.String(), nil
}

func shortHash(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}
