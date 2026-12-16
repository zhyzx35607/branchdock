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

func TestMarkdownDescribesExactEndpointComparisonWithoutMergeClaims(t *testing.T) {
	result := branch_diff.Result{
		Base:                       "abc123",
		Target:                     "refs/tags/release/测试",
		ComparisonMode:             branch_diff.ComparisonModeExactEndpoints,
		ComparisonRange:            "abc123..refs/tags/release/测试",
		ReadOnly:                   true,
		UncommittedChangesIncluded: false,
		MergeBase:                  "must-not-be-reported",
		Commits:                    3,
		BaseCommits:                []branch_diff.Commit{{Hash: "hidden-base", Subject: "hidden"}},
		TargetCommits:              []branch_diff.Commit{{Hash: "hidden-target", Subject: "hidden"}},
		Files:                      []branch_diff.FileStat{{Path: "目录/新名.txt", OldPath: "目录/旧名.txt", Status: "重命名"}},
		Conflicted:                 true,
		ConflictFiles:              []string{"must-not-be-reported.txt"},
	}

	markdown := branch_diff.Markdown(result)
	for _, expected := range []string{
		"- 比较方向：`abc123` → `refs/tags/release/测试`",
		"- 比较方式：精确端点差异（仅比较两个提交快照）",
		"- 比较范围：`abc123..refs/tags/release/测试`",
		"- 工作区与索引：比较前后保持不变",
		"- 未提交改动：暂存、未暂存、未跟踪及忽略文件均未纳入比较",
		"- 合并预览：未执行（端点差异不代表合并结果）",
		"| 文件 | 原路径 | 状态 | 新增行 | 删除行 | 类型 |",
		"| 目录/新名.txt | 目录/旧名.txt | 重命名 | 0 | 0 | 文本 |",
	} {
		if !strings.Contains(markdown, expected) {
			t.Errorf("exact-endpoint Markdown does not contain %q:\n%s", expected, markdown)
		}
	}
	for _, unexpected := range []string{"must-not-be-reported", "提交列表", "提交数：", "合并冲突", "hidden-base", "hidden-target"} {
		if strings.Contains(markdown, unexpected) {
			t.Errorf("exact-endpoint Markdown contains misleading %q:\n%s", unexpected, markdown)
		}
	}
}
