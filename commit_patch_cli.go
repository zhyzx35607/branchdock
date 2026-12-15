package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	gitpkg "github.com/zhyzx35607/branchdock/internal/git"
)

func commitPatch(args []string) error {
	flags := flag.NewFlagSet("commit-patch", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock commit-patch --root DIR --commit HASH --output FILE")
		fmt.Fprintln(flags.Output(), "导出单个普通提交的 Git 邮件补丁；不会切换分支、暂存文件或修改源仓库。")
		fmt.Fprintln(flags.Output(), "选项：")
		flags.PrintDefaults()
	}
	rootPath := flags.String("root", ".", "Git 仓库或工作区路径")
	commitHash := flags.String("commit", "", "要导出补丁的提交哈希")
	outputPath := flags.String("output", "", "必填：补丁输出文件")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 commit-patch 选项失败：%w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("commit-patch 不接受位置参数")
	}
	if strings.TrimSpace(*rootPath) == "" {
		return errors.New("Git 仓库目录不能为空")
	}
	if strings.TrimSpace(*commitHash) == "" {
		return errors.New("请通过 --commit 指定提交哈希")
	}
	if strings.TrimSpace(*outputPath) == "" {
		return errors.New("请通过 --output 指定补丁文件")
	}

	result, err := gitpkg.ExportCommitPatch(strings.TrimSpace(*rootPath), strings.TrimSpace(*commitHash))
	if err != nil {
		return fmt.Errorf("导出提交补丁失败：%w", err)
	}
	if err := writeBranchDiffExport(*outputPath, string(result.Patch)); err != nil {
		return fmt.Errorf("写入提交补丁失败：%w", err)
	}
	fmt.Fprintf(os.Stdout, "提交补丁已导出：%s\n提交：%s\n主题：%s\n文件数：%d\n", *outputPath, result.Hash, result.Subject, len(result.Files))
	return nil
}
