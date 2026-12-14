package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/webui"
	"github.com/zhyzx35607/branchdock/internal/workspace_search"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "错误：", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "帮助" {
		printUsage(stdout)
		return nil
	}
	switch args[0] {
	case "workspaces":
		return listWorkspaces(args[1:], stdout, stderr)
	case "workspace-search":
		return searchWorkspaces(args[1:], stdout, stderr)
	case "web":
		return serveWeb(args[1:], stdout, stderr)
	case "branch-diff":
		return branchDiff(args[1:], stdout, stderr)
	case "file-history":
		return fileHistory(args[1:], stdout, stderr)
	default:
		printUsage(stderr)
		return fmt.Errorf("未知命令 %q", args[0])
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `branchdock：本地 Git 工作区管理工具

用法：
  branchdock workspaces [--root 路径]                         列出 Git 工作区
  branchdock workspace-search [选项] <文本>                    搜索多个工作区
  branchdock web [--root 路径] [--addr 127.0.0.1:8080]         启动网页搜索
  branchdock branch-diff [--root DIR] --base 分支 --target 分支 [--file 路径] [--patch 文件] [--report 文件]  查看分支差异
  branchdock file-history --root DIR --file PATH [--commit HASH] [--json]  查看文件历史或指定提交差异

workspace-search 选项：
  --root 路径          Git 仓库或工作区路径（默认当前目录）
  --workspace 路径     选择工作区，可重复；默认搜索全部工作区
  --context 行数       每个命中前后展示的上下文行数（默认 2）

branch-diff 选项：
  --root DIR           Git 仓库或工作区路径（默认当前目录）
  --base 分支          基准分支名称
  --target 分支        目标分支名称
  --file 路径          显示指定文件的差异；可重复指定，默认仅显示摘要
  --patch 文件         将完整补丁导出到文件，不在终端输出大段补丁
  --report 文件        将比较报告导出为 Markdown

file-history 选项：
  --root DIR           Git 仓库或工作区路径（默认当前目录）
  --file PATH          仓库内文件路径
  --commit HASH        查看指定提交对文件的差异；省略时列出文件提交历史
  --json               以 JSON 输出

示例：
  branchdock workspace-search --workspace ../feature --context 3 "配置加载"
  branchdock web --root .`)
}

type fileHistoryCommitDiff struct {
	Commit string       `json:"commit"`
	Diff   gitrepo.Diff `json:"diff"`
}

func fileHistory(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("file-history", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock file-history --root DIR --file PATH [--commit HASH] [--json]")
		fmt.Fprintln(stderr, "默认列出文件提交历史，指定 --commit 查看该提交对文件的差异。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	filePath := fs.String("file", "", "仓库内文件路径")
	commitHash := fs.String("commit", "", "查看指定提交对文件的差异")
	jsonOutput := fs.Bool("json", false, "以 JSON 输出")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 file-history 选项失败：%w", err)
	}
	if fs.NArg() != 0 {
		return errors.New("file-history 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*filePath) == "" {
		return errors.New("请通过 --file 指定仓库内文件路径")
	}

	repository, err := gitrepo.Open(*rootPath)
	if err != nil {
		return fmt.Errorf("打开 Git 仓库失败：%w", err)
	}
	if strings.TrimSpace(*commitHash) != "" {
		diff, err := repository.CommitFileDiff(repository.Root(), *commitHash, *filePath)
		if err != nil {
			return fmt.Errorf("读取指定提交的文件差异失败：%w", err)
		}
		if *jsonOutput {
			return json.NewEncoder(stdout).Encode(fileHistoryCommitDiff{Commit: *commitHash, Diff: diff})
		}
		fmt.Fprintf(stdout, "提交：%s\n文件：%s\n", *commitHash, diff.Path)
		if diff.Binary {
			fmt.Fprintln(stdout, "该提交中的文件为二进制文件，没有文本差异可显示。")
			return nil
		}
		if diff.Text == "" {
			fmt.Fprintln(stdout, "该提交没有可显示的文件差异。")
			return nil
		}
		_, err = io.WriteString(stdout, diff.Text)
		return err
	}

	entries, err := repository.FileHistory(repository.Root(), *filePath, 0)
	if err != nil {
		return fmt.Errorf("查询文件历史失败：%w", err)
	}
	if entries == nil {
		entries = []gitrepo.FileHistoryEntry{}
	}
	if *jsonOutput {
		return json.NewEncoder(stdout).Encode(entries)
	}
	if len(entries) == 0 {
		fmt.Fprintln(stdout, "没有找到该文件的提交历史。")
		return nil
	}
	fmt.Fprintf(stdout, "文件：%s\n提交历史：%d 条\n", *filePath, len(entries))
	for _, entry := range entries {
		fmt.Fprintf(stdout, "  %s  %s  %s  [%s]  %s\n", entry.Hash, entry.Date, entry.Author, branchDiffFileStatusLabel(entry.Status), entry.Subject)
		if entry.PreviousPath != "" && entry.PreviousPath != entry.Path {
			fmt.Fprintf(stdout, "    先前路径：%s\n", entry.PreviousPath)
		}
	}
	return nil
}

func branchDiff(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("branch-diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock branch-diff [--root DIR] --base BRANCH --target BRANCH [--file PATH] [--patch FILE] [--report FILE]")
		fmt.Fprintln(stderr, "比较两个分支的提交与文件差异；不会切换分支或修改工作区与索引。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	baseBranch := fs.String("base", "", "基准分支名称")
	targetBranch := fs.String("target", "", "目标分支名称")
	patchPath := fs.String("patch", "", "将完整补丁导出到指定文件")
	reportPath := fs.String("report", "", "将比较报告导出为 Markdown")
	var selectedFiles branchDiffFiles
	fs.Var(&selectedFiles, "file", "显示指定文件的差异，可重复指定")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 branch-diff 选项失败：%w", err)
	}
	if fs.NArg() != 0 {
		return errors.New("branch-diff 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*baseBranch) == "" {
		return errors.New("请通过 --base 指定基准分支")
	}
	if strings.TrimSpace(*targetBranch) == "" {
		return errors.New("请通过 --target 指定目标分支")
	}

	result, err := branch_diff.Compare(*rootPath, *baseBranch, *targetBranch)
	if err != nil {
		return fmt.Errorf("比较分支差异失败：%w", err)
	}
	for _, path := range selectedFiles {
		if !branchDiffHasFile(result.Files, path) {
			return fmt.Errorf("文件 %q 不在本次分支差异中", path)
		}
	}

	fmt.Fprintf(stdout, "比较范围：%s...%s\n", result.Base, result.Target)
	fmt.Fprintf(stdout, "合并基点：%s\n", result.MergeBase)
	fmt.Fprintf(stdout, "提交数：%d\n", result.Commits)
	printBranchDiffCommits(stdout, result)
	fmt.Fprintf(stdout, "文件变化：%d 个，+%d / -%d\n", len(result.Files), result.Insertions, result.Deletions)
	if result.Empty {
		fmt.Fprintln(stdout, "两个分支之间没有差异。")
	}
	if len(result.Files) == 0 {
		fmt.Fprintln(stdout, "文件清单：无文件变化。")
	} else {
		fmt.Fprintln(stdout, "文件清单：")
		for _, file := range result.Files {
			fmt.Fprintf(stdout, "  [%s] %s（+%d / -%d）\n", branchDiffFileStatusLabel(file.Status), file.Path, file.Additions, file.Deletions)
		}
	}
	if result.Conflicted {
		fmt.Fprintln(stdout, "冲突状态：存在冲突。")
		if len(result.ConflictFiles) == 0 {
			fmt.Fprintln(stdout, "冲突文件：未提供文件清单。")
		} else {
			fmt.Fprintln(stdout, "冲突文件：")
			for _, file := range result.ConflictFiles {
				fmt.Fprintf(stdout, "  %s\n", file)
			}
		}
	} else {
		fmt.Fprintln(stdout, "冲突状态：无冲突。")
	}

	if len(selectedFiles) > 0 {
		for index, path := range selectedFiles {
			if index > 0 {
				fmt.Fprintln(stdout)
			}
			fmt.Fprintf(stdout, "文件差异：%s\n", path)
			patch, err := branchDiffFilePatch(*rootPath, result, path)
			if err != nil {
				return fmt.Errorf("读取文件 %q 的差异失败：%w", path, err)
			}
			if patch == "" {
				fmt.Fprintln(stdout, "该文件没有可显示的差异。")
				continue
			}
			if _, err := io.WriteString(stdout, patch); err != nil {
				return err
			}
		}
	}

	if strings.TrimSpace(*patchPath) != "" {
		if err := writeBranchDiffExport(*patchPath, result.Patch); err != nil {
			return fmt.Errorf("导出补丁失败：%w", err)
		}
		fmt.Fprintf(stdout, "补丁已导出：%s\n", *patchPath)
	} else {
		fmt.Fprintln(stdout, "未输出完整补丁；如需导出，请使用 --patch FILE。")
	}
	if strings.TrimSpace(*reportPath) != "" {
		if err := writeBranchDiffExport(*reportPath, branch_diff.Markdown(result)); err != nil {
			return fmt.Errorf("导出 Markdown 报告失败：%w", err)
		}
		fmt.Fprintf(stdout, "Markdown 报告已导出：%s\n", *reportPath)
	}
	return nil
}

func printBranchDiffCommits(stdout io.Writer, result branch_diff.Result) {
	fmt.Fprintln(stdout, "基准分支独有提交：")
	printBranchDiffCommitList(stdout, result.BaseCommits)
	fmt.Fprintln(stdout, "目标分支独有提交：")
	printBranchDiffCommitList(stdout, result.TargetCommits)
}

func printBranchDiffCommitList(stdout io.Writer, commits []branch_diff.Commit) {
	if len(commits) == 0 {
		fmt.Fprintln(stdout, "  （无独有提交）")
		return
	}
	for _, commit := range commits {
		fmt.Fprintf(stdout, "  %s  %s\n", commit.Hash, commit.Subject)
	}
}

func branchDiffHasFile(files []branch_diff.FileStat, path string) bool {
	for _, file := range files {
		if file.Path == path {
			return true
		}
	}
	return false
}

func branchDiffFilePatch(rootPath string, result branch_diff.Result, path string) (string, error) {
	return result.FilePatch(rootPath, path)
}

func writeBranchDiffExport(path, content string) error {
	if path == "" || strings.TrimSpace(path) == "" {
		return errors.New("导出路径不能为空")
	}
	directory := filepath.Dir(path)
	if directory != "." {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return fmt.Errorf("创建导出目录失败：%w", err)
		}
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

type branchDiffFiles []string

func (files *branchDiffFiles) String() string {
	return strings.Join(*files, ",")
}

func (files *branchDiffFiles) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("文件路径不能为空")
	}
	*files = append(*files, value)
	return nil
}

func branchDiffFileStatusLabel(status string) string {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "A":
		return "新增"
	case "M":
		return "修改"
	case "D":
		return "删除"
	case "R":
		return "重命名"
	case "C":
		return "复制"
	case "T":
		return "类型变更"
	default:
		if strings.TrimSpace(status) == "" {
			return "状态未知"
		}
		return status
	}
}

func listWorkspaces(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("workspaces", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock workspaces [--root 路径]")
		fs.PrintDefaults()
	}
	root := fs.String("root", ".", "Git 仓库或工作区路径")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("workspaces 命令不接受位置参数")
	}
	workspaces, err := workspace_search.List(*root)
	if err != nil {
		return err
	}
	if len(workspaces) == 0 {
		fmt.Fprintln(stdout, "未发现 Git 工作区。")
		return nil
	}
	for _, workspace := range workspaces {
		fmt.Fprintf(stdout, "%s\t%s\t%s\n", workspace.Branch, workspace.Path, workspace.ID)
	}
	return nil
}

func searchWorkspaces(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("workspace-search", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock workspace-search [--root 路径] [--workspace 路径] [--context 行数] <文本>")
		fs.PrintDefaults()
	}
	root := fs.String("root", ".", "Git 仓库或工作区路径")
	contextLines := fs.Int("context", 2, "命中前后展示的上下文行数")
	var selections repeatedString
	fs.Var(&selections, "workspace", "选择工作区路径或标识，可重复")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("请提供要搜索的文本；运行 branchdock --help 查看示例")
	}
	query := strings.Join(fs.Args(), " ")
	workspaces, err := workspace_search.List(*root)
	if err != nil {
		return err
	}
	selected, err := chooseWorkspaces(workspaces, selections)
	if err != nil {
		return err
	}
	results, err := workspace_search.Search(context.Background(), selected, query, *contextLines)
	if err != nil {
		return err
	}
	if len(results) == 0 {
		fmt.Fprintln(stdout, "没有找到匹配内容。")
		return nil
	}
	for i, result := range results {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintf(stdout, "[%s] %s:%d\n%s\n", result.WorkspaceID, result.FilePath, result.Line, result.Branch)
		for _, line := range result.Before {
			fmt.Fprintf(stdout, "  %5d  %s\n", line.Line, line.Text)
		}
		fmt.Fprintf(stdout, "> %5d  %s\n", result.Line, result.Text)
		for _, line := range result.After {
			fmt.Fprintf(stdout, "  %5d  %s\n", line.Line, line.Text)
		}
	}
	return nil
}

type repeatedString []string

func (s *repeatedString) String() string { return strings.Join(*s, ",") }

func (s *repeatedString) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("工作区路径不能为空")
	}
	*s = append(*s, value)
	return nil
}

func chooseWorkspaces(all []workspace_search.Workspace, requested []string) ([]workspace_search.Workspace, error) {
	if len(requested) == 0 {
		return all, nil
	}
	selected := make([]workspace_search.Workspace, 0, len(requested))
	seen := make(map[string]bool)
	for _, value := range requested {
		matched := false
		for _, workspace := range all {
			match := value == workspace.ID || value == workspace.Path
			if !match {
				requestedPath, requestErr := filepath.Abs(value)
				workspacePath, workspaceErr := filepath.Abs(workspace.Path)
				match = requestErr == nil && workspaceErr == nil && filepath.Clean(requestedPath) == filepath.Clean(workspacePath)
			}
			if match {
				matched = true
				key := workspace.Path
				if !seen[key] {
					selected = append(selected, workspace)
					seen[key] = true
				}
				break
			}
		}
		if !matched {
			return nil, fmt.Errorf("工作区 %q 不在仓库的工作区列表中", value)
		}
	}
	return selected, nil
}

func serveWeb(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("web", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock web [--root 路径] [--addr 127.0.0.1:8080]")
		fs.PrintDefaults()
	}
	root := fs.String("root", ".", "Git 仓库或工作区路径")
	addr := fs.String("addr", "127.0.0.1:8080", "网页监听地址")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("web 命令不接受位置参数")
	}
	server, err := webui.New(*root)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "工作区搜索网页已启动：http://%s\n按 Ctrl+C 停止。\n", *addr)
	return server.ListenAndServe(*addr)
}
