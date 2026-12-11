package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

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

workspace-search 选项：
  --root 路径          Git 仓库或工作区路径（默认当前目录）
  --workspace 路径     选择工作区，可重复；默认搜索全部工作区
  --context 行数       每个命中前后展示的上下文行数（默认 2）

示例：
  branchdock workspace-search --workspace ../feature --context 3 "配置加载"
  branchdock web --root .`)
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
