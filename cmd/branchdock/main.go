package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"text/tabwriter"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
	"github.com/zhyzx35607/branchdock/internal/branch_review"
	"github.com/zhyzx35607/branchdock/internal/compare_link"
	gitstatus "github.com/zhyzx35607/branchdock/internal/git"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/merged_branch_cleanup"
	"github.com/zhyzx35607/branchdock/internal/revert_commit"
	"github.com/zhyzx35607/branchdock/internal/webui"
	"github.com/zhyzx35607/branchdock/internal/working_tree_patch"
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
	case "worktree":
		return worktree(args[1:], stdout, stderr)
	case "unmerged-worktree-commits":
		return unmergedWorktreeCommits(args[1:], stdout, stderr)
	case "workspace-search":
		return searchWorkspaces(args[1:], stdout, stderr)
	case "web":
		return serveWeb(args[1:], stdout, stderr)
	case "branch-diff":
		return branchDiff(args[1:], stdout, stderr)
	case "file-history":
		return fileHistory(args[1:], stdout, stderr)
	case "working-tree-patch":
		return workingTreePatch(args[1:], stdout, stderr)
	case "branch-cleanup":
		return branchCleanup(args[1:], stdout, stderr)
	case "branch-status":
		return branchStatus(args[1:], stdout, stderr)
	case "branch-commit-range":
		return branchCommitRange(args[1:], stdout, stderr)
	case "branch-review":
		return branchReview(args[1:], stdout, stderr)
	case "commit-range-patch":
		return commitRangePatch(args[1:], stdout, stderr)
	case "branch-activity":
		return branchActivity(args[1:], stdout, stderr)
	case "revert":
		return revertCommit(args[1:], stdout, stderr)
	default:
		printUsage(stderr)
		return fmt.Errorf("未知命令 %q", args[0])
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `branchdock：本地 Git 工作区管理工具

用法：
  branchdock workspaces [--root 路径]                         列出 Git 工作区
  branchdock worktree <create|list|remove|diff-file> [选项]      管理 Git 工作区
  branchdock worktree compare --root DIR --first PATH --second PATH [--json] 比较两个工作区的提交
  branchdock worktree overlaps [选项]                          查看跨工作区重复修改
  branchdock unmerged-worktree-commits --repo DIR --base BRANCH [--json] 查看各工作区尚未进入基准分支的提交
  branchdock workspace-search [选项] <文本>                    搜索多个工作区
  branchdock web [--root 路径] [--addr 127.0.0.1:8080]         启动网页搜索
  branchdock branch-diff [--root DIR|--repo DIR] (--base 分支 [--target 分支|--compare 分支] | --base-ref REF --target-ref REF) [--type 类型] [--file-path TEXT] [--extension EXT] [--file 路径] [--format markdown] [--output 文件] [--patch 文件] [--report 文件]  查看分支差异
  branchdock file-history --root DIR --file PATH [--commit HASH] [--json] [--out DEST]  查看文件历史、提交差异或另存历史文件
  branchdock working-tree-patch <list|export|export-net> [选项] 查看或导出工作区补丁
  branchdock branch-cleanup <list|preview|delete> [选项]       查看或清理已合并的本地分支
  branchdock branch-status --repo DIR --target BRANCH [--json] 查看本地分支相对目标的提交与工作区状态
  branchdock branch-commit-range --repo DIR --base BRANCH --target BRANCH [--json] 只读查看分支领先/落后提交
  branchdock branch-review [--repo DIR] --base REF [--scope committed|uncommitted] [--json] 只读审阅当前工作区的文件变化与同步状态
  branchdock commit-range-patch --repo DIR --range BASE..TARGET --output FILE 导出提交范围补丁
  branchdock branch-activity --repo DIR [--stale-after 30d] [--json] 查看全部本地分支的最近提交活跃度
  branchdock revert <preview|apply|status|continue|abort> [选项] 撤销提交并处理未完成操作

workspace-search 选项：
  --root 路径          Git 仓库或工作区路径（默认当前目录）
  --workspace 路径     选择工作区，可重复；默认搜索全部工作区
  --context 行数       每个命中前后展示的上下文行数（默认 2）

branch-diff 选项：
  --root DIR           Git 仓库或工作区路径（默认当前目录）
  --repo DIR           仓库路径（--root 的兼容别名）
  --base 分支          基准分支名称
  --target 分支        目标分支名称
  --compare 分支       目标分支名称（--target 的兼容别名）
  --base-ref REF       精确比较的基准提交端点（分支、标签或 commit-ish）
  --target-ref REF     精确比较的目标提交端点（分支、标签或 commit-ish）
  两种参数模式互斥；--base-ref 与 --target-ref 必须同时提供
  旧参数比较分支相对共同基点的差异；精确端点模式只比较两个提交快照
  --type 类型          只显示一种文件类型：code（代码）、config（配置）、docs（文档）、other（其他）；省略或 all 显示全部
  --file-path TEXT     按文件路径子串筛选；可重复指定，多项取任一匹配
  --extension EXT      按扩展名筛选；可重复指定，多项取任一匹配，可带或不带点
  --file 路径          显示指定文件的差异；可重复指定，默认仅显示摘要
  --format 格式        输出格式（支持 markdown；未指定时显示终端摘要）
  --output 文件        Markdown 输出文件；省略时 --format markdown 输出到终端
  --patch 文件         将完整补丁导出到文件，不在终端输出大段补丁
  --report 文件        将比较报告导出为 Markdown

branch-review 选项：
  --repo DIR           Git 工作区根目录（默认当前目录；兼容 --root 和 --path）
  --base REF           基准本地分支或远程跟踪引用（如 origin/main）
  --scope 范围         committed（默认）比较 base...HEAD；uncommitted 仅比较 HEAD 与工作区，包含暂存、未暂存和未跟踪文件
  --json               以 JSON 输出完整审阅对象
  仅基于本地 Git；不 fetch、不切换分支、不修改仓库，远端状态未知

file-history 选项：
  --root DIR           Git 仓库或工作区路径（默认当前目录）
  --file PATH          仓库内文件路径
  --commit HASH        查看指定提交对文件的差异；省略时列出文件提交历史
  --json               以 JSON 输出
  --out DEST           另存指定提交中的原始文件字节；需要 --commit，不覆盖已有文件

working-tree-patch 选项：
  list [--root DIR]    分层查看暂存、未暂存和未跟踪文件
  export --source SRC --file PATH [--file PATH...] [--output FILE]
                       导出 staged 或 unstaged 补丁；省略 --output 时补丁写入 stdout
  export-net [--root DIR] [--output FILE]
                       导出相对 HEAD 的已跟踪文件净差异；省略 --output 时补丁写入 stdout
  --root DIR           Git 仓库或工作区路径（默认当前目录）

branch-cleanup 选项：
  list --repo DIR --target BRANCH [--protect NAME,...]          查看本地分支状态和删除资格
  preview --repo DIR --target BRANCH (--branch NAME | --all)    只读预览所选分支的清理资格
  delete --repo DIR --target BRANCH --branch NAME [--yes]       预览后逐个确认并删除指定分支
  delete --repo DIR --target BRANCH --all [--yes]              逐个确认并删除安全候选分支

示例：
  branchdock worktree list --root .
  branchdock workspace-search --workspace ../feature --context 3 "配置加载"
  branchdock web --root .
  branchdock branch-cleanup list --repo . --target main
  branchdock branch-cleanup preview --repo . --target main --branch feature/done
  branchdock branch-cleanup delete --repo . --target main --all
  branchdock branch-status --repo . --target main
  branchdock branch-review --repo . --base main --scope committed
  branchdock branch-activity --repo . --stale-after 30d
  branchdock revert preview --root . --commit abc1234
  branchdock revert apply --root . --commit abc1234`)
}

func revertCommit(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printRevertUsage(stdout)
		return nil
	}
	subcommand, options := args[0], args[1:]
	switch subcommand {
	case "preview":
		return revertPreview(options, stdout, stderr)
	case "apply":
		return revertApply(options, stdout, stderr)
	case "status":
		return revertStatus(options, stdout, stderr)
	case "continue":
		return revertContinue(options, stdout, stderr)
	case "abort":
		return revertAbort(options, stdout, stderr)
	default:
		return fmt.Errorf("未知的 revert 子命令：%s（运行 branchdock revert --help 查看用法）", subcommand)
	}
}

func printRevertUsage(out io.Writer) {
	fmt.Fprintln(out, "用法：branchdock revert <preview|apply|status|continue|abort> [选项]")
	fmt.Fprintln(out, "  preview  只读预览提交撤销补丁")
	fmt.Fprintln(out, "  apply    撤销指定提交；需交互确认或添加 --yes")
	fmt.Fprintln(out, "  status   查看当前工作区未完成的 Git 操作")
	fmt.Fprintln(out, "  continue 解决冲突并暂存后，继续完成撤销")
	fmt.Fprintln(out, "  abort    放弃当前未完成的撤销")
	fmt.Fprintln(out, "选项：--path 路径（默认当前目录；--root 为兼容别名）；preview/apply 另需 --commit HASH；apply 可用 --yes 跳过交互确认")
	fmt.Fprintln(out, "示例：branchdock revert preview --path . --commit abc1234")
}

func revertCommitFlags(subcommand string, args []string, stderr io.Writer, needsCommit, needsConfirmation bool) (*flag.FlagSet, *string, *string, *bool, error) {
	flags := flag.NewFlagSet("revert "+subcommand, flag.ContinueOnError)
	flags.SetOutput(stderr)
	rootPath := flags.String("path", ".", "Git 仓库或工作区路径")
	flags.StringVar(rootPath, "root", ".", "Git 仓库或工作区路径（--path 的兼容别名）")
	var commitHash *string
	if needsCommit {
		commitHash = flags.String("commit", "", "要撤销的提交编号")
	}
	var confirmed *bool
	if needsConfirmation {
		confirmed = flags.Bool("yes", false, "跳过交互确认，明确确认撤销此提交")
	}
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "用法：branchdock revert %s [--path 路径|--root 路径]", subcommand)
		if needsCommit {
			fmt.Fprint(flags.Output(), " --commit HASH")
		}
		if needsConfirmation {
			fmt.Fprint(flags.Output(), " [--yes]")
		}
		fmt.Fprintln(flags.Output())
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, nil, nil, nil, flag.ErrHelp
		}
		return nil, nil, nil, nil, err
	}
	if flags.NArg() != 0 {
		return nil, nil, nil, nil, fmt.Errorf("revert %s 不接受位置参数", subcommand)
	}
	if strings.TrimSpace(*rootPath) == "" {
		return nil, nil, nil, nil, errors.New("Git 仓库目录不能为空")
	}
	if needsCommit && strings.TrimSpace(*commitHash) == "" {
		return nil, nil, nil, nil, errors.New("请通过 --commit 指定要撤销的提交")
	}
	return flags, rootPath, commitHash, confirmed, nil
}

func revertPreview(args []string, stdout, stderr io.Writer) error {
	_, rootPath, commitHash, _, err := revertCommitFlags("preview", args, stderr, true, false)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	commit, err := revert_commit.Preview(*rootPath, *commitHash)
	if err != nil {
		return err
	}
	return writeRevertPreview(stdout, commit)
}

func revertApply(args []string, stdout, stderr io.Writer) error {
	return revertApplyWithInput(args, stdout, stderr, os.Stdin)
}

func revertApplyWithInput(args []string, stdout, stderr io.Writer, input io.Reader) error {
	_, rootPath, commitHash, confirmed, err := revertCommitFlags("apply", args, stderr, true, true)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	commit, err := revert_commit.Preview(*rootPath, *commitHash)
	if err != nil {
		return err
	}
	if err := writeRevertPreview(stdout, commit); err != nil {
		return err
	}
	if !*confirmed {
		accepted, err := confirmRevertCommit(input, stderr, commit.Hash)
		if err != nil {
			return err
		}
		if !accepted {
			fmt.Fprintln(stdout, "已取消，未撤销提交。")
			return nil
		}
	}
	result, err := revert_commit.Apply(*rootPath, *commitHash)
	if err != nil {
		return err
	}
	if err := writeRevertResult(stdout, result); err != nil {
		return err
	}
	if result.Pending {
		return errors.New(result.Message)
	}
	return nil
}

func revertStatus(args []string, stdout, stderr io.Writer) error {
	return runRevertStatusLike("status", args, stdout, stderr, revert_commit.Status)
}

func revertContinue(args []string, stdout, stderr io.Writer) error {
	return runRevertStatusLike("continue", args, stdout, stderr, revert_commit.Continue)
}

func revertAbort(args []string, stdout, stderr io.Writer) error {
	return runRevertStatusLike("abort", args, stdout, stderr, revert_commit.Abort)
}

func runRevertStatusLike(subcommand string, args []string, stdout, stderr io.Writer, operation func(string) (revert_commit.Result, error)) error {
	_, rootPath, _, _, err := revertCommitFlags(subcommand, args, stderr, false, false)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	result, err := operation(*rootPath)
	if err != nil {
		return err
	}
	return writeRevertResult(stdout, result)
}

func writeRevertPreview(out io.Writer, commit revert_commit.Commit) error {
	if _, err := fmt.Fprintf(out, "提交：%s\n分支：%s\n说明：%s\n作者：%s\n时间：%s\n", commit.Hash, commit.Branch, commit.Subject, commit.Author, commit.Date); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "撤销影响文件："); err != nil {
		return err
	}
	if len(commit.Files) == 0 {
		if _, err := fmt.Fprintln(out, "  （无文件变更）"); err != nil {
			return err
		}
	}
	for _, file := range commit.Files {
		if _, err := fmt.Fprintf(out, "  %s %q\n", file.Status, file.Path); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(out, "撤销补丁："); err != nil {
		return err
	}
	if commit.Diff == "" {
		_, err := fmt.Fprintln(out, "（无文本补丁）")
		return err
	}
	if _, err := io.WriteString(out, commit.Diff); err != nil {
		return err
	}
	if !strings.HasSuffix(commit.Diff, "\n") {
		_, err := fmt.Fprintln(out)
		return err
	}
	return nil
}

func writeRevertResult(out io.Writer, result revert_commit.Result) error {
	if _, err := fmt.Fprintln(out, result.Message); err != nil {
		return err
	}
	if result.Pending {
		if _, err := fmt.Fprintf(out, "未完成操作：%s\n", result.Operation); err != nil {
			return err
		}
	}
	if len(result.ConflictFiles) > 0 {
		if _, err := fmt.Fprintln(out, "冲突文件："); err != nil {
			return err
		}
		for _, path := range result.ConflictFiles {
			if _, err := fmt.Fprintf(out, "  %q\n", path); err != nil {
				return err
			}
		}
	}
	return nil
}

func confirmRevertCommit(input io.Reader, output io.Writer, hash string) (bool, error) {
	file, ok := input.(*os.File)
	if !ok {
		return false, errors.New("撤销提交需要交互确认；非交互环境请显式使用 --yes")
	}
	info, err := file.Stat()
	if err != nil {
		return false, fmt.Errorf("无法检查确认输入：%w", err)
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return false, errors.New("撤销提交需要交互确认；非交互环境请显式使用 --yes")
	}
	if _, err := fmt.Fprintf(output, "确认撤销提交 %s？输入 y 继续，其他输入取消：", hash); err != nil {
		return false, err
	}
	answer, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("读取确认输入失败：%w", err)
	}
	return strings.EqualFold(strings.TrimSpace(answer), "y"), nil
}

func worktree(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printWorktreeUsage(stdout)
		return nil
	}
	switch args[0] {
	case "create":
		return createWorktree(args[1:], stdout, stderr)
	case "list":
		return listWorktrees(args[1:], stdout, stderr)
	case "remove":
		return removeWorktree(args[1:], stdout, stderr)
	case "diff-file":
		return worktreeFileDiff(args[1:], stdout, stderr)
	case "overlaps":
		return worktreeOverlaps(args[1:], stdout, stderr)
	case "unmerged-commits":
		return unmergedWorktreeCommits(args[1:], stdout, stderr)
	case "compare":
		return compareWorktrees(args[1:], stdout, stderr)
	default:
		return fmt.Errorf("未知的 worktree 子命令：%s（运行 branchdock worktree --help 查看用法）", args[0])
	}
}

func printWorktreeUsage(out io.Writer) {
	fmt.Fprintln(out, "用法：branchdock worktree <create|list|remove|diff-file|overlaps|unmerged-commits|compare> [选项]")
	fmt.Fprintln(out, "  create  在独立目录创建工作区；默认新建分支，可用 --existing 检出已有分支")
	fmt.Fprintln(out, "  list    列出 Git 工作区的路径、分支和未提交状态")
	fmt.Fprintln(out, "  remove  移除干净的关联工作区；不会删除其分支")
	fmt.Fprintln(out, "  diff-file 查看指定工作区文件在暂存、未暂存或未跟踪区域的差异")
	fmt.Fprintln(out, "  overlaps 查看多个工作区中重复修改的文件")
	fmt.Fprintln(out, "  unmerged-commits 查看相对基准分支的未合入提交")
	fmt.Fprintln(out, "  compare 比较两个已登记工作区独有的提交、提交文件变化和未提交状态")
	fmt.Fprintln(out, "选项：")
	fmt.Fprintln(out, "  --root 路径    Git 仓库或工作区路径（默认当前目录；适用于所有子命令）")
	fmt.Fprintln(out, "  diff-file --path 路径 --file 路径 --area 区域 [--json]；--path 默认 --root 所指工作区")
	fmt.Fprintln(out, "  --area 区域    staged、unstaged 或 untracked")
	fmt.Fprintln(out, "  --json         以 JSON 输出文件差异信息")
	fmt.Fprintln(out, "  overlaps [--root 路径] [--json] 查看跨工作区重复修改；JSON 输出稳定 API 对象")
	fmt.Fprintln(out, "  unmerged-commits --base 分支 [--root 路径] [--json] 查看每个登记工作区独有的提交和未提交文件")
	fmt.Fprintln(out, "  compare --root 路径 --first 路径 --second 路径 [--json] 比较两个工作区的提交历史和未提交文件")
	fmt.Fprintln(out, "示例：")
	fmt.Fprintln(out, "  branchdock worktree list --root .")
	fmt.Fprintln(out, "  branchdock worktree create --root . --branch feature/search --base main")
	fmt.Fprintln(out, "  branchdock worktree remove --root . --path ../repo-worktrees/feature/search --yes")
	fmt.Fprintln(out, "  branchdock worktree diff-file --root . --path ../repo-worktrees/feature/search --file src/main.go --area unstaged")
	fmt.Fprintln(out, "  branchdock worktree overlaps --root .")
	fmt.Fprintln(out, "  branchdock worktree unmerged-commits --root . --base main")
	fmt.Fprintln(out, "  branchdock worktree compare --root . --first ../repo/main --second ../repo/feature")
}

func compareWorktrees(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("worktree compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock worktree compare --first PATH --second PATH [--root DIR] [--json]")
		fmt.Fprintln(stderr, "只读比较两个已登记工作区的独有提交、提交文件变化和未提交文件；不会切换分支、合并或重置。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	firstPath := fs.String("first", "", "第一个已登记工作区路径")
	secondPath := fs.String("second", "", "第二个已登记工作区路径")
	jsonOutput := fs.Bool("json", false, "以 JSON 输出稳定 API 对象")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 worktree compare 选项失败：%w", err)
	}
	if fs.NArg() != 0 {
		return errors.New("worktree compare 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*firstPath) == "" {
		return errors.New("请通过 --first 指定第一个已登记工作区路径")
	}
	if strings.TrimSpace(*secondPath) == "" {
		return errors.New("请通过 --second 指定第二个已登记工作区路径")
	}

	repository, err := gitrepo.Open(*rootPath)
	if err != nil {
		return fmt.Errorf("打开 Git 仓库失败：%w", err)
	}
	comparison, err := repository.CompareWorktrees(*firstPath, *secondPath)
	if err != nil {
		return fmt.Errorf("比较工作区提交失败：%w", err)
	}
	if *jsonOutput {
		return json.NewEncoder(stdout).Encode(comparison)
	}
	return printWorktreeCommitComparison(stdout, comparison)
}

func printWorktreeCommitComparison(out io.Writer, comparison gitrepo.WorktreeCommitComparison) error {
	if _, err := fmt.Fprintln(out, "工作区提交比较（只读；不会切换分支、合并、重置或修改工作区）："); err != nil {
		return err
	}
	for _, side := range []struct {
		name string
		info gitrepo.WorktreeCommitSide
	}{
		{name: "第一工作区", info: comparison.First},
		{name: "第二工作区", info: comparison.Second},
	} {
		branch := side.info.Branch
		if side.info.Detached || branch == "" {
			branch = "（分离 HEAD）"
		}
		if _, err := fmt.Fprintf(out, "\n%s：%s\n分支：%s\nHEAD：%s\n", side.name, side.info.Path, branch, side.info.Head); err != nil {
			return err
		}
	}
	if comparison.SameHead {
		if _, err := fmt.Fprintln(out, "\nHEAD 状态：两个工作区指向相同提交；双方独有提交均为无。"); err != nil {
			return err
		}
	} else if comparison.HasCommonBase {
		if _, err := fmt.Fprintf(out, "\n共同提交基准：%s\n", comparison.MergeBase); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintln(out, "\n共同提交基准：无。没有共同基准；以下列出双方分别可达、但另一方不可达的全部提交。"); err != nil {
			return err
		}
	}
	if err := printUniqueWorktreeCommits(out, "第一工作区独有提交", comparison.FirstOnly); err != nil {
		return err
	}
	if err := printUniqueWorktreeCommits(out, "第二工作区独有提交", comparison.SecondOnly); err != nil {
		return err
	}
	for _, side := range []struct {
		name string
		info gitrepo.WorktreeCommitSide
	}{
		{name: "第一工作区未提交状态", info: comparison.First},
		{name: "第二工作区未提交状态", info: comparison.Second},
	} {
		if side.info.Dirty {
			if _, err := fmt.Fprintf(out, "\n%s：有变更（与已提交历史分开列出）\n", side.name); err != nil {
				return err
			}
			for _, file := range side.info.DirtyFiles {
				if _, err := fmt.Fprintf(out, "  [%s] %s\n", file.Status, file.Path); err != nil {
					return err
				}
			}
		} else if _, err := fmt.Fprintf(out, "\n%s：干净\n", side.name); err != nil {
			return err
		}
	}
	return nil
}

func printUniqueWorktreeCommits(out io.Writer, heading string, commits []gitrepo.WorktreeCommit) error {
	if _, err := fmt.Fprintf(out, "\n%s：\n", heading); err != nil {
		return err
	}
	if len(commits) == 0 {
		_, err := fmt.Fprintln(out, "  无")
		return err
	}
	for _, commit := range commits {
		if _, err := fmt.Fprintf(out, "  %s  %s\n", commit.Hash, commit.Subject); err != nil {
			return err
		}
		if len(commit.Files) == 0 {
			if _, err := fmt.Fprintln(out, "    文件变化：无"); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprintln(out, "    文件变化："); err != nil {
			return err
		}
		for _, file := range commit.Files {
			path := file.Path
			if file.OldPath != "" {
				path = file.OldPath + " -> " + file.Path
			}
			if _, err := fmt.Fprintf(out, "      [%s] %s\n", file.Status, path); err != nil {
				return err
			}
		}
	}
	return nil
}

func unmergedWorktreeCommits(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("unmerged-worktree-commits", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock unmerged-worktree-commits --repo DIR --base BRANCH [--json]")
		fmt.Fprintln(flags.Output(), "只读列出每个登记工作区相对本地基准分支的独有提交及未提交文件。")
		flags.PrintDefaults()
	}
	repoPath := flags.String("repo", ".", "Git 仓库或工作区路径")
	flags.StringVar(repoPath, "root", ".", "Git 仓库或工作区路径（--repo 的兼容别名）")
	base := flags.String("base", "", "作为比较基准的本地分支")
	jsonOutput := flags.Bool("json", false, "以 JSON 输出工作区列表")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 unmerged-worktree-commits 选项失败：%w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("unmerged-worktree-commits 不接受位置参数")
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*base) == "" {
		return errors.New("请通过 --base 指定本地基准分支")
	}

	repository, err := gitrepo.Open(*repoPath)
	if err != nil {
		return fmt.Errorf("打开 Git 仓库失败：%w", err)
	}
	worktrees, err := repository.ListWorktreesAgainstBase(*base)
	if err != nil {
		return fmt.Errorf("读取待合入工作区提交失败：%w", err)
	}
	if worktrees == nil {
		worktrees = []gitrepo.Worktree{}
	}
	if *jsonOutput {
		return json.NewEncoder(stdout).Encode(worktrees)
	}
	return printUnmergedWorktreeCommits(stdout, *base, worktrees)
}

func printUnmergedWorktreeCommits(out io.Writer, base string, worktrees []gitrepo.Worktree) error {
	if _, err := fmt.Fprintf(out, "基准分支：%s\n", base); err != nil {
		return err
	}
	if len(worktrees) == 0 {
		_, err := fmt.Fprintln(out, "仓库中没有登记的工作区。")
		return err
	}
	for _, worktree := range worktrees {
		branch := worktree.Branch
		if branch == "" {
			branch = "（分离 HEAD）"
		}
		if _, err := fmt.Fprintf(out, "\n工作区：%s\n分支：%s\n领先：%d 个提交，落后：%d 个提交\n", worktree.Path, branch, worktree.Ahead, worktree.Behind); err != nil {
			return err
		}
		if len(worktree.AheadCommits) == 0 {
			if _, err := fmt.Fprintln(out, "未合入提交：无"); err != nil {
				return err
			}
		} else {
			if _, err := fmt.Fprintln(out, "未合入提交："); err != nil {
				return err
			}
			for _, commit := range worktree.AheadCommits {
				if _, err := fmt.Fprintf(out, "  %s  %s\n", commit.Hash, commit.Subject); err != nil {
					return err
				}
			}
		}
		if len(worktree.UncommittedFiles) == 0 {
			if _, err := fmt.Fprintln(out, "未提交文件：无"); err != nil {
				return err
			}
		} else {
			if _, err := fmt.Fprintln(out, "未提交文件："); err != nil {
				return err
			}
			for _, file := range worktree.UncommittedFiles {
				if _, err := fmt.Fprintf(out, "  [%s] %s\n", file.Status, file.Path); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func worktreeOverlaps(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("worktree overlaps", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock worktree overlaps [--root DIR] [--json]")
		fmt.Fprintln(stderr, "只读列出两个或更多 Git 工作区都修改过的同一路径（跨工作区重复修改）。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	jsonOutput := fs.Bool("json", false, "以 JSON 输出稳定 API 对象")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 worktree overlaps 选项失败：%w", err)
	}
	if fs.NArg() != 0 {
		return errors.New("worktree overlaps 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}

	repository, err := gitrepo.Open(*rootPath)
	if err != nil {
		return fmt.Errorf("打开 Git 仓库失败：%w", err)
	}
	overlaps, err := repository.OverlappingWorktreeChanges()
	if err != nil {
		return fmt.Errorf("读取跨工作区重复修改失败：%w", err)
	}
	if *jsonOutput {
		if overlaps == nil {
			overlaps = []gitrepo.OverlappingWorktreeFile{}
		}
		return json.NewEncoder(stdout).Encode(overlaps)
	}
	if len(overlaps) == 0 {
		_, err := fmt.Fprintln(stdout, "没有发现跨工作区重复修改的文件。")
		return err
	}

	writer := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "重复文件路径\t工作区路径\t分支\t状态\t暂存\t未暂存\t未跟踪")
	for _, overlap := range overlaps {
		for _, worktree := range overlap.Worktrees {
			branch := worktree.Branch
			if branch == "" {
				branch = "（分离 HEAD）"
			}
			fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%v\t%v\t%v\n",
				overlap.Path, worktree.WorktreePath, branch, worktree.Status,
				worktreeOverlapPresence(worktree.Staged),
				worktreeOverlapPresence(worktree.Unstaged),
				worktreeOverlapPresence(worktree.Untracked))
		}
	}
	return writer.Flush()
}

func worktreeOverlapPresence(present bool) string {
	if present {
		return "是"
	}
	return "否"
}

func worktreeFileDiff(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("worktree diff-file", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock worktree diff-file --file PATH --area staged|unstaged|untracked [--root DIR] [--path DIR] [--json]")
		fmt.Fprintln(stderr, "只读显示指定 Git 工作区文件在一个变更区域中的差异。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	worktreePath := fs.String("path", "", "目标工作区目录；默认使用 --root 所指工作区")
	filePath := fs.String("file", "", "工作区内文件路径")
	area := fs.String("area", "", "差异区域：staged、unstaged 或 untracked")
	jsonOutput := fs.Bool("json", false, "以 JSON 输出")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 worktree diff-file 选项失败：%w", err)
	}
	if fs.NArg() != 0 {
		return errors.New("worktree diff-file 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*filePath) == "" {
		return errors.New("请通过 --file 指定工作区内文件路径")
	}
	if strings.TrimSpace(*area) == "" {
		return errors.New("请通过 --area 指定 staged、unstaged 或 untracked")
	}

	repository, err := gitrepo.Open(*rootPath)
	if err != nil {
		return fmt.Errorf("打开 Git 仓库失败：%w", err)
	}
	selectedWorktree := *worktreePath
	if strings.TrimSpace(selectedWorktree) == "" {
		selectedWorktree = repository.Root()
	}
	diff, err := repository.WorktreeFileDiff(selectedWorktree, *filePath, *area)
	if err != nil {
		return fmt.Errorf("读取工作区文件差异失败：%w", err)
	}
	if *jsonOutput {
		return json.NewEncoder(stdout).Encode(diff)
	}
	if _, err := fmt.Fprintf(stdout, "文件：%s\n区域：%s\n状态：%s\n", diff.Path, diff.Area, diff.Status); err != nil {
		return err
	}
	if diff.Renamed {
		if _, err := fmt.Fprintf(stdout, "原路径：%s\n", diff.OldPath); err != nil {
			return err
		}
	}
	if diff.Binary {
		_, err := fmt.Fprintln(stdout, "该文件为二进制文件，没有文本差异可显示。")
		return err
	}
	if diff.Diff == "" {
		_, err := fmt.Fprintln(stdout, "该文件没有可显示的文本差异。")
		return err
	}
	_, err = io.WriteString(stdout, diff.Diff)
	return err
}

func createWorktree(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("worktree create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock worktree create --branch 名称 [--base 分支] [--path 路径] [--existing] [--root 路径]")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	branch := fs.String("branch", "", "新建或已有分支名称")
	base := fs.String("base", "HEAD", "新分支的基准提交或分支")
	path := fs.String("path", "", "工作区目录，可包含空格；默认自动生成")
	existing := fs.Bool("existing", false, "使用未被其他工作区占用的已有分支")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("worktree create 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*branch) == "" {
		return errors.New("请通过 --branch 指定分支名称")
	}
	repository, err := gitrepo.Open(*rootPath)
	if err != nil {
		return fmt.Errorf("打开 Git 仓库失败：%w", err)
	}
	createdPath, err := repository.Create(*branch, *base, *path, !*existing)
	if err != nil {
		return fmt.Errorf("创建 Git 工作区失败：%w", err)
	}
	fmt.Fprintf(stdout, "工作区已创建：%s\n关联分支：%s\n", createdPath, *branch)
	return nil
}

func listWorktrees(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("worktree list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock worktree list [--root 路径]")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("worktree list 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	repository, err := gitrepo.Open(*rootPath)
	if err != nil {
		return fmt.Errorf("打开 Git 仓库失败：%w", err)
	}
	worktrees, err := repository.ListWorktrees()
	if err != nil {
		return fmt.Errorf("读取 Git 工作区失败：%w", err)
	}
	if len(worktrees) == 0 {
		fmt.Fprintln(stdout, "没有找到 Git 工作区。")
		return nil
	}

	writer := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "标记\t分支\t未提交\t领先提交数\t文件数\t新增行\t删除行\t摘要说明\t路径")
	for _, worktree := range worktrees {
		markers := make([]string, 0, 2)
		if worktree.Main {
			markers = append(markers, "主工作区")
		}
		if worktree.Current {
			markers = append(markers, "当前工作区")
		}
		marker := strings.Join(markers, "、")
		if marker == "" {
			marker = "-"
		}
		branch := worktree.Branch
		if branch == "" {
			branch = "（分离 HEAD）"
		}
		status := "无"
		if worktree.Dirty {
			status = "有"
		}
		ahead, changedFiles, insertions, deletions, summaryMessage := worktreeChangeSummary(worktree)
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			marker, branch, status, ahead, changedFiles, insertions, deletions, summaryMessage, worktree.Path)
	}
	return writer.Flush()
}

func worktreeChangeSummary(worktree gitrepo.Worktree) (ahead, changedFiles, insertions, deletions, message string) {
	if worktree.SummaryStatus != "ready" {
		message = strings.TrimSpace(worktree.SummaryMessage)
		if message == "" {
			switch worktree.SummaryStatus {
			case "clean":
				message = "没有提交或文件变化"
			default:
				message = "摘要暂不可用"
			}
		}
		return "—", "—", "—", "—", message
	}
	return fmt.Sprint(worktree.Ahead), fmt.Sprint(worktree.ChangedFiles),
		fmt.Sprint(worktree.Insertions), fmt.Sprint(worktree.Deletions), "—"
}

func removeWorktree(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("worktree remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock worktree remove --path 路径 --yes [--root 路径]")
		fmt.Fprintln(stderr, "只可移除非主工作区；有未提交或被忽略内容时会拒绝移除。移除工作区不会删除分支。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	path := fs.String("path", "", "要移除的关联工作区目录")
	confirmed := fs.Bool("yes", false, "确认移除 --path 指定的干净关联工作区")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("worktree remove 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*path) == "" {
		return errors.New("请通过 --path 指定要移除的工作区目录")
	}
	if !*confirmed {
		return errors.New("未移除工作区：请检查 --path 指定的目标，并添加 --yes 明确确认")
	}
	repository, err := gitrepo.Open(*rootPath)
	if err != nil {
		return fmt.Errorf("打开 Git 仓库失败：%w", err)
	}
	if err := repository.Remove(*path, true); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "工作区已移除：%s\n关联分支保留。\n", *path)
	return nil
}

func branchCleanup(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printBranchCleanupUsage(stdout)
		return nil
	}
	subcommand, options := args[0], args[1:]
	switch subcommand {
	case "list":
		return branchCleanupList(options, stdout, stderr)
	case "preview":
		return branchCleanupPreview(options, stdout, stderr)
	case "delete":
		return branchCleanupDelete(options, stdout, stderr)
	default:
		return fmt.Errorf("未知的 branch-cleanup 子命令：%s（运行 branchdock branch-cleanup --help 查看用法）", subcommand)
	}
}

func branchStatus(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("branch-status", flag.ContinueOnError)
	flags.SetOutput(stderr)
	repoPath := flags.String("repo", ".", "Git 仓库或工作区路径")
	target := flags.String("target", "", "比较基准的目标本地分支")
	jsonOutput := flags.Bool("json", false, "以 JSON 输出")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock branch-status --repo DIR --target BRANCH [--json]")
		fmt.Fprintln(flags.Output(), "只读取本地分支及工作区状态；未检出到工作区的分支改动数为 0，不代表工作区干净。")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 branch-status 选项失败：%w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("branch-status 不接受位置参数")
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*target) == "" {
		return errors.New("请通过 --target 指定目标本地分支")
	}

	statuses, err := gitstatus.ListBranchStatuses(*repoPath, *target)
	if err != nil {
		return err
	}
	if *jsonOutput {
		return json.NewEncoder(stdout).Encode(statuses)
	}
	fmt.Fprintf(stdout, "目标分支：%s\n", *target)
	fmt.Fprintln(stdout, "未检出到工作区的分支改动数显示为 0；这不代表工作区干净。")
	if len(statuses) == 0 {
		fmt.Fprintln(stdout, "仓库中没有本地分支。")
		return nil
	}
	writer := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "分支\t目标\t领先\t落后\t工作区改动数\t最近提交\t提交说明\t提交时间")
	for _, status := range statuses {
		fmt.Fprintf(writer, "%s\t%s\t%d\t%d\t%d\t%s\t%s\t%s\n",
			status.Branch, status.Target, status.Ahead, status.Behind, status.Changes,
			status.LastCommit, branchCleanupCell(status.LastCommitMessage), status.LastCommitTime)
	}
	return writer.Flush()
}

func branchReview(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("branch-review", flag.ContinueOnError)
	flags.SetOutput(stderr)
	repoPath := flags.String("repo", ".", "Git 工作区根目录")
	flags.StringVar(repoPath, "root", ".", "Git 工作区根目录（--repo 的兼容别名）")
	flags.StringVar(repoPath, "path", ".", "Git 工作区根目录（--repo 的兼容别名）")
	base := flags.String("base", "", "基准本地分支或远程跟踪引用（如 origin/main）")
	scope := flags.String("scope", string(branch_review.ScopeCommitted), "比较范围：committed（已提交）或 uncommitted（未提交）")
	var filePathFilters, extensionFilters branchDiffFiles
	flags.Var(&filePathFilters, "file-path", "按路径子串筛选文件，可重复指定")
	flags.Var(&extensionFilters, "extension", "按文件扩展名筛选文件，可重复指定")
	jsonOutput := flags.Bool("json", false, "以 JSON 输出完整审阅对象")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock branch-review [--repo DIR|--root DIR|--path DIR] --base REF [--scope committed|uncommitted] [--file-path TEXT] [--extension EXT] [--json]")
		fmt.Fprintln(flags.Output(), "--base 接受本地分支或远程跟踪引用（如 origin/main）；同步状态比较当前分支与所选基准，不改为比较 upstream。")
		fmt.Fprintln(flags.Output(), "committed 比较基准引用与 HEAD 的三点差异；uncommitted 仅比较 HEAD 与工作区，包含暂存、未暂存和未跟踪文件，不含已提交改动。")
		fmt.Fprintln(flags.Output(), "只读审阅：不 fetch、不切换分支、不修改仓库；仅基于本地 Git，远端状态未知。")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 branch-review 选项失败：%w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("branch-review 不接受位置参数")
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("Git 工作区目录不能为空")
	}
	if strings.TrimSpace(*base) == "" {
		return errors.New("请通过 --base 指定基准本地分支或远程跟踪引用")
	}
	reviewScope := branch_review.Scope(*scope)
	if reviewScope != branch_review.ScopeCommitted && reviewScope != branch_review.ScopeUncommitted {
		return fmt.Errorf("不支持的比较范围 %q（支持 committed、uncommitted）", *scope)
	}

	summary, err := branch_review.Review(*repoPath, *base, reviewScope)
	if err != nil {
		return fmt.Errorf("审阅分支失败：%w", err)
	}
	if summary.Scope == branch_review.ScopeCommitted && len(summary.Files) > 0 {
		compareURL, compareErr := compare_link.CompareURL(*repoPath, summary.Base, "HEAD")
		for index := range summary.Files {
			file := &summary.Files[index]
			if compareErr != nil {
				file.ViewError = compareErr.Error()
			} else {
				file.ViewURL = compare_link.FileURL(compareURL, file.Path)
			}
			file.ViewCommand = compare_link.FileCommand(*repoPath, summary.Base+"...HEAD", file.Path, file.OldPath)
		}
	} else if summary.Scope == branch_review.ScopeUncommitted {
		for index := range summary.Files {
			file := &summary.Files[index]
			file.ViewError = "未提交工作区改动没有 GitHub Compare 链接"
			if file.Status == "新增" {
				file.ViewCommand = compare_link.UntrackedFileCommand(*repoPath, file.Path)
			} else {
				file.ViewCommand = compare_link.FileCommand(*repoPath, "HEAD", file.Path, file.OldPath)
			}
		}
	}
	filter := branch_review.FileFilter{Paths: filePathFilters, Extensions: extensionFilters}
	filteredSummary := summary.Filter(filter)
	if *jsonOutput {
		return json.NewEncoder(stdout).Encode(filteredSummary)
	}

	fmt.Fprintf(stdout, "当前分支：%s\n", summary.Head)
	fmt.Fprintf(stdout, "基准分支：%s\n", summary.Base)
	if summary.Scope == branch_review.ScopeCommitted {
		fmt.Fprintf(stdout, "比较范围：committed（已提交，%s...HEAD）\n", summary.Base)
	} else {
		fmt.Fprintln(stdout, "比较范围：uncommitted（未提交，HEAD 与工作区；含暂存、未暂存及未跟踪文件，不含已提交改动）")
	}
	filesUnavailable := summary.Scope == branch_review.ScopeCommitted && summary.Sync.Status == "uncomparable"
	if filesUnavailable {
		fmt.Fprintln(stdout, "文件变化：未知（所选基准不可比较）")
	} else {
		fmt.Fprintf(stdout, "文件变化：%d 个，+%d / -%d\n", len(filteredSummary.Files), filteredSummary.Additions, filteredSummary.Deletions)
		if len(filePathFilters) > 0 || len(extensionFilters) > 0 {
			fmt.Fprintf(stdout, "筛选结果：%d/%d 个文件，+%d / -%d\n", len(filteredSummary.Files), summary.TotalFiles, filteredSummary.Additions, filteredSummary.Deletions)
		}
	}
	if filesUnavailable {
		fmt.Fprintln(stdout, "文件清单：无法比较，请先处理同步说明中的问题。")
	} else if len(summary.Files) == 0 {
		fmt.Fprintln(stdout, "文件清单：无文件变化。")
	} else if len(filteredSummary.Files) == 0 {
		fmt.Fprintln(stdout, "文件清单：无匹配文件。")
	} else {
		fmt.Fprintln(stdout, "文件清单：")
		fileTypes := map[branch_review.FileType]string{
			branch_review.FileTypeCode:   "代码",
			branch_review.FileTypeConfig: "配置",
			branch_review.FileTypeDocs:   "文档",
			branch_review.FileTypeOther:  "其他",
		}
		for _, file := range filteredSummary.Files {
			fmt.Fprintf(stdout, "  [%s] %s（类型：%s；+%d / -%d）\n", file.Status, file.Path, fileTypes[file.Type], file.Additions, file.Deletions)
			if file.ViewURL != "" {
				fmt.Fprintf(stdout, "    GitHub 文件链接：%s\n", file.ViewURL)
			} else if file.ViewError != "" {
				fmt.Fprintf(stdout, "    %s\n", file.ViewError)
			}
			if file.ViewCommand != "" {
				fmt.Fprintf(stdout, "    可复制命令：%s\n", file.ViewCommand)
			}
		}
	}
	fmt.Fprintf(stdout, "同步比较：%s → %s\n", summary.Sync.Current, summary.Sync.Target)
	syncLabel := summary.Sync.Status
	switch summary.Sync.Status {
	case "synced":
		syncLabel = "已同步"
	case "ahead":
		syncLabel = "领先"
	case "behind":
		syncLabel = "落后"
	case "diverged":
		syncLabel = "已分叉"
	case "uncomparable":
		syncLabel = "不可比较"
	}
	fmt.Fprintf(stdout, "同步状态：%s（%s）\n", syncLabel, summary.Sync.Status)
	if summary.Sync.Status == "uncomparable" {
		fmt.Fprintln(stdout, "领先/落后：未知（当前与目标不可比较）")
	} else {
		fmt.Fprintf(stdout, "领先/落后：%d / %d 个提交（当前相对目标）\n", summary.Sync.Ahead, summary.Sync.Behind)
	}
	fmt.Fprintf(stdout, "同步说明：%s\n", summary.Sync.Message)
	fmt.Fprintln(stdout, "同步依据：仅基于本地 Git；未执行 fetch，远端状态未知。")
	fmt.Fprintln(stdout, "只读审阅：不 fetch、不切换分支、不修改仓库。")
	fmt.Fprintln(stdout, "以下命令分别供手动复制，本次均未执行；fetch、merge 等操作可能修改仓库，请先核对说明。")
	for _, command := range summary.Sync.Commands {
		fmt.Fprintf(stdout, "可复制命令（%s）：%s\n", command.Label, command.Command)
	}
	fmt.Fprintf(stdout, "可复制命令：branchdock branch-review --repo %s --base %s --scope %s\n", shellQuote(*repoPath), shellQuote(summary.Base), summary.Scope)
	return nil
}

func shellQuote(value string) string {
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

func branchCommitRange(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("branch-commit-range", flag.ContinueOnError)
	flags.SetOutput(stderr)
	repoPath := flags.String("repo", "", "Git 仓库或工作区路径")
	base := flags.String("base", "", "基准本地分支名称")
	target := flags.String("target", "", "目标本地分支名称")
	jsonOutput := flags.Bool("json", false, "以 JSON 输出完整比较对象")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock branch-commit-range --repo DIR --base BRANCH --target BRANCH [--json]")
		fmt.Fprintln(flags.Output(), "只读比较两个本地分支；显示目标分支相对基准分支的领先/落后提交及摘要，不执行合并、切换分支或改写提交。")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 branch-commit-range 选项失败：%w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("branch-commit-range 不接受位置参数")
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("请通过 --repo 指定 Git 仓库目录")
	}
	if strings.TrimSpace(*base) == "" {
		return errors.New("请通过 --base 指定基准分支")
	}
	if strings.TrimSpace(*target) == "" {
		return errors.New("请通过 --target 指定目标分支")
	}

	comparison, err := gitstatus.CompareBranches(*repoPath, *base, *target)
	if err != nil {
		return fmt.Errorf("比较分支提交范围失败：%w", err)
	}
	if *jsonOutput {
		return json.NewEncoder(stdout).Encode(comparison)
	}

	fmt.Fprintf(stdout, "比较分支：%s...%s\n", comparison.Base, comparison.Target)
	fmt.Fprintf(stdout, "目标分支领先基准分支：%d 个提交\n", comparison.Ahead)
	fmt.Fprintf(stdout, "目标分支落后基准分支：%d 个提交\n", comparison.Behind)
	printBranchCommitRangeList(stdout, "领先提交清单（目标分支独有）：", comparison.AheadCommits)
	printBranchCommitRangeList(stdout, "落后提交清单（基准分支独有）：", comparison.BehindCommits)
	printBranchCommitRangeFiles(stdout, comparison)
	fmt.Fprintln(stdout, "只读查询：不执行合并、切换分支或改写提交。")
	return nil
}

func printBranchCommitRangeList(out io.Writer, heading string, commits []gitstatus.CommitSummary) {
	fmt.Fprintln(out, heading)
	if len(commits) == 0 {
		fmt.Fprintln(out, "  （无独有提交）")
		return
	}
	for _, commit := range commits {
		fmt.Fprintf(out, "  %s  %s\n", commit.Hash, commit.Subject)
	}
}

func printBranchCommitRangeFiles(out io.Writer, comparison gitstatus.Comparison) {
	fmt.Fprintf(out, "文件变化：%d 个，+%d / -%d\n", comparison.FilesChanged, comparison.Insertions, comparison.Deletions)
	if len(comparison.Files) == 0 {
		fmt.Fprintln(out, "文件清单：无文件变化。")
		return
	}
	fmt.Fprintln(out, "文件清单：")
	for _, file := range comparison.Files {
		fmt.Fprintf(out, "  [%s] %s（+%d / -%d）\n", file.Status, file.Path, file.Additions, file.Deletions)
	}
}

func printBranchCleanupUsage(out io.Writer) {
	fmt.Fprintln(out, "用法：branchdock branch-cleanup <list|preview|delete> [选项]")
	fmt.Fprintln(out, "  list    查看所有本地分支相对目标分支的合并状态、未推送提交和保护标志")
	fmt.Fprintln(out, "  preview 只读预览所选分支的清理资格，不修改任何分支")
	fmt.Fprintln(out, "  delete  展示检查结果后逐个确认；默认跳过当前和受保护分支")
	fmt.Fprintln(out, "示例：")
	fmt.Fprintln(out, "  branchdock branch-cleanup list --repo . --target main")
	fmt.Fprintln(out, "  branchdock branch-cleanup list --repo . --target main --protect release,stable")
	fmt.Fprintln(out, "  branchdock branch-cleanup preview --repo . --target main --branch feature/done")
	fmt.Fprintln(out, "  branchdock branch-cleanup delete --repo . --target main --branch feature/done")
	fmt.Fprintln(out, "  branchdock branch-cleanup delete --repo . --target main --all")
}

func newBranchCleanupFlagSet(subcommand string, stderr io.Writer) (*flag.FlagSet, *string, *string, *branchCleanupProtectFlags) {
	flags := flag.NewFlagSet("branch-cleanup "+subcommand, flag.ContinueOnError)
	flags.SetOutput(stderr)
	repoPath := flags.String("repo", ".", "Git 仓库或工作区路径")
	target := flags.String("target", "", "已合并提交的目标本地分支")
	var protected branchCleanupProtectFlags
	flags.Var(&protected, "protect", "额外保护的分支名称，可重复指定或用逗号分隔")
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "用法：branchdock branch-cleanup %s [选项]\n", subcommand)
		flags.PrintDefaults()
	}
	return flags, repoPath, target, &protected
}

func branchCleanupList(args []string, stdout, stderr io.Writer) error {
	flags, repoPath, target, protected := newBranchCleanupFlagSet("list", stderr)
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("branch-cleanup list 不接受位置参数")
	}
	if strings.TrimSpace(*target) == "" {
		return errors.New("请通过 --target 指定目标分支")
	}
	branches, err := merged_branch_cleanup.List(*repoPath, *target, branchCleanupOptions(*protected))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "目标分支：%s\n", *target)
	if len(branches) == 0 {
		fmt.Fprintln(stdout, "仓库中没有本地分支。")
		return nil
	}
	writer := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "分支\t已合并\t当前\t默认\t受保护\t已检出\t工作区脏\t最近提交\t提交说明\t提交时间\t未推送\t删除资格")
	for _, branch := range branches {
		hash := branch.LastCommit
		if len(hash) > 12 {
			hash = hash[:12]
		}
		unpushed := "否"
		if branch.HasUnpushedChanges {
			unpushed = "是"
		}
		eligibility := "可删除"
		if !branch.CanDelete {
			eligibility = "跳过：" + branch.Reason
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			branch.Name, branchCleanupFlag(branch.Merged), branchCleanupFlag(branch.Current), branchCleanupFlag(branch.Default),
			branchCleanupFlag(branch.Protected), branchCleanupFlag(branch.CheckedOut), branchCleanupFlag(branch.WorkingTreeDirty), branchCleanupCell(hash),
			branchCleanupCell(branch.LastMessage), branchCleanupCell(branch.CommitTime), unpushed, branchCleanupCell(eligibility))
	}
	return writer.Flush()
}

func branchCleanupPreview(args []string, stdout, stderr io.Writer) error {
	flags, repoPath, target, protected := newBranchCleanupFlagSet("preview", stderr)
	requested, all := addBranchCleanupSelectionFlags(flags)
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock branch-cleanup preview --repo DIR --target NAME (--branch NAME [--branch NAME] | --all) [--protect NAME,...]")
		fmt.Fprintln(flags.Output(), "只读显示所选分支是否已合并到目标、当前/默认/受保护状态及删除资格；不会修改任何分支。")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("branch-cleanup preview 不接受位置参数")
	}
	if strings.TrimSpace(*target) == "" {
		return errors.New("请通过 --target 指定目标分支")
	}
	if *all == (len(*requested) > 0) {
		return errors.New("请在 --all 和一个或多个 --branch 之间选择其一")
	}
	branches, err := merged_branch_cleanup.List(*repoPath, *target, branchCleanupOptions(*protected))
	if err != nil {
		return err
	}
	selected := branchCleanupSelectedNames(branches, *requested, *all)
	if len(selected) == 0 {
		fmt.Fprintln(stdout, "没有可选择的本地分支。")
		return nil
	}
	if err := writeBranchCleanupSelection(stdout, *target, selected, branches); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "只读预览：未修改任何分支。")
	return nil
}

func branchCleanupDelete(args []string, stdout, stderr io.Writer) error {
	return branchCleanupDeleteWithConfirmationInput(args, stdout, stderr, func() (*bufio.Reader, error) {
		return branchCleanupConfirmationReader(os.Stdin)
	})
}

func branchCleanupDeleteWithConfirmationInput(args []string, stdout, stderr io.Writer, getConfirmationInput func() (*bufio.Reader, error)) error {
	flags, repoPath, target, protected := newBranchCleanupFlagSet("delete", stderr)
	requested, all := addBranchCleanupSelectionFlags(flags)
	yes := flags.Bool("yes", false, "跳过交互确认；不会跳过任何安全检查")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock branch-cleanup delete --repo DIR --target NAME (--branch NAME [--branch NAME] | --all) [--yes] [--protect NAME,...]")
		fmt.Fprintln(flags.Output(), "交互模式会对每个可删除分支分别确认；--yes 表示明确确认所有安全候选分支。")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("branch-cleanup delete 不接受位置参数")
	}
	if strings.TrimSpace(*target) == "" {
		return errors.New("请通过 --target 指定目标分支")
	}
	if *all == (len(*requested) > 0) {
		return errors.New("请在 --all 和一个或多个 --branch 之间选择其一")
	}
	options := branchCleanupOptions(*protected)
	branches, err := merged_branch_cleanup.List(*repoPath, *target, options)
	if err != nil {
		return err
	}
	selected := branchCleanupSelectedNames(branches, *requested, *all)
	if len(selected) == 0 {
		fmt.Fprintln(stdout, "没有可选择的本地分支。")
		return nil
	}

	if err := writeBranchCleanupSelection(stdout, *target, selected, branches); err != nil {
		return err
	}
	toDelete := selected
	if !*yes {
		branchByName := make(map[string]merged_branch_cleanup.Branch, len(branches))
		for _, branch := range branches {
			branchByName[branch.Name] = branch
		}
		needsConfirmation := false
		for _, name := range selected {
			if branch, exists := branchByName[name]; exists && branch.CanDelete {
				needsConfirmation = true
				break
			}
		}
		var confirmationInput *bufio.Reader
		if needsConfirmation {
			confirmationInput, err = getConfirmationInput()
			if err != nil {
				return err
			}
		}
		toDelete = make([]string, 0, len(selected))
		for _, name := range selected {
			branch, exists := branchByName[name]
			if !exists || !branch.CanDelete {
				toDelete = append(toDelete, name)
				continue
			}
			confirmed, err := confirmBranchCleanup(confirmationInput, stderr, name)
			if err != nil {
				return err
			}
			if confirmed {
				toDelete = append(toDelete, name)
			} else {
				fmt.Fprintf(stdout, "已跳过：%s（未确认删除）\n", name)
			}
		}
	}

	result := merged_branch_cleanup.DeleteResult{Deleted: []string{}, Skipped: []merged_branch_cleanup.Skip{}}
	var deleteErr error
	if len(toDelete) > 0 {
		result, deleteErr = merged_branch_cleanup.Delete(*repoPath, *target, toDelete, options)
	}
	if len(result.Deleted) > 0 {
		fmt.Fprintf(stdout, "已删除：%s\n", strings.Join(result.Deleted, ", "))
	} else {
		fmt.Fprintln(stdout, "没有删除分支。")
	}
	for _, skipped := range result.Skipped {
		fmt.Fprintf(stdout, "跳过：%s（%s）\n", skipped.Name, skipped.Reason)
	}
	return deleteErr
}

func addBranchCleanupSelectionFlags(flags *flag.FlagSet) (*branchCleanupBranchFlags, *bool) {
	var requested branchCleanupBranchFlags
	flags.Var(&requested, "branch", "选择的本地分支，可重复指定")
	all := flags.Bool("all", false, "选择所有本地分支")
	return &requested, all
}

func branchCleanupSelectedNames(branches []merged_branch_cleanup.Branch, requested []string, all bool) []string {
	selected := make([]string, 0, len(requested))
	if all {
		selected = make([]string, 0, len(branches))
		for _, branch := range branches {
			selected = append(selected, branch.Name)
		}
		return selected
	}
	seen := make(map[string]bool, len(requested))
	for _, name := range requested {
		if !seen[name] {
			seen[name] = true
			selected = append(selected, name)
		}
	}
	return selected
}

func writeBranchCleanupSelection(out io.Writer, target string, selected []string, branches []merged_branch_cleanup.Branch) error {
	if _, err := fmt.Fprintf(out, "目标分支：%s\n所选分支检查结果：\n", target); err != nil {
		return err
	}
	writer := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "分支\t已合并\t当前\t默认\t受保护\t未推送\t状态")
	branchByName := make(map[string]merged_branch_cleanup.Branch, len(branches))
	for _, branch := range branches {
		branchByName[branch.Name] = branch
	}
	for _, name := range selected {
		branch, exists := branchByName[name]
		if !exists {
			fmt.Fprintf(writer, "%s\t否\t否\t否\t否\t-\t不存在（将跳过）\n", branchCleanupCell(name))
			continue
		}
		unpushed := "否"
		if branch.HasUnpushedChanges {
			unpushed = "是"
		}
		status := "可删除"
		if !branch.CanDelete {
			status = "跳过：" + branch.Reason
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", branchCleanupCell(name), branchCleanupFlag(branch.Merged),
			branchCleanupFlag(branch.Current), branchCleanupFlag(branch.Default), branchCleanupFlag(branch.Protected), unpushed, branchCleanupCell(status))
	}
	return writer.Flush()
}

func branchCleanupFlag(value bool) string {
	if value {
		return "是"
	}
	return "否"
}

func branchCleanupOptions(protected []string) merged_branch_cleanup.Options {
	options := merged_branch_cleanup.Options{SkipCurrent: true, SkipProtected: true}
	if len(protected) == 0 {
		return options
	}
	protectedNames := []string{"main", "master", "develop"}
	seen := map[string]bool{"main": true, "master": true, "develop": true}
	for _, name := range protected {
		if !seen[name] {
			seen[name] = true
			protectedNames = append(protectedNames, name)
		}
	}
	options.ProtectedBranches = protectedNames
	return options
}

func branchCleanupCell(value string) string {
	value = strings.ReplaceAll(value, "\t", " ")
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	if value == "" {
		return "-"
	}
	return value
}

func branchCleanupConfirmationReader(input io.Reader) (*bufio.Reader, error) {
	file, ok := input.(*os.File)
	if !ok {
		return nil, errors.New("删除操作需要交互确认；非交互环境请显式使用 --yes")
	}
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("无法检查确认输入：%w", err)
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return nil, errors.New("删除操作需要交互确认；非交互环境请显式使用 --yes")
	}
	return bufio.NewReader(input), nil
}

func confirmBranchCleanup(input *bufio.Reader, output io.Writer, branch string) (bool, error) {
	if _, err := fmt.Fprintf(output, "确认删除分支 %q？输入 y 继续，其他输入跳过：", branchCleanupCell(branch)); err != nil {
		return false, err
	}
	answer, err := input.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("读取确认输入失败：%w", err)
	}
	return strings.EqualFold(strings.TrimSpace(answer), "y"), nil
}

type branchCleanupBranchFlags []string

func (items *branchCleanupBranchFlags) String() string { return strings.Join(*items, ",") }

func (items *branchCleanupBranchFlags) Set(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return errors.New("分支名称不能为空")
	}
	*items = append(*items, value)
	return nil
}

type branchCleanupProtectFlags []string

func (items *branchCleanupProtectFlags) String() string { return strings.Join(*items, ",") }

func (items *branchCleanupProtectFlags) Set(value string) error {
	for _, name := range strings.Split(value, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			return errors.New("受保护的分支名称不能为空")
		}
		*items = append(*items, name)
	}
	return nil
}

type fileHistoryCommitDiff struct {
	Commit string       `json:"commit"`
	Diff   gitrepo.Diff `json:"diff"`
}

func fileHistory(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("file-history", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock file-history --root DIR --file PATH [--commit HASH] [--json] [--out DEST]")
		fmt.Fprintln(stderr, "默认列出文件提交历史，指定 --commit 查看差异；指定 --out 将该提交中的原始文件另存到新文件。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	filePath := fs.String("file", "", "仓库内文件路径")
	commitHash := fs.String("commit", "", "查看指定提交对文件的差异")
	jsonOutput := fs.Bool("json", false, "以 JSON 输出")
	outPath := fs.String("out", "", "将指定提交中的原始文件另存为新文件，不覆盖已有文件")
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
	if strings.TrimSpace(*outPath) != "" && strings.TrimSpace(*commitHash) == "" {
		return errors.New("使用 --out 另存文件时必须同时通过 --commit 指定提交")
	}
	if strings.TrimSpace(*outPath) != "" && *jsonOutput {
		return errors.New("另存历史文件时不能同时使用 --json")
	}

	repository, err := gitrepo.Open(*rootPath)
	if err != nil {
		return fmt.Errorf("打开 Git 仓库失败：%w", err)
	}
	if strings.TrimSpace(*commitHash) != "" {
		if strings.TrimSpace(*outPath) != "" {
			historicalFile, err := repository.ReadFileAtCommit(repository.Root(), *commitHash, *filePath)
			if err != nil {
				return fmt.Errorf("读取指定提交中的文件失败：%w", err)
			}
			if err := writeHistoricalFileExport(*outPath, historicalFile.Data); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "已将提交 %s 中的 %s 另存为 %s（%d 字节）。\n", historicalFile.Commit, historicalFile.Path, *outPath, len(historicalFile.Data))
			return nil
		}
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

func workingTreePatch(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printWorkingTreePatchUsage(stdout)
		return nil
	}
	switch args[0] {
	case "list":
		return workingTreePatchList(args[1:], stdout, stderr)
	case "export":
		return workingTreePatchExport(args[1:], stdout, stderr)
	case "export-net":
		return workingTreePatchExportNet(args[1:], stdout, stderr)
	default:
		if strings.HasPrefix(args[0], "-") {
			return workingTreePatchExport(args, stdout, stderr)
		}
		return fmt.Errorf("未知的 working-tree-patch 子命令：%s（运行 branchdock working-tree-patch --help 查看用法）", args[0])
	}
}

func printWorkingTreePatchUsage(out io.Writer) {
	fmt.Fprintln(out, "用法：branchdock working-tree-patch <list|export|export-net> [选项]")
	fmt.Fprintln(out, "  list    分层查看暂存区、未暂存和未跟踪文件")
	fmt.Fprintln(out, "  export  导出暂存区或工作区补丁；未跟踪文件不会写入补丁")
	fmt.Fprintln(out, "  export-net 导出相对 HEAD 的已跟踪文件净差异；未跟踪文件不会写入补丁，且不区分暂存区与工作区层级")
	fmt.Fprintln(out, "选项：--root DIR（默认当前目录）；export 还需 --source staged|unstaged 和至少一个 --file PATH，可重复指定；export-net 可选 --output FILE；省略 --output 时补丁仅写入 stdout")
}

func workingTreePatchList(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("working-tree-patch list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock working-tree-patch list [--root DIR]")
		fmt.Fprintln(stderr, "分层查看暂存区、未暂存和未跟踪文件；不会修改仓库状态。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 working-tree-patch list 选项失败：%w", err)
	}
	if fs.NArg() != 0 {
		return errors.New("working-tree-patch list 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}

	status, err := working_tree_patch.List(*rootPath)
	if err != nil {
		return fmt.Errorf("读取工作区状态失败：%w", err)
	}
	if len(status.Files) == 0 {
		fmt.Fprintln(stdout, "工作区状态：干净。")
		return nil
	}
	fmt.Fprintf(stdout, "工作区文件变化：%d 个\n", len(status.Files))
	printWorkingTreePatchStatusSection(stdout, "已暂存（staged）", status.Files, func(file working_tree_patch.StatusFile) bool {
		return file.Staged
	}, func(file working_tree_patch.StatusFile) string {
		return branchDiffFileStatusLabel(workingTreePatchStatusCode(file.Status, 0))
	})
	printWorkingTreePatchStatusSection(stdout, "未暂存（unstaged）", status.Files, func(file working_tree_patch.StatusFile) bool {
		return file.Unstaged
	}, func(file working_tree_patch.StatusFile) string {
		return branchDiffFileStatusLabel(workingTreePatchStatusCode(file.Status, 1))
	})
	printWorkingTreePatchStatusSection(stdout, "未跟踪（untracked）", status.Files, func(file working_tree_patch.StatusFile) bool {
		return file.Untracked
	}, func(working_tree_patch.StatusFile) string {
		return "未跟踪"
	})
	return nil
}

func printWorkingTreePatchStatusSection(out io.Writer, title string, files []working_tree_patch.StatusFile, matches func(working_tree_patch.StatusFile) bool, label func(working_tree_patch.StatusFile) string) {
	selected := make([]working_tree_patch.StatusFile, 0)
	for _, file := range files {
		if matches(file) {
			selected = append(selected, file)
		}
	}
	fmt.Fprintf(out, "%s（%d 个）：\n", title, len(selected))
	if len(selected) == 0 {
		fmt.Fprintln(out, "  （无）")
		return
	}
	for _, file := range selected {
		path := workingTreePatchDisplayPath(file.Path, file.OldPath)
		fmt.Fprintf(out, "  [%s] %s\n", label(file), path)
	}
}

func workingTreePatchStatusCode(status string, index int) string {
	if index < 0 || len(status) <= index {
		return ""
	}
	return string(status[index])
}

func workingTreePatchDisplayPath(path, oldPath string) string {
	if oldPath != "" && oldPath != path {
		return oldPath + " -> " + path
	}
	return path
}

func workingTreePatchExport(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("working-tree-patch export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock working-tree-patch export --source staged|unstaged --file PATH [--file PATH...] [--root DIR] [--output FILE]")
		fmt.Fprintln(stderr, "导出指定文件的暂存区或未暂存补丁；未跟踪文件会提示并排除。省略 --output 时，stdout 仅包含补丁。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	sourceName := fs.String("source", "", "补丁来源：staged（暂存区）或 unstaged（工作区未暂存改动）")
	outputPath := fs.String("output", "", "补丁输出文件；省略时写入 stdout")
	var selectedFiles workingTreePatchFiles
	fs.Var(&selectedFiles, "file", "要包含的仓库内文件路径，可重复指定")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 working-tree-patch export 选项失败：%w", err)
	}
	if fs.NArg() != 0 {
		return errors.New("working-tree-patch export 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	source := working_tree_patch.Source(strings.TrimSpace(*sourceName))
	if source != working_tree_patch.SourceStaged && source != working_tree_patch.SourceUnstaged {
		return errors.New("请通过 --source 指定 staged 或 unstaged")
	}
	if len(selectedFiles) == 0 {
		return errors.New("请至少通过一个 --file 指定要导出的文件")
	}

	result, err := working_tree_patch.Export(*rootPath, source, selectedFiles)
	if err != nil {
		return fmt.Errorf("导出工作区补丁失败：%w", err)
	}
	if strings.TrimSpace(*outputPath) != "" {
		if err := writeWorkingTreePatchExport(*rootPath, *outputPath, result.Patch); err != nil {
			return fmt.Errorf("写入工作区补丁失败：%w", err)
		}
	} else if _, err := io.WriteString(stdout, result.Patch); err != nil {
		return err
	}

	messageOutput := stdout
	if strings.TrimSpace(*outputPath) == "" {
		messageOutput = stderr
	}
	writeWorkingTreePatchExportSummary(messageOutput, result, *outputPath)
	return nil
}

func workingTreePatchExportNet(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("working-tree-patch export-net", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock working-tree-patch export-net [--root DIR] [--output FILE]")
		fmt.Fprintln(stderr, "导出相对 HEAD 的已跟踪文件净差异；不包含未跟踪文件，也不区分暂存区与工作区层级。")
		fmt.Fprintln(stderr, "省略 --output 时，stdout 仅包含补丁；无净差异时提示无需导出且不会创建补丁文件。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	outputPath := fs.String("output", "", "补丁输出文件；省略时将补丁写入 stdout")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 working-tree-patch export-net 选项失败：%w", err)
	}
	if fs.NArg() != 0 {
		return errors.New("working-tree-patch export-net 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}

	result, err := working_tree_patch.ExportNet(*rootPath)
	if err != nil {
		return fmt.Errorf("导出相对 HEAD 的工作区净补丁失败：%w", err)
	}
	repo, err := gitrepo.Open(*rootPath)
	if err != nil {
		return fmt.Errorf("无法确认 Git 工作区路径：%w", err)
	}
	absoluteRoot, err := filepath.EvalSymlinks(repo.Root())
	if err != nil {
		return fmt.Errorf("解析 Git 工作区路径失败：%w", err)
	}

	selectedOutputPath := strings.TrimSpace(*outputPath)
	if !result.Empty {
		if selectedOutputPath != "" {
			if err := writeWorkingTreePatchExport(*rootPath, selectedOutputPath, result.Patch); err != nil {
				return fmt.Errorf("写入相对 HEAD 的工作区净补丁失败：%w", err)
			}
		} else if _, err := io.WriteString(stdout, result.Patch); err != nil {
			return err
		}
	}

	messageOutput := stdout
	if selectedOutputPath == "" {
		messageOutput = stderr
	}
	writeWorkingTreeNetPatchSummary(messageOutput, absoluteRoot, result, selectedOutputPath)
	return nil
}

func writeWorkingTreeNetPatchSummary(out io.Writer, rootPath string, result working_tree_patch.NetResult, outputPath string) {
	fmt.Fprintf(out, "工作区：%s\nHEAD：%s\n", rootPath, result.Head)
	fmt.Fprintln(out, "补丁范围：仅包含相对 HEAD 的已跟踪文件净改动；未跟踪文件不包含在补丁中；不区分暂存区与工作区层级。")
	if result.Empty {
		fmt.Fprintln(out, "相对 HEAD 没有已跟踪文件净差异，无需导出补丁。")
		if strings.TrimSpace(outputPath) != "" {
			fmt.Fprintln(out, "未创建补丁文件。")
		}
	} else {
		fmt.Fprintf(out, "净差异文件清单（%d 个）：\n", len(result.Files))
		for _, file := range result.Files {
			path := workingTreePatchDisplayPath(file.Path, file.OldPath)
			if file.Binary {
				fmt.Fprintf(out, "  [%s] %s（二进制）\n", branchDiffFileStatusLabel(file.Status), path)
			} else {
				fmt.Fprintf(out, "  [%s] %s（+%d / -%d）\n", branchDiffFileStatusLabel(file.Status), path, file.Additions, file.Deletions)
			}
		}
		if strings.TrimSpace(outputPath) != "" {
			fmt.Fprintf(out, "净补丁已导出：%s\n", outputPath)
		}
	}
	if len(result.UntrackedFiles) > 0 {
		fmt.Fprintln(out, "以下未跟踪文件未包含在补丁中：")
		for _, path := range result.UntrackedFiles {
			fmt.Fprintf(out, "  %s\n", path)
		}
	}
}

func writeWorkingTreePatchExportSummary(out io.Writer, result working_tree_patch.Result, outputPath string) {
	sourceLabel := "暂存区（staged）"
	if result.Source == working_tree_patch.SourceUnstaged {
		sourceLabel = "工作区未暂存改动（unstaged）"
	}
	fmt.Fprintf(out, "补丁来源：%s\n", sourceLabel)
	if len(result.Files) == 0 {
		fmt.Fprintln(out, "导出文件清单：无跟踪文件差异。")
	} else {
		fmt.Fprintf(out, "导出文件清单（%d 个）：\n", len(result.Files))
		for _, file := range result.Files {
			path := workingTreePatchDisplayPath(file.Path, file.OldPath)
			if file.Binary {
				fmt.Fprintf(out, "  [%s] %s（二进制）\n", branchDiffFileStatusLabel(file.Status), path)
			} else {
				fmt.Fprintf(out, "  [%s] %s（+%d / -%d）\n", branchDiffFileStatusLabel(file.Status), path, file.Additions, file.Deletions)
			}
		}
	}
	if len(result.UntrackedFiles) > 0 {
		fmt.Fprintln(out, "以下未跟踪文件不会包含在补丁中：")
		for _, path := range result.UntrackedFiles {
			fmt.Fprintf(out, "  %s\n", path)
		}
	}
	if strings.TrimSpace(outputPath) != "" {
		fmt.Fprintf(out, "补丁已导出：%s\n", outputPath)
	}
}

type workingTreePatchFiles []string

func (files *workingTreePatchFiles) String() string {
	return strings.Join(*files, ",")
}

func (files *workingTreePatchFiles) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("文件路径不能为空")
	}
	*files = append(*files, value)
	return nil
}

func writeHistoricalFileExport(path string, data []byte) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("另存路径不能为空")
	}
	output, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("目标文件已存在，未覆盖：%s", path)
		}
		return fmt.Errorf("创建另存文件失败：%w", err)
	}
	if _, err := output.Write(data); err != nil {
		_ = output.Close()
		_ = os.Remove(path)
		return fmt.Errorf("写入另存文件失败：%w", err)
	}
	if err := output.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("关闭另存文件失败：%w", err)
	}
	return nil
}

func branchDiff(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("branch-diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock branch-diff [--root DIR|--repo DIR] (--base BRANCH [--target BRANCH|--compare BRANCH] | --base-ref REF --target-ref REF) [--type 类型] [--file-path TEXT] [--extension EXT] [--file PATH] [--format markdown] [--output FILE] [--patch FILE] [--report FILE]")
		fmt.Fprintln(stderr, "默认比较分支相对共同基点的独有提交与文件差异；使用成对的 --base-ref 和 --target-ref 精确比较两个提交快照。不会切换分支或修改工作区与索引。")
		fmt.Fprintln(stderr, "--type、--file-path 与 --extension 组合筛选文件；每类多次指定时匹配任一值，不同类别之间同时匹配。")
		fs.PrintDefaults()
	}
	rootPath := fs.String("root", ".", "Git 仓库或工作区路径")
	fs.StringVar(rootPath, "repo", ".", "Git 仓库或工作区路径（--root 的兼容别名）")
	baseBranch := fs.String("base", "", "基准分支名称")
	targetBranch := fs.String("target", "", "目标分支名称")
	fs.StringVar(targetBranch, "compare", "", "目标分支名称（--target 的兼容别名）")
	baseRef := fs.String("base-ref", "", "精确比较的基准提交端点（分支、标签或 commit-ish）")
	targetRef := fs.String("target-ref", "", "精确比较的目标提交端点（分支、标签或 commit-ish）")
	patchPath := fs.String("patch", "", "将完整补丁导出到指定文件")
	reportPath := fs.String("report", "", "将比较报告导出为 Markdown")
	format := fs.String("format", "", "输出格式（支持 markdown；默认显示终端摘要）")
	outputPath := fs.String("output", "", "Markdown 输出文件；省略时 --format markdown 输出到终端")
	typeFilter := fs.String("type", "", "文件类型筛选：code（代码）、config（配置）、docs（文档）、other（其他）；省略或 all 显示全部")
	var selectedFiles branchDiffFiles
	fs.Var(&selectedFiles, "file", "显示指定文件的差异，可重复指定")
	var filePathFilters, extensionFilters branchDiffFiles
	fs.Var(&filePathFilters, "file-path", "按文件路径子串筛选，可重复指定")
	fs.Var(&extensionFilters, "extension", "按文件扩展名筛选，可重复指定，可带或不带点")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 branch-diff 选项失败：%w", err)
	}
	if fs.NArg() != 0 {
		return errors.New("branch-diff 不接受位置参数")
	}
	fileType, err := parseBranchDiffFileType(*typeFilter)
	if err != nil {
		return err
	}
	formatValue := strings.TrimSpace(*format)
	if formatValue != "" && formatValue != "markdown" {
		return fmt.Errorf("不支持的输出格式 %q（仅支持 markdown）", *format)
	}
	outputSet := strings.TrimSpace(*outputPath) != ""
	reportSet := strings.TrimSpace(*reportPath) != ""
	if outputSet && reportSet {
		return errors.New("不能同时使用 --output 和 --report 指定 Markdown 输出路径")
	}
	markdownOutput := formatValue == "markdown" || outputSet
	markdownPath := strings.TrimSpace(*outputPath)
	if markdownPath == "" && reportSet {
		markdownPath = strings.TrimSpace(*reportPath)
	}
	if markdownPath != "" && strings.TrimSpace(*patchPath) != "" && filepath.Clean(markdownPath) == filepath.Clean(strings.TrimSpace(*patchPath)) {
		return errors.New("Markdown 报告与补丁不能导出到同一路径")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	var baseFlagSet, targetFlagSet, compareFlagSet, baseRefFlagSet, targetRefFlagSet bool
	fs.Visit(func(current *flag.Flag) {
		switch current.Name {
		case "base":
			baseFlagSet = true
		case "target":
			targetFlagSet = true
		case "compare":
			compareFlagSet = true
		case "base-ref":
			baseRefFlagSet = true
		case "target-ref":
			targetRefFlagSet = true
		}
	})
	legacyFlagsSet := baseFlagSet || targetFlagSet || compareFlagSet
	refFlagsSet := baseRefFlagSet || targetRefFlagSet
	if legacyFlagsSet && refFlagsSet {
		return errors.New("不能混用 --base/--target/--compare 与 --base-ref/--target-ref")
	}

	var result branch_diff.Result
	if refFlagsSet {
		if !baseRefFlagSet || strings.TrimSpace(*baseRef) == "" {
			return errors.New("精确端点比较需要通过 --base-ref 指定基准端点")
		}
		if !targetRefFlagSet || strings.TrimSpace(*targetRef) == "" {
			return errors.New("精确端点比较需要通过 --target-ref 指定目标端点")
		}
		result, err = branch_diff.CompareRefs(*rootPath, strings.TrimSpace(*baseRef), strings.TrimSpace(*targetRef))
	} else {
		if strings.TrimSpace(*baseBranch) == "" {
			return errors.New("请通过 --base 指定基准分支")
		}
		if strings.TrimSpace(*targetBranch) == "" {
			return errors.New("请通过 --target 或 --compare 指定目标分支")
		}
		result, err = branch_diff.Compare(*rootPath, *baseBranch, *targetBranch)
	}
	if err != nil {
		return fmt.Errorf("比较分支差异失败：%w", err)
	}
	for _, path := range selectedFiles {
		if !branchDiffHasFile(result.Files, path) {
			return fmt.Errorf("文件 %q 不在本次分支差异中", path)
		}
	}
	addBranchDiffFileView(*rootPath, &result)
	filteredResult, err := result.Filter(*rootPath, branch_review.FileFilter{
		Paths:      filePathFilters,
		Extensions: extensionFilters,
		Type:       fileType,
	})
	if err != nil {
		return fmt.Errorf("筛选分支差异失败：%w", err)
	}
	markdownReport := ""
	if markdownOutput || markdownPath != "" {
		markdownReport = branch_diff.MarkdownWithSummary(filteredResult, result)
	}

	if !markdownOutput {
		if result.ComparisonMode == branch_diff.ComparisonModeExactEndpoints {
			fmt.Fprintf(stdout, "精确端点比较：%s\n", result.ComparisonRange)
			fmt.Fprintln(stdout, "精确端点比较暂不支持 GitHub Compare 链接。")
		} else {
			fmt.Fprintf(stdout, "比较范围：%s\n", result.ComparisonRange)
			compareURL, compareErr := compare_link.CompareURL(*rootPath, result.Base, result.Target)
			if compareErr != nil {
				fmt.Fprintln(stdout, compareErr)
			} else {
				fmt.Fprintf(stdout, "GitHub Compare 链接：%s\n", compareURL)
			}
			fmt.Fprintf(stdout, "合并基点：%s\n", result.MergeBase)
			fmt.Fprintf(stdout, "提交数：%d\n", result.Commits)
			printBranchDiffCommits(stdout, result)
		}
		fmt.Fprintf(stdout, "文件变化：%d 个，+%d / -%d\n", result.TotalFiles, result.Insertions, result.Deletions)
		if len(filePathFilters) > 0 || len(extensionFilters) > 0 || fileType != "" {
			fmt.Fprintf(stdout, "筛选结果：%d/%d 个文件\n", len(filteredResult.Files), result.TotalFiles)
			fmt.Fprintf(stdout, "筛选后变化：%d 个，+%d / -%d\n", len(filteredResult.Files), filteredResult.Insertions, filteredResult.Deletions)
		}
		if result.Empty {
			fmt.Fprintln(stdout, "两个分支之间没有差异。")
		}
		if len(result.Files) == 0 {
			fmt.Fprintln(stdout, "文件清单：无文件变化。")
		} else if len(filteredResult.Files) == 0 {
			fmt.Fprintln(stdout, "文件清单：无匹配文件。")
		} else {
			fmt.Fprintln(stdout, "文件清单：")
			for _, file := range filteredResult.Files {
				fmt.Fprintf(stdout, "  [%s] %s（+%d / -%d）\n", branchDiffFileStatusLabel(file.Status), file.Path, file.Additions, file.Deletions)
				if file.ViewURL != "" {
					fmt.Fprintf(stdout, "    GitHub 文件链接：%s\n", file.ViewURL)
				} else if file.ViewError != "" {
					fmt.Fprintf(stdout, "    %s\n", file.ViewError)
				}
				if file.ViewCommand != "" {
					fmt.Fprintf(stdout, "    可复制命令：%s\n", file.ViewCommand)
				}
			}
		}
		if result.ComparisonMode == branch_diff.ComparisonModeExactEndpoints {
			fmt.Fprintln(stdout, "合并预览：未执行（精确端点比较不执行合并预览）。")
		} else if result.Conflicted {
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
	}

	if strings.TrimSpace(*patchPath) != "" {
		if err := writeBranchDiffExport(*patchPath, result.Patch); err != nil {
			return fmt.Errorf("导出补丁失败：%w", err)
		}
		if markdownOutput && markdownPath == "" {
			fmt.Fprintf(stderr, "补丁已导出：%s\n", *patchPath)
		} else {
			fmt.Fprintf(stdout, "补丁已导出：%s\n", *patchPath)
		}
	} else if !markdownOutput {
		fmt.Fprintln(stdout, "未输出完整补丁；如需导出，请使用 --patch FILE。")
	}
	if markdownOutput && markdownPath == "" {
		if _, err := io.WriteString(stdout, markdownReport); err != nil {
			return err
		}
	} else if markdownPath != "" {
		if err := writeBranchDiffExport(markdownPath, markdownReport); err != nil {
			return fmt.Errorf("导出 Markdown 报告失败：%w", err)
		}
		fmt.Fprintf(stdout, "Markdown 报告已导出：%s\n", markdownPath)
	}
	return nil
}

func parseBranchDiffFileType(value string) (branch_review.FileType, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "all", "全部":
		return "", nil
	case string(branch_review.FileTypeCode), "代码":
		return branch_review.FileTypeCode, nil
	case string(branch_review.FileTypeConfig), "配置":
		return branch_review.FileTypeConfig, nil
	case string(branch_review.FileTypeDocs), "文档":
		return branch_review.FileTypeDocs, nil
	case string(branch_review.FileTypeOther), "其他":
		return branch_review.FileTypeOther, nil
	default:
		return "", fmt.Errorf("不支持的文件类型 %q（支持 code、config、docs、other、all）", value)
	}
}

func addBranchDiffFileView(repoPath string, result *branch_diff.Result) {
	compareURL := ""
	var compareErr error
	if result.ComparisonMode == branch_diff.ComparisonModeThreeDot {
		compareURL, compareErr = compare_link.CompareURL(repoPath, result.Base, result.Target)
	}
	for index := range result.Files {
		file := &result.Files[index]
		if result.ComparisonMode == branch_diff.ComparisonModeThreeDot {
			if compareErr != nil {
				file.ViewError = compareErr.Error()
			} else {
				file.ViewURL = compare_link.FileURL(compareURL, file.Path)
			}
		} else {
			file.ViewError = "精确端点比较暂不支持 GitHub 文件链接。"
		}
		file.ViewCommand = compare_link.FileCommand(repoPath, result.ComparisonRange, file.Path, file.OldPath)
	}
}

func branchDiffFilterFiles(files []branch_diff.FileStat, fileType branch_review.FileType) []branch_diff.FileStat {
	if fileType == "" {
		return files
	}
	filtered := make([]branch_diff.FileStat, 0, len(files))
	for _, file := range files {
		if file.Type == fileType {
			filtered = append(filtered, file)
		}
	}
	return filtered
}

func branchDiffMarkdown(rootPath string, result branch_diff.Result, fileType branch_review.FileType) (string, error) {
	markdown := branch_diff.Markdown(result)
	if fileType == "" {
		return markdown, nil
	}

	filteredFiles := branchDiffFilterFiles(result.Files, fileType)
	var patch strings.Builder
	for _, file := range filteredFiles {
		filePatch, err := branchDiffFilePatch(rootPath, result, file.Path)
		if err != nil {
			return "", fmt.Errorf("读取文件 %q 的差异失败：%w", file.Path, err)
		}
		patch.WriteString(filePatch)
	}
	filteredResult := result
	filteredResult.Files = filteredFiles
	filteredResult.Patch = patch.String()
	filteredPatchMarkdown := branch_diff.Markdown(filteredResult)

	lines := strings.Split(markdown, "\n")
	var filtered strings.Builder
	inFileSection := false
	fileRowsStarted := false
	fileIndex := 0
	for index, line := range lines {
		switch line {
		case "## 文件状态与行数":
			inFileSection = true
			fileRowsStarted = false
		case "## 文件级差异":
			inFileSection = false
		}
		if inFileSection && strings.HasPrefix(line, "| 文件 |") {
			fileRowsStarted = true
		} else if inFileSection && fileRowsStarted && strings.HasPrefix(line, "| ") && !branchDiffMarkdownTableSeparator(line) {
			if fileIndex < len(result.Files) {
				include := result.Files[fileIndex].Type == fileType
				fileIndex++
				if !include {
					continue
				}
			}
		}
		filtered.WriteString(line)
		if index < len(lines)-1 {
			filtered.WriteByte('\n')
		}
	}
	return replaceBranchDiffMarkdownSection(filtered.String(), filteredPatchMarkdown, "## 文件级差异"), nil
}

func replaceBranchDiffMarkdownSection(markdown, replacement, heading string) string {
	sectionStart := strings.Index(markdown, heading)
	replacementStart := strings.Index(replacement, heading)
	if sectionStart < 0 || replacementStart < 0 {
		return markdown
	}

	sectionEnd := len(markdown)
	if nextSection := strings.Index(markdown[sectionStart+len(heading):], "\n## "); nextSection >= 0 {
		sectionEnd = sectionStart + len(heading) + nextSection + 1
	}
	replacementEnd := len(replacement)
	if nextSection := strings.Index(replacement[replacementStart+len(heading):], "\n## "); nextSection >= 0 {
		replacementEnd = replacementStart + len(heading) + nextSection + 1
	}
	return markdown[:sectionStart] + replacement[replacementStart:replacementEnd] + markdown[sectionEnd:]
}

func branchDiffMarkdownTableSeparator(line string) bool {
	return strings.Trim(line, " |:-") == ""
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

func writeWorkingTreePatchExport(repoPath, outputPath, content string) error {
	if strings.TrimSpace(outputPath) == "" {
		return errors.New("补丁输出路径不能为空")
	}
	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		return fmt.Errorf("无法确认 Git 工作区路径：%w", err)
	}
	repoRoot, err := filepath.EvalSymlinks(repo.Root())
	if err != nil {
		return fmt.Errorf("解析 Git 工作区路径失败：%w", err)
	}
	absoluteOutput, err := filepath.Abs(outputPath)
	if err != nil {
		return fmt.Errorf("解析补丁输出路径失败：%w", err)
	}
	if _, err := os.Lstat(absoluteOutput); err == nil {
		return fmt.Errorf("补丁输出文件已存在：%s", outputPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查补丁输出路径失败：%w", err)
	}
	resolvedOutput, err := resolvePathWithMissingTail(absoluteOutput)
	if err != nil {
		return fmt.Errorf("解析补丁输出路径失败：%w", err)
	}
	relativeOutput, err := filepath.Rel(repoRoot, resolvedOutput)
	if err != nil {
		return fmt.Errorf("比较补丁输出路径失败：%w", err)
	}
	if relativeOutput == "." || (relativeOutput != ".." && !strings.HasPrefix(relativeOutput, ".."+string(filepath.Separator))) {
		return errors.New("补丁输出必须位于 Git 工作区之外，避免改动源仓库")
	}
	if err := os.MkdirAll(filepath.Dir(resolvedOutput), 0o755); err != nil {
		return fmt.Errorf("创建补丁输出目录失败：%w", err)
	}
	file, err := os.OpenFile(resolvedOutput, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("补丁输出文件已存在：%s", outputPath)
		}
		return fmt.Errorf("创建补丁输出文件失败：%w", err)
	}
	if _, err := io.WriteString(file, content); err != nil {
		_ = file.Close()
		_ = os.Remove(resolvedOutput)
		return fmt.Errorf("写入补丁内容失败：%w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(resolvedOutput)
		return fmt.Errorf("关闭补丁输出文件失败：%w", err)
	}
	return nil
}

func resolvePathWithMissingTail(path string) (string, error) {
	current := filepath.Clean(path)
	missing := make([]string, 0)
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			for index := len(missing) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, missing[index])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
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
