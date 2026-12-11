package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"text/tabwriter"

	"github.com/zhyzx35607/branchdock/internal/branch_review"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/web"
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
	case "review":
		err = review(args[1:])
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
	fmt.Fprintln(out, "  branchdock review --base BRANCH [选项] 阅读分支改动摘要")
	fmt.Fprintln(out, "选项：")
	fmt.Fprintln(out, "  create --base REF      从基准创建新分支，默认 HEAD")
	fmt.Fprintln(out, "  create --existing      使用未被占用的已有分支")
	fmt.Fprintln(out, "  create --path DIR      指定工作区目录，可包含空格")
	fmt.Fprintln(out, "  review --repo DIR      要审阅的 Git 工作区，默认当前目录")
	fmt.Fprintln(out, "  review --base BRANCH   本地基准分支")
	fmt.Fprintln(out, "  review --scope RANGE   比较范围：committed 或 uncommitted，默认 committed")
	fmt.Fprintln(out, "示例：branchdock review --repo ../feature --base main --scope uncommitted")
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

func review(args []string) error {
	flags := flag.NewFlagSet("review", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", ".", "要审阅的 Git 工作区目录")
	base := flags.String("base", "", "本地基准分支")
	scopeName := flags.String("scope", string(branch_review.ScopeCommitted), "比较范围：committed 或 uncommitted")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock review --base BRANCH [--repo DIR] [--scope committed|uncommitted]")
		fmt.Fprintln(flags.Output(), "范围说明：committed 比较基准分支与当前分支提交；uncommitted 比较工作区及暂存区与当前提交。")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("review 不接受额外参数")
	}
	if strings.TrimSpace(*base) == "" {
		return errors.New("请通过 --base 指定本地基准分支")
	}
	scope := branch_review.Scope(*scopeName)
	if scope != branch_review.ScopeCommitted && scope != branch_review.ScopeUncommitted {
		return errors.New("--scope 仅支持 committed 或 uncommitted")
	}
	summary, err := branch_review.Review(*repoPath, *base, scope)
	if err != nil {
		return err
	}
	if len(summary.Files) == 0 {
		fmt.Fprintf(os.Stdout, "基准分支：%s\n当前分支：%s\n比较范围：%s\n没有发现文件改动。\n", summary.Base, summary.Head, scopeLabel(summary.Scope))
		return nil
	}
	added, deleted := 0, 0
	fmt.Fprintf(os.Stdout, "基准分支：%s\n当前分支：%s\n比较范围：%s\n", summary.Base, summary.Head, scopeLabel(summary.Scope))
	writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "状态\t新增行\t删除行\t文件")
	for _, file := range summary.Files {
		fmt.Fprintf(writer, "%s\t%d\t%d\t%s", file.Status, file.Additions, file.Deletions, file.Path)
		if file.Binary {
			fmt.Fprint(writer, "（二进制文件）")
		}
		fmt.Fprintln(writer)
		added += file.Additions
		deleted += file.Deletions
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "共 %d 个文件，新增 %d 行，删除 %d 行。\n", len(summary.Files), added, deleted)
	return nil
}

func scopeLabel(scope branch_review.Scope) string {
	if scope == branch_review.ScopeUncommitted {
		return "未提交改动"
	}
	return "已提交改动"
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
