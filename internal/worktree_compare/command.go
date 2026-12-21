package worktree_compare

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
)

func Compare(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("worktree compare", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "用法：branchdock worktree compare --first PATH --second PATH [--root DIR] [--json]")
		fmt.Fprintln(stderr, "只读比较两个已登记工作区的独有提交、提交文件变化和未提交文件；不会切换分支、合并或重置。")
		flags.PrintDefaults()
	}
	rootPath := flags.String("root", ".", "Git 仓库或工作区路径")
	firstPath := flags.String("first", "", "第一个已登记工作区路径")
	secondPath := flags.String("second", "", "第二个已登记工作区路径")
	jsonOutput := flags.Bool("json", false, "以 JSON 输出稳定 API 对象")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 worktree compare 选项失败：%w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("worktree compare 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*firstPath) == "" {
		return errors.New("请通过 --first 指定第一个已登记工作区路径")
	}
	if strings.TrimSpace(*secondPath) == "" {
		return errors.New("请通过 --second 指定第二个工作区路径")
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
	return printComparison(stdout, comparison)
}

func printComparison(out io.Writer, comparison gitrepo.WorktreeCommitComparison) error {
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
	if err := printUniqueCommits(out, "第一工作区独有提交", comparison.FirstOnly); err != nil {
		return err
	}
	if err := printUniqueCommits(out, "第二工作区独有提交", comparison.SecondOnly); err != nil {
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

func printUniqueCommits(out io.Writer, heading string, commits []gitrepo.WorktreeCommit) error {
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
