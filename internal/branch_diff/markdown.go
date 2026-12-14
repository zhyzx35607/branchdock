package branch_diff

import (
	"strconv"
	"strings"
)

// Markdown formats a comparison result as a reusable Markdown report.
func Markdown(result Result) string {
	var report strings.Builder
	report.WriteString("# 分支差异报告\n\n")
	report.WriteString("- 基准分支：" + markdownCodeSpan(result.Base) + "\n")
	report.WriteString("- 目标分支：" + markdownCodeSpan(result.Target) + "\n")
	report.WriteString("- 共同祖先：" + markdownCodeSpan(result.MergeBase) + "\n")
	report.WriteString("- 提交范围：" + markdownCodeSpan(result.MergeBase+".."+result.Base) + "（基准侧），" + markdownCodeSpan(result.MergeBase+".."+result.Target) + "（目标侧）\n")
	fmtSummary(&report, result)

	report.WriteString("\n## 提交列表\n\n")
	writeCommitTable(&report, "基准分支提交", result.BaseCommits)
	report.WriteByte('\n')
	writeCommitTable(&report, "目标分支提交", result.TargetCommits)

	report.WriteString("\n## 文件状态与行数\n\n")
	if len(result.Files) == 0 {
		report.WriteString("无文件差异。\n")
	} else {
		report.WriteString("| 文件 | 状态 | 新增行 | 删除行 | 类型 |\n")
		report.WriteString("| --- | --- | ---: | ---: | --- |\n")
		for _, file := range result.Files {
			fileType := "文本"
			if file.Binary {
				fileType = "二进制"
			}
			row := []string{
				markdownTableCell(file.Path),
				markdownTableCell(file.Status),
				intString(file.Additions),
				intString(file.Deletions),
				fileType,
			}
			report.WriteString("| " + strings.Join(row, " | ") + " |\n")
		}
	}

	report.WriteString("\n## 文件级差异\n\n")
	if result.Patch == "" {
		report.WriteString("无补丁内容。\n")
	} else {
		fence := markdownFence(result.Patch)
		report.WriteString(fence + "diff\n")
		report.WriteString(strings.TrimSuffix(result.Patch, "\n"))
		report.WriteByte('\n')
		report.WriteString(fence + "\n")
	}

	if result.Conflicted {
		report.WriteString("\n## 合并冲突\n\n")
		for _, path := range result.ConflictFiles {
			report.WriteString("- " + markdownCodeSpan(path) + "\n")
		}
	}
	return report.String()
}

func fmtSummary(report *strings.Builder, result Result) {
	report.WriteString("- 提交数：基准侧 " + intString(len(result.BaseCommits)) + "，目标侧 " + intString(len(result.TargetCommits)) + "\n")
	report.WriteString("- 文件数：" + intString(len(result.Files)) + "；新增 " + intString(result.Insertions) + " 行，删除 " + intString(result.Deletions) + " 行\n")
	if result.Conflicted {
		report.WriteString("- 合并预览：存在冲突\n")
	} else {
		report.WriteString("- 合并预览：无冲突\n")
	}
}

func writeCommitTable(report *strings.Builder, title string, commits []Commit) {
	report.WriteString("### " + title + "（相对共同祖先，" + intString(len(commits)) + " 个）\n\n")
	if len(commits) == 0 {
		report.WriteString("无提交。\n")
		return
	}
	report.WriteString("| 提交 | 摘要 |\n")
	report.WriteString("| --- | --- |\n")
	for _, commit := range commits {
		report.WriteString("| " + markdownTableCell(commit.Hash) + " | " + markdownTableCell(commit.Subject) + " |\n")
	}
}

func markdownTableCell(value string) string {
	value = strings.ReplaceAll(value, "&", "&amp;")
	value = strings.ReplaceAll(value, "<", "&lt;")
	value = strings.ReplaceAll(value, ">", "&gt;")
	value = strings.ReplaceAll(value, "\\", "\\\\")
	for _, character := range []string{"|", "`", "*", "_", "[", "]"} {
		value = strings.ReplaceAll(value, character, "\\"+character)
	}
	value = strings.ReplaceAll(value, "\r\n", "<br>")
	value = strings.ReplaceAll(value, "\n", "<br>")
	value = strings.ReplaceAll(value, "\r", "<br>")
	return value
}

func markdownCodeSpan(value string) string {
	fence := "`"
	for strings.Contains(value, fence) {
		fence += "`"
	}
	if strings.HasPrefix(value, " ") || strings.HasSuffix(value, " ") {
		value = " " + value + " "
	}
	return fence + value + fence
}

func markdownFence(value string) string {
	longestRun := 0
	currentRun := 0
	for _, character := range value {
		if character == '`' {
			currentRun++
			if currentRun > longestRun {
				longestRun = currentRun
			}
		} else {
			currentRun = 0
		}
	}
	if longestRun < 2 {
		longestRun = 2
	}
	return strings.Repeat("`", longestRun+1)
}

func intString(value int) string {
	return strconv.Itoa(value)
}
