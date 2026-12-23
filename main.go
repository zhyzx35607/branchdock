package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
	"github.com/zhyzx35607/branchdock/internal/branch_rename"
	"github.com/zhyzx35607/branchdock/internal/branch_review"
	"github.com/zhyzx35607/branchdock/internal/commit_locations"
	"github.com/zhyzx35607/branchdock/internal/commit_pick"
	"github.com/zhyzx35607/branchdock/internal/commit_recovery"
	"github.com/zhyzx35607/branchdock/internal/compare_link"
	gitstatus "github.com/zhyzx35607/branchdock/internal/git"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
	"github.com/zhyzx35607/branchdock/internal/merge_preview"
	"github.com/zhyzx35607/branchdock/internal/merged_branch_cleanup"
	"github.com/zhyzx35607/branchdock/internal/patch_equivalence"
	"github.com/zhyzx35607/branchdock/internal/revert_commit"
	"github.com/zhyzx35607/branchdock/internal/stash_files"
	"github.com/zhyzx35607/branchdock/internal/stash_shelf"
	"github.com/zhyzx35607/branchdock/internal/web"
	"github.com/zhyzx35607/branchdock/internal/webui"
	"github.com/zhyzx35607/branchdock/internal/workspace_search"
	"github.com/zhyzx35607/branchdock/internal/worktree_compare"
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
	case "revert":
		err = revertCommitCommand(args[1:], os.Stdout, os.Stderr)
	case "recover":
		err = recoverCommits(args[1:])
	case "commit-locations":
		err = commitLocations(args[1:])
	case "branch-cleanup":
		err = branchCleanup(args[1:])
	case "branch-status":
		err = branchStatus(args[1:])
	case "branch-commit-range":
		err = branchCommitRange(args[1:])
	case "branch-review":
		err = branchReview(args[1:])
	case "unmerged-worktree-commits":
		err = unmergedWorktreeCommits(args[1:])
	case "worktree":
		err = worktree(args[1:])
	case "commit-range-patch":
		err = commitRangePatch(args[1:])
	case "branch-rename":
		err = branchRename(args[1:])
	case "patch-equivalence":
		err = patchEquivalence(args[1:])
	case "merge-preview":
		err = mergePreview(args[1:])
	case "branch-diff":
		err = branchDiff(args[1:])
	case "file-history":
		err = fileHistory(args[1:])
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

func worktree(args []string) error {
	if len(args) == 0 {
		return errors.New("请指定 worktree 子命令：compare")
	}
	switch args[0] {
	case "compare":
		return worktree_compare.Compare(args[1:], os.Stdout, os.Stderr)
	default:
		return fmt.Errorf("未知的 worktree 子命令：%s（运行 branchdock --help 查看用法）", args[0])
	}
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
	fmt.Fprintln(out, "  branchdock stash <list|files|diff-file|export-file|preview|save|apply|drop> [选项]  管理 Git 暂存架")
	fmt.Fprintln(out, "  branchdock pick <branches|commits|preview|apply|status|continue|abort> [选项]  挑选其他分支提交")
	fmt.Fprintln(out, "  branchdock revert <preview|apply|status|continue|abort> [选项]  撤销提交并处理未完成操作")
	fmt.Fprintln(out, "  branchdock recover <list|preview|create> [选项]  根据本地 reflog 查找提交并创建分支")
	fmt.Fprintln(out, "  branchdock commit-locations [--repo DIR] --commit HASH [--json]  查询包含提交的分支、工作树和标签")
	fmt.Fprintln(out, "  branchdock branch-cleanup <list|preview|delete> [选项]  查看或清理已合并的本地分支")
	fmt.Fprintln(out, "  branchdock branch-status --repo DIR --target BRANCH [--json]  查看本地分支相对目标的提交与工作区状态")
	fmt.Fprintln(out, "  branchdock branch-commit-range --repo DIR --base BRANCH --target BRANCH [--json]  只读查看分支领先/落后提交清单")
	fmt.Fprintln(out, "  branchdock branch-review [--repo DIR] --base REF [--scope committed|uncommitted] [--json]  只读审阅当前工作区的文件变化与同步状态")
	fmt.Fprintln(out, "  branchdock unmerged-worktree-commits --repo DIR --base BRANCH [--json]  只读查看所有工作区相对基准分支的未合入提交和未提交文件")
	fmt.Fprintln(out, "  branchdock worktree compare --root DIR --first PATH --second PATH [--json]  只读比较两个工作区的提交和未提交文件")
	fmt.Fprintln(out, "  branchdock commit-range-patch --repo DIR --range BASE..TARGET --output FILE  导出提交范围补丁到仓库之外的新文件")
	fmt.Fprintln(out, "  branchdock branch-rename --path DIR --branch NAME [--yes]  重命名工作区当前分支")
	fmt.Fprintln(out, "  branchdock patch-equivalence --repo DIR --source BRANCH --target BRANCH  比较源分支提交的补丁分类")
	fmt.Fprintln(out, "  branchdock merge-preview --repo DIR --source BRANCH --target BRANCH  预览分支合并结果")
	fmt.Fprintln(out, "  branchdock branch-diff [--root DIR|--repo DIR] (--base BRANCH [--target BRANCH|--compare BRANCH] | --base-ref REF --target-ref REF) [--file PATH] [--format markdown] [--output FILE] [--report FILE] [--patch FILE]  查看分支差异并可导出报告或补丁")
	fmt.Fprintln(out, "  branchdock file-history --repo DIR --file PATH [--commit HASH] [--json] [--out DEST]  查看文件历史、提交差异或另存历史文件")
	fmt.Fprintln(out, "选项：")
	fmt.Fprintln(out, "  create --base REF      从基准创建新分支，默认 HEAD")
	fmt.Fprintln(out, "  create --existing      使用未被占用的已有分支")
	fmt.Fprintln(out, "  create --path DIR      指定工作区目录，可包含空格")
	fmt.Fprintln(out, "  workspace-search --workspace DIR  限定搜索工作区，可重复指定")
	fmt.Fprintln(out, "  workspace-search --context N       设置命中前后展示的行数（默认 2）")
	fmt.Fprintln(out, "  stash list --repo DIR  列出暂存及涉及文件；可加 --diff 查看差异")
	fmt.Fprintln(out, "  stash files --repo DIR --query TEXT [--json]  按文件名或路径搜索暂存")
	fmt.Fprintln(out, "  stash diff-file --repo DIR --ref REF --file PATH --version VERSION [--json]  与当前工作区比较")
	fmt.Fprintln(out, "  stash export-file --repo DIR --ref REF --file PATH --version VERSION --out DEST  另存为新文件")
	fmt.Fprintln(out, "  stash preview --path DIR  预览当前工作区改动")
	fmt.Fprintln(out, "  stash save --path DIR --message NOTE [--include-untracked]  保存改动")
	fmt.Fprintln(out, "  stash apply --repo DIR --ref stash@{0} --path DIR  应用并保留暂存")
	fmt.Fprintln(out, "  stash drop --repo DIR --ref stash@{0}  删除指定暂存")
	fmt.Fprintln(out, "  pick branches --path DIR  列出工作区仓库的本地分支")
	fmt.Fprintln(out, "  pick commits --path DIR --branch NAME  查看来源分支近期提交和文件")
	fmt.Fprintln(out, "  pick preview --path DIR --branch NAME --commit HASH  预览提交元信息、变更文件和统一 diff")
	fmt.Fprintln(out, "  pick apply --path DIR --branch NAME --commit HASH  应用所选提交")
	fmt.Fprintln(out, "  pick status --path DIR  只读查看挑选状态，不刷新索引")
	fmt.Fprintln(out, "  pick continue|abort --path DIR  继续或放弃未完成的挑选")
	fmt.Fprintln(out, "  revert preview --path DIR --commit HASH  只读预览提交撤销补丁")
	fmt.Fprintln(out, "  revert apply --path DIR --commit HASH [--yes]  确认后撤销提交")
	fmt.Fprintln(out, "  revert status|continue|abort --path DIR  查看、继续或放弃未完成的撤销")
	fmt.Fprintln(out, "  recover list --path DIR  列出可找回的不可达提交")
	fmt.Fprintln(out, "  recover preview --path DIR --commit HASH  预览提交及文件差异")
	fmt.Fprintln(out, "  recover create --path DIR --commit HASH --branch NAME [--yes]  确认后创建找回分支")
	fmt.Fprintln(out, "  commit-locations --repo DIR --commit HASH [--json]  只读查询本地分支、已缓存远端分支和标签")
	fmt.Fprintln(out, "  branch-cleanup list --repo DIR --target main [--protect NAME,...]  检查已合并分支")
	fmt.Fprintln(out, "  branch-cleanup preview --repo DIR --target main (--branch NAME | --all)  只读预览清理资格")
	fmt.Fprintln(out, "  branch-status --repo DIR --target main [--json]  只读查看分支领先/落后、改动数和最近提交")
	fmt.Fprintln(out, "  branch-commit-range --repo DIR --base main --target feature [--json]  查看目标分支独有及基准分支独有提交")
	fmt.Fprintln(out, "  branch-review --repo DIR --base REF [--scope committed|uncommitted] [--json]  基准支持本地分支或远程跟踪引用；不 fetch、不切换分支、不修改仓库，远端状态未知")
	fmt.Fprintln(out, "  branch-cleanup delete --repo DIR --target main --branch NAME [--branch NAME]  确认后删除分支")
	fmt.Fprintln(out, "  branch-cleanup delete --repo DIR --target main --all [--yes]  确认后清理所有安全候选分支")
	fmt.Fprintln(out, "  patch-equivalence --repo DIR --source BRANCH --target BRANCH  只读比较源分支到目标分支的补丁等价性")
	fmt.Fprintln(out, "  merge-preview --repo DIR --source BRANCH --target BRANCH  预览源分支合入目标分支的文件变化与冲突")
	fmt.Fprintln(out, "  branch-diff --root DIR --base BRANCH --target BRANCH [--file PATH] [--format markdown] [--output FILE] [--report FILE] [--patch FILE]  按共同基点比较分支；不应用补丁")
	fmt.Fprintln(out, "  branch-diff --root DIR --base-ref REF --target-ref REF [--format markdown] [--output FILE] [--report FILE] [--patch FILE]  精确比较两个提交端点")
	fmt.Fprintln(out, "  file-history --repo DIR --file PATH [--commit HASH] [--json] [--out DEST]  默认列出文件提交历史；指定 --commit 查看差异或用 --out 另存该提交中的原始文件，不覆盖已有文件")
}

type fileHistoryCommitDiff struct {
	Commit string       `json:"commit"`
	Diff   gitrepo.Diff `json:"diff"`
}

func fileHistory(args []string) error {
	flags := flag.NewFlagSet("file-history", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", ".", "Git 仓库或工作区路径")
	filePath := flags.String("file", "", "仓库内文件路径")
	commitHash := flags.String("commit", "", "查看指定提交对文件的差异")
	jsonOutput := flags.Bool("json", false, "以 JSON 输出")
	outPath := flags.String("out", "", "将指定提交中的原始文件另存为新文件，不覆盖已有文件")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock file-history --repo DIR --file PATH [--commit HASH] [--json] [--out DEST]")
		fmt.Fprintln(flags.Output(), "默认列出文件提交历史，指定 --commit 查看差异；指定 --out 将该提交中的原始文件另存到新文件。")
		fmt.Fprintln(flags.Output(), "选项：")
		fmt.Fprintln(flags.Output(), "  --repo DIR    Git 仓库或工作区路径（默认当前目录）")
		fmt.Fprintln(flags.Output(), "  --file PATH   仓库内文件路径")
		fmt.Fprintln(flags.Output(), "  --commit HASH 查看该提交对文件的差异")
		fmt.Fprintln(flags.Output(), "  --json        以 JSON 输出")
		fmt.Fprintln(flags.Output(), "  --out DEST    另存指定提交中的原始文件字节；需要 --commit，不覆盖已有文件")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 file-history 选项失败：%w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("file-history 不接受位置参数")
	}
	if strings.TrimSpace(*repoPath) == "" {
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

	repository, err := gitrepo.Open(*repoPath)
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
			fmt.Fprintf(os.Stdout, "已将提交 %s 中的 %s 另存为 %s（%d 字节）。\n", historicalFile.Commit, historicalFile.Path, *outPath, len(historicalFile.Data))
			return nil
		}
		diff, err := repository.CommitFileDiff(repository.Root(), *commitHash, *filePath)
		if err != nil {
			return fmt.Errorf("读取指定提交的文件差异失败：%w", err)
		}
		if *jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(fileHistoryCommitDiff{Commit: *commitHash, Diff: diff})
		}
		fmt.Fprintf(os.Stdout, "提交：%s\n文件：%s\n", *commitHash, diff.Path)
		if diff.Binary {
			fmt.Fprintln(os.Stdout, "该提交中的文件为二进制文件，没有文本差异可显示。")
			return nil
		}
		if diff.Text == "" {
			fmt.Fprintln(os.Stdout, "该提交没有可显示的文件差异。")
			return nil
		}
		_, err = io.WriteString(os.Stdout, diff.Text)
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
		return json.NewEncoder(os.Stdout).Encode(entries)
	}
	if len(entries) == 0 {
		fmt.Fprintln(os.Stdout, "没有找到该文件的提交历史。")
		return nil
	}
	fmt.Fprintf(os.Stdout, "文件：%s\n提交历史：%d 条\n", *filePath, len(entries))
	for _, entry := range entries {
		fmt.Fprintf(os.Stdout, "  %s  %s  %s  [%s]  %s\n", entry.Hash, entry.Date, entry.Author, branchDiffFileStatusLabel(entry.Status), entry.Subject)
		if entry.PreviousPath != "" && entry.PreviousPath != entry.Path {
			fmt.Fprintf(os.Stdout, "    先前路径：%s\n", entry.PreviousPath)
		}
	}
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

func branchDiff(args []string) error {
	flags := flag.NewFlagSet("branch-diff", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	rootPath := flags.String("root", ".", "Git 仓库或工作区路径")
	flags.StringVar(rootPath, "repo", ".", "Git 仓库或工作区路径（--root 的兼容别名）")
	baseBranch := flags.String("base", "", "基准分支名称")
	targetBranch := flags.String("target", "", "目标分支名称")
	flags.StringVar(targetBranch, "compare", "", "目标分支名称（--target 的兼容别名）")
	baseRef := flags.String("base-ref", "", "精确比较的基准提交端点（分支、标签或 commit-ish）")
	targetRef := flags.String("target-ref", "", "精确比较的目标提交端点（分支、标签或 commit-ish）")
	var filePaths stringList
	flags.Var(&filePaths, "file", "显示指定差异文件的补丁，可重复指定")
	typeFilter := flags.String("type", "", "文件类型筛选：code（代码）、config（配置）、docs（文档）、other（其他）；省略或 all 显示全部")
	var filePathFilters, extensionFilters branchDiffValues
	flags.Var(&filePathFilters, "file-path", "按文件路径子串筛选，可重复指定")
	flags.Var(&extensionFilters, "extension", "按文件扩展名筛选，可重复指定，可带或不带点")
	reportPath := flags.String("report", "", "将 Markdown 差异报告导出到指定文件")
	patchPath := flags.String("patch", "", "将完整补丁导出到指定文件")
	format := flags.String("format", "", "输出格式（支持 markdown；默认显示终端摘要）")
	outputPath := flags.String("output", "", "Markdown 输出文件；省略时 --format markdown 输出到终端")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock branch-diff [--root DIR|--repo DIR] (--base BRANCH [--target BRANCH|--compare BRANCH] | --base-ref REF --target-ref REF) [--type TYPE] [--file-path TEXT] [--extension EXT] [--file PATH] [--format markdown] [--output FILE] [--report FILE] [--patch FILE]")
		fmt.Fprintln(flags.Output(), "默认比较分支相对共同基点的独有提交与文件差异；使用成对的 --base-ref 和 --target-ref 精确比较两个提交快照。默认显示摘要，不会切换分支或应用补丁。")
		fmt.Fprintln(flags.Output(), "--type、--file-path 与 --extension 组合筛选文件；每类多次指定时匹配任一值，不同类别之间同时匹配。")
		fmt.Fprintln(flags.Output(), "选项：")
		fmt.Fprintln(flags.Output(), "  --root DIR       Git 仓库或工作区路径（默认当前目录）")
		fmt.Fprintln(flags.Output(), "  --repo DIR       Git 仓库或工作区路径（--root 的兼容别名）")
		fmt.Fprintln(flags.Output(), "  --base BRANCH    基准分支名称")
		fmt.Fprintln(flags.Output(), "  --target BRANCH  目标分支名称")
		fmt.Fprintln(flags.Output(), "  --compare BRANCH 目标分支名称（--target 的兼容别名）")
		fmt.Fprintln(flags.Output(), "  --base-ref REF   精确比较的基准提交端点（分支、标签、SHA 或 commit-ish）")
		fmt.Fprintln(flags.Output(), "  --target-ref REF 精确比较的目标提交端点（分支、标签、SHA 或 commit-ish）")
		fmt.Fprintln(flags.Output(), "  两种参数模式互斥；--base-ref 与 --target-ref 必须同时提供。")
		fmt.Fprintln(flags.Output(), "  --type TYPE      文件类型筛选：code、config、docs、other；省略或 all 显示全部")
		fmt.Fprintln(flags.Output(), "  --file-path TEXT 按文件路径子串筛选，可重复指定")
		fmt.Fprintln(flags.Output(), "  --extension EXT  按文件扩展名筛选，可重复指定，可带或不带点")
		fmt.Fprintln(flags.Output(), "  --file PATH      显示指定差异文件的补丁，可重复指定")
		fmt.Fprintln(flags.Output(), "  --format FORMAT  输出格式（支持 markdown；默认显示终端摘要）")
		fmt.Fprintln(flags.Output(), "  --output FILE    Markdown 输出文件；省略时 --format markdown 输出到终端")
		fmt.Fprintln(flags.Output(), "  --report FILE    将 Markdown 差异报告导出到文件")
		fmt.Fprintln(flags.Output(), "  --patch FILE     将完整补丁导出到文件，不在终端输出大段补丁")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 branch-diff 选项失败：%w", err)
	}
	if flags.NArg() != 0 {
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
	patchExportPath := strings.TrimSpace(*patchPath)
	if markdownPath != "" && patchExportPath != "" && filepath.Clean(markdownPath) == filepath.Clean(patchExportPath) {
		return errors.New("Markdown 报告与补丁不能导出到同一路径")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	var baseFlagSet, targetFlagSet, compareFlagSet, baseRefFlagSet, targetRefFlagSet bool
	flags.Visit(func(current *flag.Flag) {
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
	if len(filePaths) > 0 {
		changedFiles := make(map[string]struct{}, len(result.Files))
		for _, file := range result.Files {
			changedFiles[file.Path] = struct{}{}
		}
		for _, path := range filePaths {
			if _, ok := changedFiles[path]; !ok {
				return fmt.Errorf("文件 %q 不属于此次分支差异", path)
			}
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

	if !markdownOutput {
		if result.ComparisonMode == branch_diff.ComparisonModeExactEndpoints {
			fmt.Printf("精确端点比较：%s\n", result.ComparisonRange)
			fmt.Println("精确端点比较暂不支持 GitHub Compare 链接。")
		} else {
			fmt.Printf("比较范围：%s\n", result.ComparisonRange)
			compareURL, compareErr := compare_link.CompareURL(*rootPath, result.Base, result.Target)
			if compareErr != nil {
				fmt.Println(compareErr)
			} else {
				fmt.Printf("GitHub Compare 链接：%s\n", compareURL)
			}
			fmt.Printf("合并基点：%s\n", result.MergeBase)
			fmt.Printf("提交数：%d\n", result.Commits)
			fmt.Printf("基准侧独有提交：%d，目标侧独有提交：%d\n", len(result.BaseCommits), len(result.TargetCommits))
			fmt.Println("提交清单（相对合并基点）：")
			branchDiffPrintCommits("基准侧", result.BaseCommits)
			branchDiffPrintCommits("目标侧", result.TargetCommits)
		}
		fmt.Printf("文件变化：%d 个，+%d / -%d\n", result.TotalFiles, result.Insertions, result.Deletions)
		if len(filePathFilters) > 0 || len(extensionFilters) > 0 || fileType != "" {
			fmt.Printf("筛选结果：%d/%d 个文件\n", len(filteredResult.Files), result.TotalFiles)
			fmt.Printf("筛选后变化：%d 个，+%d / -%d\n", len(filteredResult.Files), filteredResult.Insertions, filteredResult.Deletions)
		}
		if result.Empty {
			fmt.Println("两个分支之间没有差异。")
		}
		if len(result.Files) == 0 {
			fmt.Println("文件清单：无文件变化。")
		} else if len(filteredResult.Files) == 0 {
			fmt.Println("文件清单：无匹配文件。")
		} else {
			fmt.Println("文件清单：")
			for _, file := range filteredResult.Files {
				fmt.Printf("  [%s] %s（+%d / -%d）\n", branchDiffFileStatusLabel(file.Status), file.Path, file.Additions, file.Deletions)
				if file.ViewURL != "" {
					fmt.Printf("    GitHub 文件链接：%s\n", file.ViewURL)
				} else if file.ViewError != "" {
					fmt.Printf("    %s\n", file.ViewError)
				}
				if file.ViewCommand != "" {
					fmt.Printf("    可复制命令：%s\n", file.ViewCommand)
				}
			}
		}
		if result.ComparisonMode == branch_diff.ComparisonModeExactEndpoints {
			fmt.Println("合并预览：未执行（精确端点比较不执行合并预览）。")
		} else if result.Conflicted {
			fmt.Println("冲突状态：存在冲突。")
			if len(result.ConflictFiles) == 0 {
				fmt.Println("冲突文件：未提供文件清单。")
			} else {
				fmt.Println("冲突文件：")
				for _, file := range result.ConflictFiles {
					fmt.Printf("  %s\n", file)
				}
			}
		} else {
			fmt.Println("冲突状态：无冲突。")
		}
		for _, path := range filePaths {
			patch, err := branchDiffFilePatch(*rootPath, result, path)
			if err != nil {
				return fmt.Errorf("读取文件 %q 的补丁失败：%w", path, err)
			}
			fmt.Printf("文件补丁：%s\n", path)
			if patch == "" {
				fmt.Println("无补丁内容。")
				continue
			}
			fmt.Print(patch)
			if !strings.HasSuffix(patch, "\n") {
				fmt.Println()
			}
		}
	}

	if patchExportPath != "" {
		if err := writeBranchDiffExport(patchExportPath, result.Patch); err != nil {
			return fmt.Errorf("导出补丁失败：%w", err)
		}
		if markdownOutput && markdownPath == "" {
			fmt.Fprintf(os.Stderr, "补丁已导出：%s\n", patchExportPath)
		} else {
			fmt.Printf("补丁已导出：%s\n", patchExportPath)
		}
	} else if !markdownOutput {
		fmt.Println("未导出完整补丁；如需导出，请使用 --patch FILE。")
	}
	if markdownOutput && markdownPath == "" {
		if _, err := io.WriteString(os.Stdout, branch_diff.MarkdownWithSummary(filteredResult, result)); err != nil {
			return err
		}
	} else if markdownPath != "" {
		if err := writeBranchDiffExport(markdownPath, branch_diff.MarkdownWithSummary(filteredResult, result)); err != nil {
			return fmt.Errorf("导出 Markdown 报告失败：%w", err)
		}
		fmt.Printf("Markdown 报告已导出：%s\n", markdownPath)
	}
	return nil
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

type branchDiffValues []string

func (values *branchDiffValues) String() string {
	return strings.Join(*values, ",")
}

func (values *branchDiffValues) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("筛选值不能为空")
	}
	*values = append(*values, value)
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

func branchDiffPrintCommits(label string, commits []branch_diff.Commit) {
	fmt.Printf("  %s：\n", label)
	if len(commits) == 0 {
		fmt.Println("    无提交。")
		return
	}
	for _, commit := range commits {
		fmt.Printf("    %s  %s\n", commit.Hash, commit.Subject)
	}
}

func branchDiffFilePatch(repoPath string, result branch_diff.Result, path string) (string, error) {
	return result.FilePatch(repoPath, path)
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

func commitLocations(args []string) error {
	flags := flag.NewFlagSet("commit-locations", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", ".", "Git 仓库或工作树目录，默认当前目录")
	commit := flags.String("commit", "", "提交的完整哈希或可唯一识别的缩写")
	jsonOutput := flags.Bool("json", false, "以 JSON 输出查询结果")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock commit-locations [--repo DIR] --commit HASH [--json]")
		fmt.Fprintln(flags.Output(), "便捷用法：branchdock commit-locations [--repo DIR] [--json] HASH")
		fmt.Fprintln(flags.Output(), "按 Git 祖先关系查询包含该提交的本地分支、已缓存远端分支和标签；本地分支展示关联工作树目录。")
		fmt.Fprintln(flags.Output(), "仅查询本地缓存，不联网、不切换分支、不修改仓库；cherry-pick 的等价补丁不代表包含原提交。")
		fmt.Fprintln(flags.Output(), "选项：")
		fmt.Fprintln(flags.Output(), "  --repo DIR     Git 仓库或工作树目录（默认当前目录 .）")
		fmt.Fprintln(flags.Output(), "  --commit HASH  提交的完整哈希或可唯一识别的缩写")
		fmt.Fprintln(flags.Output(), "  --json         以 JSON 输出提交、本地分支、已缓存远端分支和标签")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 commit-locations 选项失败：%w", err)
	}
	if flags.NArg() > 1 {
		return errors.New("commit-locations 只接受一个位置提交编号")
	}
	if flags.NArg() == 1 {
		if *commit != "" {
			return errors.New("请勿同时使用 --commit 和位置提交编号")
		}
		*commit = flags.Arg(0)
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*commit) == "" {
		return errors.New("请通过 --commit 指定提交编号，或提供一个位置提交编号")
	}
	result, err := commit_locations.Find(*repoPath, *commit)
	if err != nil {
		return fmt.Errorf("查询提交位置失败：%w", err)
	}
	if *jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	fmt.Printf("提交：%s\n", result.Commit)
	fmt.Println("按 Git 祖先关系查询；cherry-pick 的等价补丁不代表包含原提交。")
	fmt.Println("远端分支仅查询本地缓存，不联网、不切换分支、不修改仓库。")
	fmt.Println("本地分支：")
	if len(result.LocalBranches) == 0 {
		fmt.Println("  无匹配")
	}
	for _, branch := range result.LocalBranches {
		fmt.Printf("  %s\n", branch.Name)
		for _, worktreePath := range branch.WorktreePaths {
			fmt.Printf("    工作树目录：%s\n", worktreePath)
		}
	}
	fmt.Println("已缓存远端分支：")
	if len(result.RemoteBranches) == 0 {
		fmt.Println("  无匹配")
	}
	for _, branch := range result.RemoteBranches {
		fmt.Printf("  %s\n", branch.Name)
	}
	fmt.Println("标签：")
	if len(result.Tags) == 0 {
		fmt.Println("  无匹配")
	}
	for _, tag := range result.Tags {
		fmt.Printf("  %s\n", tag)
	}
	if len(result.LocalBranches) == 0 && len(result.RemoteBranches) == 0 && len(result.Tags) == 0 {
		fmt.Println("没有找到包含该提交的本地分支、已缓存远端分支或标签。")
	}
	return nil
}

func mergePreview(args []string) error {
	flags := flag.NewFlagSet("merge-preview", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", "", "Git 仓库路径")
	sourceBranch := flags.String("source", "", "来源分支名称")
	targetBranch := flags.String("target", "", "目标分支名称")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock merge-preview --repo DIR --source BRANCH --target BRANCH")
		fmt.Fprintln(flags.Output(), "生成来源分支合入目标分支后的文件变化和冲突预览，不执行合并或切换分支；Git 可能写入计算用对象，但不会改动引用、索引或工作区。")
		fmt.Fprintln(flags.Output(), "选项：")
		fmt.Fprintln(flags.Output(), "  --repo DIR       Git 仓库路径")
		fmt.Fprintln(flags.Output(), "  --source BRANCH  来源分支名称")
		fmt.Fprintln(flags.Output(), "  --target BRANCH  目标分支名称")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("merge-preview 不接受位置参数")
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("请通过 --repo 指定 Git 仓库路径")
	}
	if strings.TrimSpace(*sourceBranch) == "" {
		return errors.New("请通过 --source 指定来源分支")
	}
	if strings.TrimSpace(*targetBranch) == "" {
		return errors.New("请通过 --target 指定目标分支")
	}

	result, err := merge_preview.Preview(*repoPath, *sourceBranch, *targetBranch)
	if err != nil {
		return redactMergePreviewError(err, *repoPath)
	}

	repoAbsolutePath, _ := filepath.Abs(*repoPath)
	fmt.Printf("预览方向：来源分支 %s → 目标分支 %s\n", result.SourceBranch, result.TargetBranch)
	fmt.Printf("来源提交：%s\n", result.SourceOID)
	fmt.Printf("目标提交：%s\n", result.TargetOID)
	fmt.Printf("预览状态：%s\n", mergePreviewStatusLabel(result.Status))
	if len(result.Files) == 0 {
		fmt.Println("文件清单：无文件变化。")
	} else {
		fmt.Println("文件清单：")
		for _, file := range result.Files {
			fmt.Printf("  [%s] %s\n", mergePreviewFileStatusLabel(file.Status), mergePreviewPathForDisplay(file.Path, repoAbsolutePath))
		}
	}
	if len(result.Conflicts) == 0 {
		fmt.Println("冲突路径：无")
	} else {
		fmt.Println("冲突路径：")
		for _, conflict := range result.Conflicts {
			fmt.Printf("  %s\n", mergePreviewPathForDisplay(conflict.Path, repoAbsolutePath))
		}
	}
	return nil
}

func mergePreviewStatusLabel(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "clean", "mergeable", "ready", "success":
		return "可合并，无冲突"
	case "conflict", "conflicted", "has-conflicts", "has_conflicts", "conflicts":
		return "存在冲突"
	case "up-to-date", "up_to_date", "uptodate":
		return "目标分支已包含来源分支"
	default:
		if strings.TrimSpace(status) == "" {
			return "未提供状态"
		}
		return status
	}
}

func mergePreviewFileStatusLabel(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "a", "add", "added", "新增":
		return "新增"
	case "m", "modify", "modified", "修改":
		return "修改"
	case "d", "delete", "deleted", "删除":
		return "删除"
	case "r", "rename", "renamed", "重命名":
		return "重命名"
	case "c", "copy", "copied", "复制":
		return "复制"
	case "u", "conflict", "conflicted", "unmerged", "冲突":
		return "冲突"
	default:
		if strings.TrimSpace(status) == "" {
			return "状态未知"
		}
		return status
	}
}

func mergePreviewPathForDisplay(filePath, repoAbsolutePath string) string {
	if !filepath.IsAbs(filePath) {
		return filepath.Clean(filePath)
	}
	if repoAbsolutePath != "" {
		relativePath, err := filepath.Rel(repoAbsolutePath, filePath)
		if err == nil && relativePath != ".." && !strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) {
			return relativePath
		}
	}
	return filepath.Base(filePath)
}

func redactMergePreviewError(err error, repoPath string) error {
	repoAbsolutePath, absErr := filepath.Abs(repoPath)
	if absErr != nil || repoAbsolutePath == "" {
		return err
	}
	message := strings.ReplaceAll(err.Error(), repoAbsolutePath, "仓库目录")
	if resolvedPath, resolveErr := filepath.EvalSymlinks(repoAbsolutePath); resolveErr == nil && resolvedPath != repoAbsolutePath {
		message = strings.ReplaceAll(message, resolvedPath, "仓库目录")
	}
	return errors.New(message)
}

func patchEquivalence(args []string) error {
	flags := flag.NewFlagSet("patch-equivalence", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", "", "Git 仓库路径")
	sourceBranch := flags.String("source", "", "源分支名称")
	targetBranch := flags.String("target", "", "目标分支名称")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock patch-equivalence --repo DIR --source BRANCH --target BRANCH")
		fmt.Fprintln(flags.Output(), "只读比较源分支提交在目标分支中的补丁分类，不会修改仓库。")
		fmt.Fprintln(flags.Output(), "选项：")
		fmt.Fprintln(flags.Output(), "  --repo DIR       Git 仓库路径")
		fmt.Fprintln(flags.Output(), "  --source BRANCH  源分支名称")
		fmt.Fprintln(flags.Output(), "  --target BRANCH  目标分支名称")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("patch-equivalence 不接受位置参数")
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("请通过 --repo 指定 Git 仓库路径")
	}
	if strings.TrimSpace(*sourceBranch) == "" {
		return errors.New("请通过 --source 指定源分支")
	}
	if strings.TrimSpace(*targetBranch) == "" {
		return errors.New("请通过 --target 指定目标分支")
	}

	result, err := patch_equivalence.Compare(*repoPath, *sourceBranch, *targetBranch)
	if err != nil {
		return err
	}
	fmt.Printf("比较方向：源分支 %s → 目标分支 %s\n", result.SourceBranch, result.TargetBranch)
	if len(result.Commits) == 0 {
		fmt.Println("没有需要分类的源分支提交。")
		return nil
	}
	fmt.Printf("分类统计：待应用 %d，已有等价补丁 %d，不确定 %d\n", result.PendingCount, result.EquivalentCount, result.UncertainCount)
	fmt.Println("提交分类：")
	for _, commit := range result.Commits {
		fmt.Printf("[%s] %s %s\n", commit.Status, commit.Hash, commit.Subject)
		if commit.Reason != "" {
			fmt.Printf("  原因：%s\n", commit.Reason)
		}
	}
	return nil
}

func branchRename(args []string) error {
	flags := flag.NewFlagSet("branch-rename", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	worktreePath := flags.String("path", "", "要重命名分支的 Git 工作区根目录")
	newBranch := flags.String("branch", "", "新的本地分支名称")
	yes := flags.Bool("yes", false, "确认并执行重命名")
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "用法：branchdock branch-rename --path DIR --branch NAME [--yes]\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("branch-rename 不接受位置参数")
	}
	if strings.TrimSpace(*worktreePath) == "" {
		return errors.New("请通过 --path 指定工作区根目录")
	}
	if strings.TrimSpace(*newBranch) == "" {
		return errors.New("请通过 --branch 指定新的分支名称")
	}

	selectedPath, oldBranch, err := inspectBranchRenameTarget(*worktreePath, *newBranch)
	if err != nil {
		return err
	}
	fmt.Printf("准备重命名工作区当前分支：\n工作区：%s\n旧分支：%s\n新分支：%s\n影响：当前工作区将继续检出新名称；提交和文件不会更改，远端分支不会重命名。\n", selectedPath, oldBranch, *newBranch)
	if !*yes {
		confirmed, err := confirmBranchRename(os.Stdin, os.Stderr)
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Println("已取消。")
			return nil
		}
	}

	result, err := branch_rename.Rename(selectedPath, *newBranch)
	if err != nil {
		return err
	}
	fmt.Printf("已将本地分支 %s 重命名为 %s。\n", result.OldBranch, result.NewBranch)
	return nil
}

func inspectBranchRenameTarget(worktreePath, newBranch string) (string, string, error) {
	absolutePath, err := filepath.Abs(worktreePath)
	if err != nil {
		return "", "", fmt.Errorf("无法解析工作区路径：%w", err)
	}
	selectedPath, err := filepath.EvalSymlinks(absolutePath)
	if err != nil {
		return "", "", fmt.Errorf("无法解析工作区路径：%w", err)
	}
	rootOutput, err := branchRenameGit(selectedPath, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", fmt.Errorf("指定路径不是 Git 工作区：%w", err)
	}
	rootPath, err := filepath.Abs(strings.TrimSpace(rootOutput))
	if err != nil {
		return "", "", fmt.Errorf("无法解析 Git 工作区根目录：%w", err)
	}
	rootPath, err = filepath.EvalSymlinks(rootPath)
	if err != nil {
		return "", "", fmt.Errorf("无法解析 Git 工作区根目录：%w", err)
	}
	if filepath.Clean(selectedPath) != filepath.Clean(rootPath) {
		return "", "", errors.New("请通过 --path 指定 Git 工作区根目录，而不是其子目录")
	}
	oldBranch, err := branchRenameGit(selectedPath, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return "", "", errors.New("无法重命名处于 detached HEAD 状态的工作区")
	}
	oldBranch = strings.TrimSpace(oldBranch)
	if oldBranch == "" {
		return "", "", errors.New("工作区当前未检出本地分支")
	}
	if strings.TrimSpace(newBranch) != newBranch || strings.ContainsAny(newBranch, "\r\n\x00") {
		return "", "", errors.New("新的分支名称无效")
	}
	if oldBranch == newBranch {
		return "", "", errors.New("新的分支名称必须与当前分支不同")
	}
	if _, err := branchRenameGit(selectedPath, "check-ref-format", "refs/heads/"+newBranch); err != nil {
		return "", "", fmt.Errorf("新的分支名称无效：%s", newBranch)
	}
	if exists, err := branchRenameBranchExists(selectedPath, newBranch); err != nil {
		return "", "", fmt.Errorf("检查新分支名称失败：%w", err)
	} else if exists {
		return "", "", fmt.Errorf("本地分支 %q 已存在", newBranch)
	}
	return selectedPath, oldBranch, nil
}

func branchRenameGit(worktreePath string, args ...string) (string, error) {
	commandArgs := append([]string{"-C", worktreePath}, args...)
	output, err := exec.Command("git", commandArgs...).CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("%s", message)
	}
	return string(output), nil
}

func branchRenameBranchExists(worktreePath, branch string) (bool, error) {
	command := exec.Command("git", "-C", worktreePath, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	err := command.Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func confirmBranchRename(input io.Reader, output io.Writer) (bool, error) {
	file, ok := input.(*os.File)
	if !ok {
		return false, errors.New("重命名操作需要交互确认；非交互环境请显式使用 --yes")
	}
	info, err := file.Stat()
	if err != nil {
		return false, fmt.Errorf("无法检查确认输入：%w", err)
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return false, errors.New("重命名操作需要交互确认；非交互环境请显式使用 --yes")
	}
	if _, err := fmt.Fprint(output, "确认重命名以上本地分支？输入 y 继续，其他输入取消："); err != nil {
		return false, err
	}
	answer, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("读取确认输入失败：%w", err)
	}
	return strings.EqualFold(strings.TrimSpace(answer), "y"), nil
}

func branchCleanup(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printBranchCleanupUsage(os.Stdout)
		return nil
	}
	subcommand, options := args[0], args[1:]
	switch subcommand {
	case "list":
		return branchCleanupList(options)
	case "preview":
		return branchCleanupPreview(options)
	case "delete":
		return branchCleanupDelete(options)
	default:
		return fmt.Errorf("未知的 branch-cleanup 子命令：%s（运行 branchdock branch-cleanup --help 查看用法）", subcommand)
	}
}

func branchStatus(args []string) error {
	flags := flag.NewFlagSet("branch-status", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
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
		return json.NewEncoder(os.Stdout).Encode(statuses)
	}
	fmt.Fprintf(os.Stdout, "目标分支：%s\n", *target)
	fmt.Fprintln(os.Stdout, "未检出到工作区的分支改动数显示为 0；这不代表工作区干净。")
	if len(statuses) == 0 {
		fmt.Fprintln(os.Stdout, "仓库中没有本地分支。")
		return nil
	}
	writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "分支\t目标\t领先\t落后\t工作区改动数\t最近提交\t提交说明\t提交时间")
	for _, status := range statuses {
		fmt.Fprintf(writer, "%s\t%s\t%d\t%d\t%d\t%s\t%s\t%s\n",
			status.Branch, status.Target, status.Ahead, status.Behind, status.Changes,
			status.LastCommit, branchCleanupCell(status.LastCommitMessage), status.LastCommitTime)
	}
	return writer.Flush()
}

func branchReview(args []string) error {
	flags := flag.NewFlagSet("branch-review", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", ".", "Git 工作区根目录")
	flags.StringVar(repoPath, "root", ".", "Git 工作区根目录（--repo 的兼容别名）")
	flags.StringVar(repoPath, "path", ".", "Git 工作区根目录（--repo 的兼容别名）")
	base := flags.String("base", "", "基准本地分支或远程跟踪引用（如 origin/main）")
	scope := flags.String("scope", string(branch_review.ScopeCommitted), "比较范围：committed（已提交）或 uncommitted（未提交）")
	var filePathFilters, extensionFilters branchDiffValues
	flags.Var(&filePathFilters, "file-path", "按文件路径子串筛选，可重复指定")
	flags.Var(&extensionFilters, "extension", "按文件扩展名筛选，可重复指定，可带或不带点")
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
	filteredSummary := summary.Filter(branch_review.FileFilter{Paths: filePathFilters, Extensions: extensionFilters})
	if *jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(filteredSummary)
	}

	fmt.Fprintf(os.Stdout, "当前分支：%s\n", summary.Head)
	fmt.Fprintf(os.Stdout, "基准分支：%s\n", summary.Base)
	if summary.Scope == branch_review.ScopeCommitted {
		fmt.Fprintf(os.Stdout, "比较范围：committed（已提交，%s...HEAD）\n", summary.Base)
	} else {
		fmt.Fprintln(os.Stdout, "比较范围：uncommitted（未提交，HEAD 与工作区；含暂存、未暂存及未跟踪文件，不含已提交改动）")
	}
	filesUnavailable := summary.Scope == branch_review.ScopeCommitted && summary.Sync.Status == "uncomparable"
	if filesUnavailable {
		fmt.Fprintln(os.Stdout, "文件变化：未知（所选基准不可比较）")
	} else {
		fmt.Fprintf(os.Stdout, "文件变化：%d 个，+%d / -%d\n", len(filteredSummary.Files), filteredSummary.Additions, filteredSummary.Deletions)
		if len(filePathFilters) > 0 || len(extensionFilters) > 0 {
			fmt.Fprintf(os.Stdout, "筛选结果：%d/%d 个文件，+%d / -%d\n", len(filteredSummary.Files), summary.TotalFiles, filteredSummary.Additions, filteredSummary.Deletions)
		}
	}
	if filesUnavailable {
		fmt.Fprintln(os.Stdout, "文件清单：无法比较，请先处理同步说明中的问题。")
	} else if len(summary.Files) == 0 {
		fmt.Fprintln(os.Stdout, "文件清单：无文件变化。")
	} else if len(filteredSummary.Files) == 0 {
		fmt.Fprintln(os.Stdout, "文件清单：无匹配文件。")
	} else {
		fmt.Fprintln(os.Stdout, "文件清单：")
		fileTypes := map[branch_review.FileType]string{
			branch_review.FileTypeCode:   "代码",
			branch_review.FileTypeConfig: "配置",
			branch_review.FileTypeDocs:   "文档",
			branch_review.FileTypeOther:  "其他",
		}
		for _, file := range filteredSummary.Files {
			fmt.Fprintf(os.Stdout, "  [%s] %s（类型：%s；+%d / -%d）\n", file.Status, file.Path, fileTypes[file.Type], file.Additions, file.Deletions)
			if file.ViewURL != "" {
				fmt.Fprintf(os.Stdout, "    GitHub 文件链接：%s\n", file.ViewURL)
			} else if file.ViewError != "" {
				fmt.Fprintf(os.Stdout, "    %s\n", file.ViewError)
			}
			if file.ViewCommand != "" {
				fmt.Fprintf(os.Stdout, "    可复制命令：%s\n", file.ViewCommand)
			}
		}
	}
	fmt.Fprintf(os.Stdout, "同步比较：%s → %s\n", summary.Sync.Current, summary.Sync.Target)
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
	fmt.Fprintf(os.Stdout, "同步状态：%s（%s）\n", syncLabel, summary.Sync.Status)
	if summary.Sync.Status == "uncomparable" {
		fmt.Fprintln(os.Stdout, "领先/落后：未知（当前与目标不可比较）")
	} else {
		fmt.Fprintf(os.Stdout, "领先/落后：%d / %d 个提交（当前相对目标）\n", summary.Sync.Ahead, summary.Sync.Behind)
	}
	fmt.Fprintf(os.Stdout, "同步说明：%s\n", summary.Sync.Message)
	fmt.Fprintln(os.Stdout, "同步依据：仅基于本地 Git；未执行 fetch，远端状态未知。")
	fmt.Fprintln(os.Stdout, "只读审阅：不 fetch、不切换分支、不修改仓库。")
	fmt.Fprintln(os.Stdout, "以下命令分别供手动复制，本次均未执行；fetch、merge 等操作可能修改仓库，请先核对说明。")
	for _, command := range summary.Sync.Commands {
		fmt.Fprintf(os.Stdout, "可复制命令（%s）：%s\n", command.Label, command.Command)
	}
	fmt.Fprintf(os.Stdout, "可复制命令：branchdock branch-review --repo %s --base %s --scope %s\n", shellQuote(*repoPath), shellQuote(summary.Base), summary.Scope)
	return nil
}

func branchCommitRange(args []string) error {
	flags := flag.NewFlagSet("branch-commit-range", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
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
		return json.NewEncoder(os.Stdout).Encode(comparison)
	}

	fmt.Fprintf(os.Stdout, "比较分支：%s...%s\n", comparison.Base, comparison.Target)
	fmt.Fprintf(os.Stdout, "目标分支领先基准分支：%d 个提交\n", comparison.Ahead)
	fmt.Fprintf(os.Stdout, "目标分支落后基准分支：%d 个提交\n", comparison.Behind)
	printBranchCommitRangeList(os.Stdout, "领先提交清单（目标分支独有）：", comparison.AheadCommits)
	printBranchCommitRangeList(os.Stdout, "落后提交清单（基准分支独有）：", comparison.BehindCommits)
	printBranchCommitRangeFiles(os.Stdout, comparison)
	fmt.Fprintln(os.Stdout, "只读查询：不执行合并、切换分支或改写提交。")
	return nil
}

func unmergedWorktreeCommits(args []string) error {
	flags := flag.NewFlagSet("unmerged-worktree-commits", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", "", "Git 仓库或工作区路径")
	base := flags.String("base", "", "比较基准的本地分支名称")
	jsonOutput := flags.Bool("json", false, "以 JSON 输出完整工作区比较结果")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock unmerged-worktree-commits --repo DIR --base BRANCH [--json]")
		fmt.Fprintln(flags.Output(), "只读查看各工作区相对本地基准分支的未合入提交与未提交文件；不会 fetch、切换分支或修改仓库。")
		flags.PrintDefaults()
	}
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
		return errors.New("请通过 --repo 指定 Git 仓库目录")
	}
	if strings.TrimSpace(*base) == "" {
		return errors.New("请通过 --base 指定基准本地分支")
	}

	repository, err := gitrepo.Open(*repoPath)
	if err != nil {
		return fmt.Errorf("打开 Git 仓库失败：%w", err)
	}
	worktrees, err := repository.ListWorktreesAgainstBase(*base)
	if err != nil {
		return fmt.Errorf("查询工作区未合入提交失败：%w", err)
	}
	if *jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(worktrees)
	}

	fmt.Fprintf(os.Stdout, "基准分支：%s\n", *base)
	for index, worktree := range worktrees {
		if index > 0 {
			fmt.Fprintln(os.Stdout)
		}
		branch := worktree.Branch
		if worktree.Detached || branch == "" {
			branch = "分离头指针"
		}
		kind := "关联工作区"
		if worktree.IsMain {
			kind = "主工作区"
		}
		fmt.Fprintf(os.Stdout, "%s：%s\n", kind, branchCleanupCell(worktree.Path))
		fmt.Fprintf(os.Stdout, "  分支：%s\n", branchCleanupCell(branch))
		fmt.Fprintf(os.Stdout, "  领先/落后：%d/%d 个提交\n", worktree.Ahead, worktree.Behind)
		fmt.Fprintln(os.Stdout, "  未合入提交：")
		if len(worktree.AheadCommits) == 0 {
			fmt.Fprintln(os.Stdout, "    （无）")
		} else {
			for _, commit := range worktree.AheadCommits {
				fmt.Fprintf(os.Stdout, "    %s  %s\n", branchCleanupCell(commit.Hash), branchCleanupCell(commit.Subject))
			}
		}
		fmt.Fprintln(os.Stdout, "  未提交文件：")
		if len(worktree.UncommittedFiles) == 0 {
			fmt.Fprintln(os.Stdout, "    （无）")
		} else {
			for _, file := range worktree.UncommittedFiles {
				fmt.Fprintf(os.Stdout, "    [%s] %s\n", branchCleanupCell(file.Status), branchCleanupCell(file.Path))
			}
		}
	}
	fmt.Fprintln(os.Stdout, "只读查询：不会 fetch、切换分支或修改仓库。")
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

func newBranchCleanupFlagSet(subcommand string) (*flag.FlagSet, *string, *string, *branchCleanupProtectFlags) {
	flags := flag.NewFlagSet("branch-cleanup "+subcommand, flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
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

func branchCleanupList(args []string) error {
	flags, repoPath, target, protected := newBranchCleanupFlagSet("list")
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
	fmt.Printf("目标分支：%s\n", *target)
	if len(branches) == 0 {
		fmt.Println("仓库中没有本地分支。")
		return nil
	}
	writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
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
			branchCleanupFlag(branch.Protected), branchCleanupFlag(branch.CheckedOut), branchCleanupFlag(branch.WorkingTreeDirty),
			branchCleanupCell(hash), branchCleanupCell(branch.LastMessage), branchCleanupCell(branch.CommitTime), unpushed, branchCleanupCell(eligibility))
	}
	return writer.Flush()
}

func branchCleanupPreview(args []string) error {
	flags, repoPath, target, protected := newBranchCleanupFlagSet("preview")
	var requested branchCleanupBranchFlags
	flags.Var(&requested, "branch", "要删除的本地分支，可重复指定")
	all := flags.Bool("all", false, "选择所有本地分支")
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
	if *all == (len(requested) > 0) {
		return errors.New("请在 --all 和一个或多个 --branch 之间选择其一")
	}
	options := branchCleanupOptions(*protected)
	branches, err := merged_branch_cleanup.List(*repoPath, *target, options)
	if err != nil {
		return err
	}
	selected := branchCleanupSelectedNames(branches, requested, *all)
	if len(selected) == 0 {
		fmt.Println("没有可选择的本地分支。")
		return nil
	}
	if err := writeBranchCleanupSelection(os.Stdout, *target, selected, branches); err != nil {
		return err
	}
	fmt.Println("只读预览：未修改任何分支。")
	return nil
}

func branchCleanupDelete(args []string) error {
	return branchCleanupDeleteWithConfirmationInput(args, os.Stdout, os.Stderr, func() (*bufio.Reader, error) {
		return branchCleanupConfirmationReader(os.Stdin)
	})
}

func branchCleanupDeleteWithConfirmationInput(args []string, stdout, stderr io.Writer, getConfirmationInput func() (*bufio.Reader, error)) error {
	flags, repoPath, target, protected := newBranchCleanupFlagSet("delete")
	var requested branchCleanupBranchFlags
	flags.Var(&requested, "branch", "选择的本地分支，可重复指定")
	all := flags.Bool("all", false, "选择所有本地分支")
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
	if *all == (len(requested) > 0) {
		return errors.New("请在 --all 和一个或多个 --branch 之间选择其一")
	}
	options := branchCleanupOptions(*protected)
	branches, err := merged_branch_cleanup.List(*repoPath, *target, options)
	if err != nil {
		return err
	}
	selected := branchCleanupSelectedNames(branches, requested, *all)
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
		fmt.Fprintln(os.Stdout, "提示：可使用 branchdock pick preview --path DIR --branch NAME --commit HASH 查看指定提交的元信息、变更文件和统一 diff。")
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
	case "preview":
		if strings.TrimSpace(*branch) == "" || strings.TrimSpace(*commit) == "" {
			return errors.New("请通过 --branch 和 --commit 指定来源分支及提交")
		}
		return printPickPreview(*path, *branch, *commit)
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

func revertCommitCommand(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printRevertCommitUsage(stdout)
		return nil
	}
	subcommand, options := args[0], args[1:]
	switch subcommand {
	case "preview":
		return revertCommitPreview(options, stdout, stderr)
	case "apply":
		return revertCommitApply(options, stdout, stderr)
	case "status":
		return runRevertCommitStatusLike("status", options, stdout, stderr, revert_commit.Status)
	case "continue":
		return runRevertCommitStatusLike("continue", options, stdout, stderr, revert_commit.Continue)
	case "abort":
		return runRevertCommitStatusLike("abort", options, stdout, stderr, revert_commit.Abort)
	default:
		return fmt.Errorf("未知的 revert 子命令：%s（运行 branchdock revert --help 查看用法）", subcommand)
	}
}

func printRevertCommitUsage(out io.Writer) {
	fmt.Fprintln(out, "用法：branchdock revert <preview|apply|status|continue|abort> [选项]")
	fmt.Fprintln(out, "  preview  只读预览提交撤销补丁")
	fmt.Fprintln(out, "  apply    撤销指定提交；需交互确认或添加 --yes")
	fmt.Fprintln(out, "  status   查看当前工作区未完成的 Git 操作")
	fmt.Fprintln(out, "  continue 解决冲突并暂存后，继续完成撤销")
	fmt.Fprintln(out, "  abort    放弃当前未完成的撤销")
	fmt.Fprintln(out, "选项：--path 路径（默认当前目录；--root 为兼容别名）；preview/apply 另需 --commit HASH；apply 可用 --yes 跳过交互确认")
	fmt.Fprintln(out, "示例：branchdock revert preview --path . --commit abc1234")
}

func revertCommitFlags(subcommand string, args []string, stderr io.Writer, needsCommit, needsConfirmation bool) (*string, *string, *bool, error) {
	flags := flag.NewFlagSet("revert "+subcommand, flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("path", ".", "Git 仓库或工作区路径")
	flags.StringVar(path, "root", ".", "Git 仓库或工作区路径（--path 的兼容别名）")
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
			return nil, nil, nil, flag.ErrHelp
		}
		return nil, nil, nil, err
	}
	if flags.NArg() != 0 {
		return nil, nil, nil, fmt.Errorf("revert %s 不接受位置参数", subcommand)
	}
	if strings.TrimSpace(*path) == "" {
		return nil, nil, nil, errors.New("Git 仓库目录不能为空")
	}
	if needsCommit && strings.TrimSpace(*commitHash) == "" {
		return nil, nil, nil, errors.New("请通过 --commit 指定要撤销的提交")
	}
	return path, commitHash, confirmed, nil
}

func revertCommitPreview(args []string, stdout, stderr io.Writer) error {
	path, commitHash, _, err := revertCommitFlags("preview", args, stderr, true, false)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	commit, err := revert_commit.Preview(*path, *commitHash)
	if err != nil {
		return err
	}
	return writeRevertCommitPreview(stdout, commit)
}

func revertCommitApply(args []string, stdout, stderr io.Writer) error {
	return revertCommitApplyWithInput(args, stdout, stderr, os.Stdin)
}

func revertCommitApplyWithInput(args []string, stdout, stderr io.Writer, input io.Reader) error {
	path, commitHash, confirmed, err := revertCommitFlags("apply", args, stderr, true, true)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	commit, err := revert_commit.Preview(*path, *commitHash)
	if err != nil {
		return err
	}
	if err := writeRevertCommitPreview(stdout, commit); err != nil {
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
	result, err := revert_commit.Apply(*path, *commitHash)
	if err != nil {
		return err
	}
	if err := writeRevertCommitResult(stdout, result); err != nil {
		return err
	}
	if result.Pending {
		return errors.New(result.Message)
	}
	return nil
}

func runRevertCommitStatusLike(subcommand string, args []string, stdout, stderr io.Writer, operation func(string) (revert_commit.Result, error)) error {
	path, _, _, err := revertCommitFlags(subcommand, args, stderr, false, false)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	result, err := operation(*path)
	if err != nil {
		return err
	}
	return writeRevertCommitResult(stdout, result)
}

func writeRevertCommitPreview(out io.Writer, commit revert_commit.Commit) error {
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

func writeRevertCommitResult(out io.Writer, result revert_commit.Result) error {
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

func printPickPreview(worktreePath, branch, hash string) error {
	if strings.TrimSpace(worktreePath) == "" {
		return errors.New("工作区路径不能为空")
	}
	if strings.TrimSpace(branch) != branch || strings.ContainsAny(branch, "\r\n\x00") {
		return errors.New("请选择有效的来源本地分支")
	}
	if strings.TrimSpace(branch) == "" {
		return errors.New("请通过 --branch 指定来源分支")
	}
	if !isPickCommitID(hash) {
		return errors.New("提交编号格式无效")
	}
	if _, err := branchRenameGit(worktreePath, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
		return fmt.Errorf("找不到来源本地分支 %q", branch)
	}
	resolvedOutput, err := branchRenameGit(worktreePath, "rev-parse", "--verify", hash+"^{commit}")
	if err != nil {
		return fmt.Errorf("找不到提交 %q", hash)
	}
	resolved := strings.TrimSpace(resolvedOutput)
	if resolved == "" {
		return fmt.Errorf("找不到提交 %q", hash)
	}
	belongs, err := pickCommitIsAncestor(worktreePath, resolved, "refs/heads/"+branch)
	if err != nil {
		return fmt.Errorf("确认提交属于来源分支失败：%w", err)
	}
	if !belongs {
		return fmt.Errorf("提交 %s 不属于来源分支 %q", shortPickHash(resolved), branch)
	}
	metadataOutput, err := branchRenameGit(worktreePath, "show", "-s", "--format=%H%x00%s%x00%an%x00%aI", resolved)
	if err != nil {
		return fmt.Errorf("读取提交元信息失败：%w", err)
	}
	metadata := strings.Split(strings.TrimSuffix(strings.TrimSpace(metadataOutput), "\x00"), "\x00")
	if len(metadata) != 4 {
		return errors.New("Git 返回了无法解析的提交元信息")
	}
	filesOutput, err := branchRenameGit(worktreePath, "diff-tree", "--root", "--no-commit-id", "--name-status", "-r", "-M", resolved)
	if err != nil {
		return fmt.Errorf("读取提交变更文件失败：%w", err)
	}
	diffOutput, err := branchRenameGit(worktreePath, "show", "--no-ext-diff", "--format=", "--patch", "--find-renames", "--binary", resolved)
	if err != nil {
		return fmt.Errorf("读取提交统一 diff 失败：%w", err)
	}

	fmt.Printf("提交预览\n来源分支：%s\n提交：%s\n说明：%s\n作者：%s\n时间：%s\n", branch, metadata[0], metadata[1], metadata[2], metadata[3])
	fmt.Println("变更文件：")
	filesOutput = strings.TrimSpace(filesOutput)
	if filesOutput == "" {
		fmt.Println("  （无文件变化）")
	} else {
		for _, line := range strings.Split(filesOutput, "\n") {
			if strings.TrimSpace(line) != "" {
				fmt.Printf("  %s\n", line)
			}
		}
	}
	fmt.Println("统一 diff：")
	if strings.TrimSpace(diffOutput) == "" {
		fmt.Println("  （没有可显示的差异）")
	} else {
		fmt.Print(diffOutput)
		if !strings.HasSuffix(diffOutput, "\n") {
			fmt.Println()
		}
	}
	return nil
}

func isPickCommitID(value string) bool {
	if len(value) < 7 || len(value) > 64 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') && (char < 'A' || char > 'F') {
			return false
		}
	}
	return true
}

func pickCommitIsAncestor(worktreePath, commit, branchRef string) (bool, error) {
	command := exec.Command("git", "-C", worktreePath, "merge-base", "--is-ancestor", commit, branchRef)
	err := command.Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func shortPickHash(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}

func printPickUsage(out io.Writer) {
	fmt.Fprintln(out, "用法：")
	fmt.Fprintln(out, "  branchdock pick branches --path DIR")
	fmt.Fprintln(out, "  branchdock pick commits --path DIR --branch NAME")
	fmt.Fprintln(out, "  branchdock pick preview --path DIR --branch NAME --commit HASH")
	fmt.Fprintln(out, "  branchdock pick apply --path DIR --branch NAME --commit HASH")
	fmt.Fprintln(out, "  branchdock pick status --path DIR")
	fmt.Fprintln(out, "  branchdock pick continue|abort --path DIR")
	fmt.Fprintln(out, "从本地来源分支查看近期提交，并在指定目标工作区应用；冲突解决并暂存后继续，或放弃。")
	fmt.Fprintln(out, "preview 只读显示提交元信息、变更文件和统一 diff，不修改仓库。")
	fmt.Fprintln(out, "commits 列出近期提交；使用 preview 可查看指定提交的完整差异。")
	fmt.Fprintln(out, "status 只读查询状态，不刷新索引；continue 和 abort 会修改目标工作区及操作状态。")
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

func recoverCommits(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		printRecoverUsage(os.Stdout)
		return nil
	}
	subcommand, options := args[0], args[1:]
	switch subcommand {
	case "list":
		return recoverList(options)
	case "preview":
		return recoverPreview(options)
	case "create":
		return recoverCreate(options)
	default:
		return fmt.Errorf("未知的 recover 子命令：%s（运行 branchdock recover --help 查看用法）", subcommand)
	}
}

func printRecoverUsage(out io.Writer) {
	fmt.Fprintln(out, "用法：branchdock recover <list|preview|create> [选项]")
	fmt.Fprintln(out, "  list     列出当前仍有本地 reflog 记录的提交")
	fmt.Fprintln(out, "  preview  按提交编号查看提交说明、文件及差异")
	fmt.Fprintln(out, "  create   确认后按提交编号创建指定名称的新分支")
	fmt.Fprintln(out, "边界：list 只检查当前保留的本地 reflog 记录和仍存在的提交对象；来源列是 reflog 选择器，不能确认已删除分支的原名。无记录或记录已清理的提交不会被发现，对象已被 Git 清理后无法恢复。preview 和 create 按提交编号操作，不会恢复或确认原分支名称。")
	fmt.Fprintln(out, "示例：")
	fmt.Fprintln(out, "  branchdock recover list --path DIR")
	fmt.Fprintln(out, "  branchdock recover preview --path DIR --commit HASH")
	fmt.Fprintln(out, "  branchdock recover create --path DIR --commit HASH --branch recover/name [--yes]")
}

func recoverList(args []string) error {
	flags := flag.NewFlagSet("recover list", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	path := flags.String("path", ".", "Git 仓库或工作区目录")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock recover list --path DIR")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("recover list 不接受位置参数")
	}
	candidates, err := commit_recovery.List(*path)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		fmt.Fprintln(os.Stdout, "没有可找回的提交。recover list 仅依据当前仍保留的本地 reflog 记录查找仍存在的提交对象；无记录或记录已清理的提交不会被发现，对象已被 Git 清理后无法恢复。")
		return nil
	}
	writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "提交\t说明\t提交时间\treflog 来源\t状态")
	for _, candidate := range candidates {
		hash := candidate.ShortHash
		if hash == "" {
			hash = candidate.Hash[:min(12, len(candidate.Hash))]
		}
		unreferenced := "有引用"
		if candidate.Unreferenced {
			unreferenced = "未引用"
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\n", recoveryCell(hash), recoveryCell(candidate.Subject), recoveryCell(candidate.Time), recoveryCell(candidate.Source), unreferenced)
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "说明：reflog 来源是记录选择器，不保证是已删除分支的原名。")
	return nil
}

func recoverPreview(args []string) error {
	flags := flag.NewFlagSet("recover preview", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	path := flags.String("path", ".", "Git 仓库或工作区目录")
	commit := flags.String("commit", "", "要预览的提交编号；不推断该提交原属分支")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock recover preview --path DIR --commit HASH")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("recover preview 不接受位置参数")
	}
	if strings.TrimSpace(*commit) == "" {
		return errors.New("请通过 --commit 指定要预览的提交")
	}
	preview, err := commit_recovery.Preview(*path, *commit)
	if err != nil {
		return err
	}
	printRecoveryPreview(preview)
	return nil
}

func recoverCreate(args []string) error {
	flags := flag.NewFlagSet("recover create", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	path := flags.String("path", ".", "Git 仓库或工作区目录")
	commit := flags.String("commit", "", "要找回的提交编号")
	branch := flags.String("branch", "", "要创建的新本地分支名称，不代表已确认原分支名")
	yes := flags.Bool("yes", false, "跳过交互确认；不会覆盖已有分支")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock recover create --path DIR --commit HASH --branch NAME [--yes]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("recover create 不接受位置参数")
	}
	if strings.TrimSpace(*commit) == "" || strings.TrimSpace(*branch) == "" {
		return errors.New("请通过 --commit 和 --branch 指定要找回的提交及新分支")
	}
	preview, err := commit_recovery.Preview(*path, *commit)
	if err != nil {
		return err
	}
	printRecoveryPreview(preview)
	fmt.Printf("目标分支（新建）：%s\n影响：新建本地分支指向该提交；不会恢复或确认原分支名称，不会切换当前分支或覆盖已有分支。\n", *branch)
	if !*yes {
		confirmed, err := confirmCommitRecovery(os.Stdin, os.Stderr)
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Fprintln(os.Stdout, "已取消。")
			return nil
		}
	}
	result, err := commit_recovery.Recover(*path, *commit, *branch)
	if err != nil {
		return fmt.Errorf("恢复失败（不会覆盖已有分支）：%w", err)
	}
	fmt.Printf("已创建找回分支 %s，指向提交 %s。\n", result.Branch, result.Hash)
	return nil
}

func printRecoveryPreview(preview commit_recovery.PreviewResult) {
	fmt.Printf("提交：%s\n说明：%s\n", preview.Hash, recoveryCell(preview.Subject))
	fmt.Fprintln(os.Stdout, "来源限制：此处按提交编号读取，不能据此确认该提交原属哪个分支。")
	if len(preview.Files) == 0 {
		fmt.Fprintln(os.Stdout, "没有文件改动。")
		return
	}
	for _, file := range preview.Files {
		fmt.Fprintf(os.Stdout, "\n%s  %s\n", recoveryCell(file.Status), recoveryCell(file.Path))
		printFileDiff(file.Binary, file.Diff)
	}
}

func recoveryCell(value string) string {
	value = strings.ReplaceAll(value, "\t", " ")
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	return displayValue(value)
}

func confirmCommitRecovery(input io.Reader, output io.Writer) (bool, error) {
	file, ok := input.(*os.File)
	if !ok {
		return false, errors.New("恢复操作需要交互确认；非交互环境请显式使用 --yes")
	}
	info, err := file.Stat()
	if err != nil {
		return false, fmt.Errorf("无法检查确认输入：%w", err)
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return false, errors.New("恢复操作需要交互确认；非交互环境请显式使用 --yes")
	}
	if _, err := fmt.Fprint(output, "确认创建以上找回分支？输入 y 继续，其他输入取消："); err != nil {
		return false, err
	}
	answer, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("读取确认输入失败：%w", err)
	}
	return strings.EqualFold(strings.TrimSpace(answer), "y"), nil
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
	fmt.Fprintln(writer, "类型\t目录\t分支\t比较目标\t未提交改动\t领先提交数\t落后\t文件数\t新增行\t删除行\t摘要说明")
	for _, worktree := range worktrees {
		kind := "关联工作区"
		if worktree.IsMain {
			kind = "主工作区"
		}
		branch := worktree.Branch
		if worktree.Detached || branch == "" {
			branch = "分离头指针"
		}
		ahead, changedFiles, insertions, deletions, summaryMessage := listWorktreeChangeSummary(worktree)
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%d\t%s\t%d\t%s\t%s\t%s\t%s\n",
			kind, worktree.Path, branch, worktree.Target, worktree.Changes, ahead, worktree.Behind,
			changedFiles, insertions, deletions, summaryMessage)
	}
	return writer.Flush()
}

func listWorktreeChangeSummary(worktree gitrepo.Worktree) (ahead, changedFiles, insertions, deletions, message string) {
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
	fmt.Printf("关联分支：%s\n", *branch)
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
	case "files":
		return stashFiles(options)
	case "diff-file", "export-file":
		return stashFileVersion(subcommand, options)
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
	fmt.Fprintln(out, "用法：branchdock stash <list|files|diff-file|export-file|preview|save|apply|drop> [选项]")
	fmt.Fprintln(out, "  list     列出 Git 暂存；--diff 同时显示文件差异")
	fmt.Fprintln(out, "  files    按文件名或路径搜索所有暂存中的文件版本，支持 --json")
	fmt.Fprintln(out, "  diff-file    只读比较暂存中的文件版本与当前工作区文件，支持 --json")
	fmt.Fprintln(out, "  export-file  将指定版本另存为新文件，不覆盖已有文件，不应用或删除暂存")
	fmt.Fprintln(out, "  preview  预览工作区已暂存、未暂存及未跟踪文件")
	fmt.Fprintln(out, "  save     为当前工作区改动添加备注并保存")
	fmt.Fprintln(out, "  apply    确认后将暂存应用到指定工作区，成功或冲突后均保留暂存")
	fmt.Fprintln(out, "  drop     单独删除指定暂存")
	fmt.Fprintln(out, "文件版本：worktree（工作区）、index（暂存区）、untracked（未跟踪）")
	fmt.Fprintln(out, "示例：branchdock stash save --path . --message \"修复登录\" --include-untracked")
	fmt.Fprintln(out, "      branchdock stash files --repo . --query login.go")
	fmt.Fprintln(out, "      branchdock stash diff-file --repo . --ref 'stash@{0}' --file src/login.go --version index")
	fmt.Fprintln(out, "      branchdock stash export-file --repo . --ref 'stash@{0}' --file src/login.go --version index --out ../login.go")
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
	yes := flags.Bool("yes", false, "跳过交互确认；仍会显示应用前状态")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock stash apply --ref stash@{0} [--repo 仓库目录] [--path 目标工作区] [--yes]")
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
	item, preview, err := stashApplyPreflight(*repoPath, *ref, *path)
	if err != nil {
		return err
	}
	printStashApplyPreview(item, preview)
	if !*yes {
		confirmed, err := confirmStashApply(os.Stdin, os.Stderr)
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Fprintln(os.Stdout, "已取消应用；目标工作区未更改，原暂存仍保留。")
			return nil
		}
	}
	result, err := stash_shelf.ApplyWithOID(*repoPath, item.Ref, item.OID, *path)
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

func stashApplyPreflight(repoPath, ref, targetPath string) (stash_shelf.Stash, stash_shelf.WorktreePreview, error) {
	stashes, err := stash_shelf.List(repoPath)
	if err != nil {
		return stash_shelf.Stash{}, stash_shelf.WorktreePreview{}, err
	}
	var selected stash_shelf.Stash
	for _, item := range stashes {
		if item.Ref == ref {
			selected = item
			break
		}
	}
	if selected.OID == "" {
		return stash_shelf.Stash{}, stash_shelf.WorktreePreview{}, fmt.Errorf("找不到暂存 %q", ref)
	}
	preview, err := stash_shelf.Preview(targetPath)
	if err != nil {
		return stash_shelf.Stash{}, stash_shelf.WorktreePreview{}, err
	}
	repo, err := gitrepo.Open(repoPath)
	if err != nil {
		return stash_shelf.Stash{}, stash_shelf.WorktreePreview{}, err
	}
	worktrees, err := repo.List()
	if err != nil {
		return stash_shelf.Stash{}, stash_shelf.WorktreePreview{}, err
	}
	for _, worktree := range worktrees {
		if filepath.Clean(worktree.Path) == filepath.Clean(preview.Path) {
			return selected, preview, nil
		}
	}
	return stash_shelf.Stash{}, stash_shelf.WorktreePreview{}, errors.New("目标工作区不属于当前仓库")
}

func printStashApplyPreview(item stash_shelf.Stash, preview stash_shelf.WorktreePreview) {
	fmt.Fprintln(os.Stdout, "应用前状态：")
	fmt.Fprintf(os.Stdout, "暂存：%s  ID：%s  来源分支：%s  备注：%s", recoveryCell(item.Ref), recoveryCell(item.OID), recoveryCell(item.Branch), recoveryCell(item.Message))
	if item.Date != "" {
		fmt.Fprintf(os.Stdout, "  时间：%s", recoveryCell(item.Date))
	}
	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, "暂存文件：")
	printStashFiles(item.Files, true)
	branch := preview.Branch
	if branch == "" {
		branch = "游离 HEAD"
	}
	fmt.Fprintf(os.Stdout, "目标工作区：%s  分支：%s\n", recoveryCell(preview.Path), recoveryCell(branch))
	if len(preview.Files) == 0 {
		fmt.Fprintln(os.Stdout, "当前没有已暂存、未暂存或未跟踪改动。")
	} else {
		fmt.Fprintln(os.Stdout, "目标工作区当前改动：")
		for _, file := range preview.Files {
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
			fmt.Fprintf(os.Stdout, "  %s  %s\n", strings.Join(kinds, "/"), recoveryCell(file.Path))
		}
	}
	fmt.Fprintln(os.Stdout, "应用后原暂存仍保留；冲突时目标工作区可能需要手动处理。")
}

func confirmStashApply(input io.Reader, output io.Writer) (bool, error) {
	file, ok := input.(*os.File)
	if !ok {
		return false, errors.New("应用操作需要交互确认；非交互环境请显式使用 --yes")
	}
	info, err := file.Stat()
	if err != nil {
		return false, fmt.Errorf("无法检查确认输入：%w", err)
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return false, errors.New("应用操作需要交互确认；非交互环境请显式使用 --yes")
	}
	if _, err := fmt.Fprint(output, "确认应用以上暂存？输入 y 继续，其他输入取消："); err != nil {
		return false, err
	}
	answer, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("读取确认输入失败：%w", err)
	}
	return strings.EqualFold(strings.TrimSpace(answer), "y"), nil
}

func stashFiles(args []string) error {
	flags := flag.NewFlagSet("stash files", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", "", "Git 工作区目录")
	query := flags.String("query", "", "要在所有暂存的文件名或路径中查找的文本")
	asJSON := flags.Bool("json", false, "以 JSON 数组输出匹配的文件版本")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock stash files --repo DIR --query TEXT [--json]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("stash files 不接受位置参数")
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("请通过 --repo 指定 Git 工作区目录")
	}
	if strings.TrimSpace(*query) == "" {
		return errors.New("请通过 --query 指定要搜索的文件名或路径片段")
	}
	matches, err := stash_files.Search(*repoPath, *query)
	if err != nil {
		return err
	}
	if *asJSON {
		if matches == nil {
			matches = []stash_files.Match{}
		}
		return json.NewEncoder(os.Stdout).Encode(matches)
	}
	if len(matches) == 0 {
		fmt.Fprintln(os.Stdout, "暂存架中没有匹配的文件。")
	}
	for _, match := range matches {
		printStashFileMatch(match)
	}
	return nil
}

func printStashFileMatch(match stash_files.Match) {
	fmt.Fprintf(os.Stdout, "%s  文件：%s  版本：%s  状态：%s\n", match.Ref, match.Path, match.Version, match.Status)
	fmt.Fprintf(os.Stdout, "  分支：%s  备注：%s  时间：%s  对象：%s\n", displayValue(match.Branch), displayValue(match.Message), match.Date.Format(time.RFC3339), match.OID)
	if match.Deleted {
		fmt.Fprintln(os.Stdout, "  此版本的文件已删除，无法导出。")
	}
}

func stashFileVersion(subcommand string, args []string) error {
	flags := flag.NewFlagSet("stash "+subcommand, flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", "", "当前 Git 工作区目录，也是差异比较的目标")
	ref := flags.String("ref", "", "暂存编号，如 stash@{0}")
	file := flags.String("file", "", "暂存中的仓库相对文件路径")
	version := flags.String("version", "", "暂存中的文件版本：worktree（工作区）、index（暂存区）或 untracked（未跟踪）")
	var out string
	var asJSON bool
	usage := " [--json]"
	if subcommand == "export-file" {
		flags.StringVar(&out, "out", "", "另存为新文件的路径，不覆盖已有文件")
		usage = " --out DEST"
	} else {
		flags.BoolVar(&asJSON, "json", false, "以 JSON 输出文件信息与差异")
	}
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "用法：branchdock stash %s --repo DIR --ref 'stash@{0}' --file PATH --version worktree|index|untracked%s\n", subcommand, usage)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("stash %s 不接受位置参数", subcommand)
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("请通过 --repo 指定 Git 工作区目录")
	}
	if strings.TrimSpace(*ref) == "" {
		return errors.New("请通过 --ref 指定暂存编号")
	}
	if *file == "" {
		return errors.New("请通过 --file 指定仓库相对文件路径")
	}
	if *version != "worktree" && *version != "index" && *version != "untracked" {
		return errors.New("请通过 --version 指定文件版本：worktree、index 或 untracked")
	}
	if subcommand == "export-file" {
		if strings.TrimSpace(out) == "" {
			return errors.New("请通过 --out 指定另存文件路径")
		}
		if err := stash_files.Save(*repoPath, *ref, *file, *version, out); err != nil {
			return err
		}
		fmt.Fprintf(os.Stdout, "已将 %s 中的 %s（%s）另存为 %s；原暂存仍保留。\n", *ref, *file, *version, out)
		return nil
	}

	preview, err := stash_files.Preview(*repoPath, *ref, *file, *version, *repoPath)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(preview)
	}
	printStashFileMatch(preview.Match)
	if !preview.Match.Deleted {
		fmt.Fprintf(os.Stdout, "暂存版本：%d 字节\n", preview.Size)
	}
	if preview.CurrentExists {
		fmt.Fprintf(os.Stdout, "当前工作区：%d 字节\n", preview.CurrentSize)
	} else {
		fmt.Fprintln(os.Stdout, "当前工作区：文件不存在。")
	}
	if !preview.Binary && preview.Diff == "" {
		fmt.Fprintln(os.Stdout, "没有文本差异。")
	} else {
		printFileDiff(preview.Binary, preview.Diff)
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
