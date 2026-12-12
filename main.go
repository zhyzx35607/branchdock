package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"text/tabwriter"

	"github.com/zhyzx35607/branchdock/internal/commit_pick"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/stash_shelf"
	"github.com/zhyzx35607/branchdock/internal/web"
	"github.com/zhyzx35607/branchdock/internal/webui"
	"github.com/zhyzx35607/branchdock/internal/workspace_search"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		printUsage(os.Stderr)
		return 2
	}

	var err error
	switch args[0] {
	case "serve":
		err = serve(args[1:])
	case "list":
		err = list(args[1:])
	case "create":
		err = create(args[1:])
	case "stash":
		err = stash(args[1:])
	case "pick":
		err = pick(args[1:])
	case "workspaces":
		err = workspaces(args[1:])
	case "workspace-search":
		err = workspaceSearch(args[1:])
	case "web":
		err = searchWeb(args[1:])
	case "help", "--help", "-h":
		printUsage(os.Stdout)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知命令：%s\n", args[0])
		printUsage(os.Stderr)
		return 2
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：%v\n", err)
		return 1
	}
	return 0
}

func printUsage(out *os.File) {
	fmt.Fprintln(out, "Branchdock：本地 Git 并行开发工作区管理台")
	fmt.Fprintln(out, "用法：")
	fmt.Fprintln(out, "  branchdock serve --repo . --open       启动网页管理台")
	fmt.Fprintln(out, "  branchdock list [--repo .]              列出 Git 工作区")
	fmt.Fprintln(out, "  branchdock create --branch NAME [选项]  创建工作区")
	fmt.Fprintln(out, "  branchdock workspaces [选项]           列出 Git 工作区")
	fmt.Fprintln(out, "  branchdock workspace-search [选项] 文本 搜索多个工作区")
	fmt.Fprintln(out, "  branchdock web [选项]                  启动搜索网页")
	fmt.Fprintln(out, "  branchdock stash <list|preview|save|apply|drop> [选项]  管理 Git 暂存架")
	fmt.Fprintln(out, "  branchdock pick <branches|commits|apply|status|continue|abort> [选项]  挑选其他分支提交")
	fmt.Fprintln(out, "选项：")
	fmt.Fprintln(out, "  create --base REF      从基准创建新分支，默认 HEAD")
	fmt.Fprintln(out, "  create --existing      使用未被占用的已有分支")
	fmt.Fprintln(out, "  create --path DIR      指定工作区目录，可包含空格")
	fmt.Fprintln(out, "  workspace-search --workspace DIR  限定搜索工作区，可重复指定")
	fmt.Fprintln(out, "  workspace-search --context N       设置命中前后展示的行数（默认 2）")
	fmt.Fprintln(out, "  stash list --repo DIR  列出暂存及涉及文件；可加 --diff 查看差异")
	fmt.Fprintln(out, "  stash preview --path DIR  预览当前工作区改动")
	fmt.Fprintln(out, "  stash save --path DIR --message NOTE [--include-untracked]  保存改动")
	fmt.Fprintln(out, "  stash apply --repo DIR --ref stash@{0} --path DIR  应用并保留暂存")
	fmt.Fprintln(out, "  stash drop --repo DIR --ref stash@{0}  删除指定暂存")
	fmt.Fprintln(out, "  pick branches --path DIR  列出工作区仓库的本地分支")
	fmt.Fprintln(out, "  pick commits --path DIR --branch NAME  查看来源分支近期提交和文件")
	fmt.Fprintln(out, "  pick apply --path DIR --branch NAME --commit HASH  应用所选提交")
	fmt.Fprintln(out, "  pick status|continue|abort --path DIR  查看或处理未完成的挑选")
}

func workspaces(args []string) error {
	flags := flag.NewFlagSet("workspaces", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	root := flags.String("root", ".", "Git 仓库或工作区路径")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock workspaces [--root 路径]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("workspaces 不接受位置参数")
	}
	items, err := workspace_search.List(*root)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Println("未发现 Git 工作区。")
		return nil
	}
	writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "分支\t目录\t标识")
	for _, item := range items {
		fmt.Fprintf(writer, "%s\t%s\t%s\n", item.Branch, item.Path, item.ID)
	}
	return writer.Flush()
}

func workspaceSearch(args []string) error {
	flags := flag.NewFlagSet("workspace-search", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	root := flags.String("root", ".", "Git 仓库或工作区路径")
	contextLines := flags.Int("context", 2, "命中前后展示的上下文行数")
	var selections stringList
	flags.Var(&selections, "workspace", "选择工作区路径或标识，可重复")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock workspace-search [--root 路径] [--workspace 路径] [--context 行数] <文本>")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() == 0 {
		return errors.New("请提供要搜索的文本；运行 branchdock workspace-search --help 查看用法")
	}
	query := strings.Join(flags.Args(), " ")
	items, err := workspace_search.List(*root)
	if err != nil {
		return err
	}
	selected, err := workspace_search.Select(items, selections)
	if err != nil {
		return err
	}
	results, err := workspace_search.Search(context.Background(), selected, query, *contextLines)
	if err != nil {
		return err
	}
	if len(results) == 0 {
		fmt.Println("没有找到匹配内容。")
		return nil
	}
	for i, result := range results {
		if i > 0 {
			fmt.Println()
		}
		fmt.Printf("[%s] %s:%d\n%s\n", result.WorkspaceID, result.FilePath, result.Line, result.Branch)
		for _, line := range result.Before {
			fmt.Printf("  %5d  %s\n", line.Line, line.Text)
		}
		fmt.Printf("> %5d  %s\n", result.Line, result.Text)
		for _, line := range result.After {
			fmt.Printf("  %5d  %s\n", line.Line, line.Text)
		}
	}
	return nil
}

type stringList []string

func (items *stringList) String() string { return strings.Join(*items, ",") }

func (items *stringList) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("工作区路径不能为空")
	}
	*items = append(*items, value)
	return nil
}

func searchWeb(args []string) error {
	flags := flag.NewFlagSet("web", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	root := flags.String("root", ".", "Git 仓库或工作区路径")
	addr := flags.String("addr", "127.0.0.1:8080", "网页监听地址")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock web [--root 路径] [--addr 127.0.0.1:8080]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("web 不接受位置参数")
	}
	server, err := webui.New(*root)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("无法监听 %s：%w", *addr, err)
	}
	fmt.Printf("工作区搜索网页已启动：http://%s\n按 Ctrl+C 停止。\n", listener.Addr())
	return server.Serve(listener)
}

func pick(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printPickUsage(os.Stdout)
		return nil
	}
	subcommand, options := args[0], args[1:]
	flags := flag.NewFlagSet("pick "+subcommand, flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	path := flags.String("path", ".", "目标 Git 工作区目录")
	branch := flags.String("branch", "", "来源本地分支名称")
	commit := flags.String("commit", "", "要应用的提交编号")
	flags.Usage = func() {
		printPickUsage(flags.Output())
	}
	if err := flags.Parse(options); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("pick %s 不接受额外参数", subcommand)
	}
	var result commit_pick.Result
	var err error
	switch subcommand {
	case "branches":
		branches, err := commit_pick.ListBranches(*path)
		if err != nil {
			return err
		}
		if len(branches) == 0 {
			fmt.Println("仓库中没有本地分支。")
			return nil
		}
		for _, name := range branches {
			fmt.Println(name)
		}
	case "commits":
		if strings.TrimSpace(*branch) == "" {
			return errors.New("请通过 --branch 指定来源分支")
		}
		commits, err := commit_pick.ListCommits(*path, *branch)
		if err != nil {
			return err
		}
		writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(writer, "提交\t说明\t作者\t时间\t变更文件")
		for _, item := range commits {
			files := make([]string, 0, len(item.Files))
			for _, file := range item.Files {
				files = append(files, file.Status+" "+file.Path)
			}
			fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\n", item.Hash[:min(12, len(item.Hash))], item.Subject, item.Author, item.Date, strings.Join(files, ", "))
		}
		return writer.Flush()
	case "apply":
		if strings.TrimSpace(*branch) == "" || strings.TrimSpace(*commit) == "" {
			return errors.New("请通过 --branch 和 --commit 指定来源分支及提交")
		}
		result, err = commit_pick.Pick(*path, *branch, *commit)
	case "status":
		result, err = commit_pick.Status(*path)
	case "continue":
		result, err = commit_pick.Continue(*path)
	case "abort":
		result, err = commit_pick.Abort(*path)
	default:
		return fmt.Errorf("未知的 pick 子命令：%s（运行 branchdock pick --help 查看用法）", subcommand)
	}
	printPickResult(result)
	if err != nil {
		return err
	}
	if result.Conflict {
		return errors.New("挑选提交发生冲突；解决并暂存冲突文件后运行 branchdock pick continue，或运行 branchdock pick abort 放弃")
	}
	return nil
}

func printPickUsage(out io.Writer) {
	fmt.Fprintln(out, "用法：")
	fmt.Fprintln(out, "  branchdock pick branches --path DIR")
	fmt.Fprintln(out, "  branchdock pick commits --path DIR --branch NAME")
	fmt.Fprintln(out, "  branchdock pick apply --path DIR --branch NAME --commit HASH")
	fmt.Fprintln(out, "  branchdock pick status|continue|abort --path DIR")
	fmt.Fprintln(out, "从本地来源分支查看近期提交，并在指定目标工作区应用；冲突解决并暂存后继续，或放弃。")
}

func printPickResult(result commit_pick.Result) {
	if result.Message != "" {
		fmt.Println(result.Message)
	}
	if result.Operation != "" {
		fmt.Printf("未完成操作：%s\n", result.Operation)
	}
	if len(result.ConflictFiles) > 0 {
		fmt.Println("冲突文件：")
		for _, file := range result.ConflictFiles {
			fmt.Printf("  %s\n", file)
		}
	}
}

func serve(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", ".", "Git 仓库目录")
	addr := flags.String("addr", "127.0.0.1:8765", "本地监听地址")
	open := flags.Bool("open", false, "启动后打开默认浏览器")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock serve --repo . [--open] [--addr 127.0.0.1:8765]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("serve 不接受额外参数")
	}

	fmt.Println("正在检查 Git 可用性……")
	if err := gitrepo.CheckGit(); err != nil {
		return fmt.Errorf("无法使用 Git：%w", err)
	}
	fmt.Println("Git 可用。")
	repo, err := gitrepo.Open(*repoPath)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("无法监听 %s：%w", *addr, err)
	}
	url := "http://" + listener.Addr().String()
	fmt.Printf("网页管理台已启动：%s\n", url)
	if *open {
		openBrowser(url)
	}
	return http.Serve(listener, web.New(repo))
}

func list(args []string) error {
	flags := flag.NewFlagSet("list", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", ".", "Git 仓库目录")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock list [--repo .]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("list 不接受额外参数")
	}
	if err := gitrepo.CheckGit(); err != nil {
		return fmt.Errorf("无法使用 Git：%w", err)
	}
	repo, err := gitrepo.Open(*repoPath)
	if err != nil {
		return err
	}
	worktrees, err := repo.List()
	if err != nil {
		return err
	}
	writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "类型\t目录\t分支\t比较目标\t未提交改动\t领先\t落后")
	for _, worktree := range worktrees {
		kind := "关联工作区"
		if worktree.IsMain {
			kind = "主工作区"
		}
		branch := worktree.Branch
		if worktree.Detached || branch == "" {
			branch = "分离头指针"
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%d\t%d\t%d\n", kind, worktree.Path, branch, worktree.Target, worktree.Changes, worktree.Ahead, worktree.Behind)
	}
	return writer.Flush()
}

func create(args []string) error {
	flags := flag.NewFlagSet("create", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", ".", "Git 仓库目录")
	branch := flags.String("branch", "", "新建或已有分支名称")
	base := flags.String("base", "HEAD", "新分支的基准提交或分支")
	path := flags.String("path", "", "工作区目录，可包含空格")
	existing := flags.Bool("existing", false, "使用未被占用的已有分支")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock create --branch NAME [--base REF] [--path DIR] [--existing] [--repo .]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("create 不接受额外参数")
	}
	if strings.TrimSpace(*branch) == "" {
		return errors.New("请通过 --branch 指定分支名称")
	}
	if err := gitrepo.CheckGit(); err != nil {
		return fmt.Errorf("无法使用 Git：%w", err)
	}
	repo, err := gitrepo.Open(*repoPath)
	if err != nil {
		return err
	}
	createdPath, err := repo.Create(*branch, *base, *path, !*existing)
	if err != nil {
		return err
	}
	fmt.Printf("工作区已创建：%s\n", createdPath)
	fmt.Printf("切换目录：cd %s\n", shellQuote(createdPath))
	return nil
}

func stash(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printStashUsage(os.Stdout)
		return nil
	}
	subcommand, options := args[0], args[1:]
	switch subcommand {
	case "list":
		return stashList(options)
	case "preview":
		return stashPreview(options)
	case "save":
		return stashSave(options)
	case "apply":
		return stashApply(options)
	case "drop":
		return stashDrop(options)
	default:
		return fmt.Errorf("未知的 stash 子命令：%s（运行 branchdock stash --help 查看用法）", subcommand)
	}
}

func printStashUsage(out *os.File) {
	fmt.Fprintln(out, "用法：branchdock stash <list|preview|save|apply|drop> [选项]")
	fmt.Fprintln(out, "  list     列出 Git 暂存；--diff 同时显示文件差异")
	fmt.Fprintln(out, "  preview  预览工作区已暂存、未暂存及未跟踪文件")
	fmt.Fprintln(out, "  save     为当前工作区改动添加备注并保存")
	fmt.Fprintln(out, "  apply    将暂存应用到指定工作区，成功或冲突后均保留暂存")
	fmt.Fprintln(out, "  drop     单独删除指定暂存")
	fmt.Fprintln(out, "示例：branchdock stash save --path . --message \"修复登录\" --include-untracked")
}

func stashList(args []string) error {
	flags := flag.NewFlagSet("stash list", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", ".", "Git 仓库或工作区路径")
	showDiff := flags.Bool("diff", false, "显示每个文件的 Git 差异")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock stash list [--repo 路径] [--diff]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("stash list 不接受位置参数")
	}
	stashes, err := stash_shelf.List(*repoPath)
	if err != nil {
		return err
	}
	if len(stashes) == 0 {
		fmt.Fprintln(os.Stdout, "暂存架为空。")
		return nil
	}
	for i, item := range stashes {
		if i > 0 {
			fmt.Fprintln(os.Stdout)
		}
		fmt.Fprintf(os.Stdout, "%s  分支：%s  备注：%s", item.Ref, displayValue(item.Branch), displayValue(item.Message))
		if item.Date != "" {
			fmt.Fprintf(os.Stdout, "  时间：%s", item.Date)
		}
		fmt.Fprintln(os.Stdout)
		printStashFiles(item.Files, *showDiff)
	}
	return nil
}

func stashPreview(args []string) error {
	flags := flag.NewFlagSet("stash preview", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	path := flags.String("path", ".", "要预览的工作区目录")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock stash preview [--path 工作区目录]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("stash preview 不接受位置参数")
	}
	preview, err := stash_shelf.Preview(*path)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "工作区：%s  分支：%s\n", preview.Path, displayValue(preview.Branch))
	if len(preview.Files) == 0 {
		fmt.Fprintln(os.Stdout, "没有可暂存的改动。")
		return nil
	}
	for _, file := range preview.Files {
		printChangeFile(file)
	}
	return nil
}

func stashSave(args []string) error {
	flags := flag.NewFlagSet("stash save", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	path := flags.String("path", ".", "要保存改动的工作区目录")
	message := flags.String("message", "", "暂存备注")
	includeUntracked := flags.Bool("include-untracked", false, "同时保存未跟踪文件")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock stash save --message 备注 [--path 工作区目录] [--include-untracked]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("stash save 不接受位置参数")
	}
	if strings.TrimSpace(*message) == "" {
		return errors.New("请通过 --message 填写暂存备注")
	}
	item, err := stash_shelf.Save(*path, *message, *includeUntracked)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "已保存到 %s：%s（分支：%s）\n", item.Ref, item.Message, displayValue(item.Branch))
	return nil
}

func stashApply(args []string) error {
	flags := flag.NewFlagSet("stash apply", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", ".", "Git 仓库或工作区路径")
	ref := flags.String("ref", "", "要应用的暂存编号，如 stash@{0}")
	path := flags.String("path", ".", "应用到的目标工作区目录")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock stash apply --ref stash@{0} [--repo 仓库目录] [--path 目标工作区]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("stash apply 不接受位置参数")
	}
	if strings.TrimSpace(*ref) == "" {
		return errors.New("请通过 --ref 指定要应用的暂存")
	}
	result, err := stash_shelf.Apply(*repoPath, *ref, *path)
	if result.Conflict {
		fmt.Fprintf(os.Stdout, "应用发生冲突；原暂存已保留。%s\n", result.Message)
		for _, file := range result.ConflictFiles {
			fmt.Fprintf(os.Stdout, "冲突文件：%s\n", file)
		}
		if err != nil {
			return err
		}
		return errors.New("应用发生冲突，暂存仍保留在暂存架")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "已将 %s 应用到 %s；暂存仍保留在暂存架。\n", *ref, *path)
	if result.Message != "" {
		fmt.Fprintln(os.Stdout, result.Message)
	}
	return nil
}

func stashDrop(args []string) error {
	flags := flag.NewFlagSet("stash drop", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", ".", "Git 仓库或工作区路径")
	ref := flags.String("ref", "", "要删除的暂存编号，如 stash@{0}")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock stash drop --ref stash@{0} [--repo 仓库目录]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("stash drop 不接受位置参数")
	}
	if strings.TrimSpace(*ref) == "" {
		return errors.New("请通过 --ref 指定要删除的暂存")
	}
	if err := stash_shelf.Drop(*repoPath, *ref); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "已删除 %s。\n", *ref)
	return nil
}

func printStashFiles(files []stash_shelf.StashFile, showDiff bool) {
	if len(files) == 0 {
		fmt.Fprintln(os.Stdout, "  没有文件差异。")
		return
	}
	for _, file := range files {
		fmt.Fprintf(os.Stdout, "  %s  %s\n", file.Status, file.Path)
		if showDiff {
			printFileDiff(file.Binary, file.Diff)
		}
	}
}

func printChangeFile(file stash_shelf.File) {
	var kinds []string
	if file.Staged {
		kinds = append(kinds, "已暂存")
	}
	if file.Unstaged {
		kinds = append(kinds, "未暂存")
	}
	if file.Untracked {
		kinds = append(kinds, "未跟踪")
	}
	fmt.Fprintf(os.Stdout, "\n%s  %s\n", strings.Join(kinds, "/"), file.Path)
	printFileDiff(file.Binary, file.Diff)
}

func printFileDiff(binary bool, diff string) {
	if binary {
		fmt.Fprintln(os.Stdout, "  [二进制文件，无法显示文本差异]")
		return
	}
	if diff == "" {
		return
	}
	for _, line := range strings.Split(strings.TrimSuffix(diff, "\n"), "\n") {
		fmt.Fprintf(os.Stdout, "  %s\n", line)
	}
}

func displayValue(value string) string {
	if strings.TrimSpace(value) == "" {
		return "未知"
	}
	return value
}

func shellQuote(value string) string {
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

func openBrowser(url string) {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", url)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		command = exec.Command("xdg-open", url)
	}
	if err := command.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "无法自动打开浏览器，请手动访问 %q\n", url)
		return
	}
	go func() { _ = command.Wait() }()
}
