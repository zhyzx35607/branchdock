package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	gitstatus "github.com/zhyzx35607/branchdock/internal/git"
)

func commitRangePatch(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("commit-range-patch", flag.ContinueOnError)
	flags.SetOutput(stderr)
	repoPath := flags.String("repo", "", "Git 仓库或工作区路径")
	revisionRange := flags.String("range", "", "提交范围，格式为 BASE..TARGET")
	outputPath := flags.String("output", "", "补丁输出文件")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock commit-range-patch --repo DIR --range BASE..TARGET --output FILE")
		fmt.Fprintln(flags.Output(), "导出指定提交范围的补丁；范围或仓库无效、补丁为空时会报错。")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 commit-range-patch 选项失败：%w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("commit-range-patch 不接受位置参数")
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("请通过 --repo 指定 Git 仓库目录")
	}
	selectedRange := strings.TrimSpace(*revisionRange)
	if selectedRange == "" {
		return errors.New("请通过 --range 指定 BASE..TARGET 提交范围")
	}
	if !validCommitPatchRange(selectedRange) {
		return errors.New("--range 格式无效，请使用 BASE..TARGET")
	}
	selectedOutputPath := strings.TrimSpace(*outputPath)
	if selectedOutputPath == "" {
		return errors.New("请通过 --output 指定补丁输出文件")
	}

	patch, err := gitstatus.ExportCommitRangePatch(*repoPath, selectedRange)
	if err != nil {
		return fmt.Errorf("导出提交范围补丁失败：%w", err)
	}
	if len(patch) == 0 {
		return errors.New("提交范围没有可导出的补丁")
	}
	if err := writeWorkingTreePatchExport(*repoPath, selectedOutputPath, string(patch)); err != nil {
		return fmt.Errorf("写入提交范围补丁失败：%w", err)
	}
	fmt.Fprintf(stdout, "提交范围补丁已导出：%s\n", selectedOutputPath)
	return nil
}

func validCommitPatchRange(value string) bool {
	separator := strings.Index(value, "..")
	if separator <= 0 || separator+2 >= len(value) || strings.Contains(value, "...") {
		return false
	}
	base, target := value[:separator], value[separator+2:]
	return !strings.Contains(base, "..") && !strings.Contains(target, "..") &&
		!strings.HasSuffix(base, ".") && !strings.HasPrefix(target, ".")
}
