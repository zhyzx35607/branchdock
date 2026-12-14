package branch_diff_test

import (
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
)

func TestMarkdownIncludesBothCommitListsFileStatsAndPatch(t *testing.T) {
	result := branch_diff.Result{
		Base:          "main|stable",
		Target:        "feature`next",
		MergeBase:     "abc123",
		Commits:       1,
		BaseCommits:   []branch_diff.Commit{{Hash: "basehash", Subject: "基准侧提交"}},
		TargetCommits: []branch_diff.Commit{{Hash: "targethash", Subject: "目标侧提交"}},
		Files:         []branch_diff.FileStat{{Path: "docs/a|b.md", Status: "修改", Additions: 2, Deletions: 1}},
		Insertions:    2,
		Deletions:     1,
		Patch:         "diff --git a/docs/a|b.md b/docs/a|b.md\n+```",
	}

	markdown := branch_diff.Markdown(result)
	for _, expected := range []string{
		"`main|stable`",
		"``feature`next``",
		"abc123..main|stable",
		"basehash",
		"targethash",
		"docs/a\\|b.md",
		"| 修改 | 2 | 1 | 文本 |",
		"````diff\ndiff --git a/docs/a|b.md b/docs/a|b.md\n+```\n````",
	} {
		if !strings.Contains(markdown, expected) {
			t.Errorf("Markdown report does not contain %q:\n%s", expected, markdown)
		}
	}
}
