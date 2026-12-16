package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	gitstatus "github.com/zhyzx35607/branchdock/internal/git"
	"github.com/zhyzx35607/branchdock/internal/gitrepo"
)

func commitRangePatch(args []string) error {
	flags := flag.NewFlagSet("commit-range-patch", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	repoPath := flags.String("repo", "", "Git 仓库或工作区路径")
	revisionRange := flags.String("range", "", "提交范围，格式为 BASE..TARGET")
	outputPath := flags.String("output", "", "补丁输出文件（必须位于源仓库之外且尚不存在）")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock commit-range-patch --repo DIR --range BASE..TARGET --output FILE")
		fmt.Fprintln(flags.Output(), "导出两个提交快照之间的补丁；仓库内、已有文件、无效范围或空补丁均会被拒绝。")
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
	if strings.TrimSpace(*revisionRange) == "" {
		return errors.New("请通过 --range 指定 BASE..TARGET 提交范围")
	}
	if !validCommitRangePatchRange(*revisionRange) {
		return errors.New("--range 格式无效，请使用 BASE..TARGET")
	}
	if strings.TrimSpace(*outputPath) == "" {
		return errors.New("请通过 --output 指定补丁输出文件")
	}

	patch, err := gitstatus.ExportCommitRangePatch(*repoPath, *revisionRange)
	if err != nil {
		return fmt.Errorf("导出提交范围补丁失败：%w", err)
	}
	if err := writeCommitRangePatchExport(*repoPath, *outputPath, patch); err != nil {
		return fmt.Errorf("写入提交范围补丁失败：%w", err)
	}
	fmt.Fprintf(os.Stdout, "提交范围补丁已导出：%s\n", *outputPath)
	return nil
}

func validCommitRangePatchRange(value string) bool {
	if strings.TrimSpace(value) != value || strings.ContainsAny(value, " \t\r\n\x00") || strings.Contains(value, "...") || strings.Count(value, "..") != 1 {
		return false
	}
	parts := strings.SplitN(value, "..", 2)
	return parts[0] != "" && parts[1] != ""
}

func writeCommitRangePatchExport(repoPath, outputPath string, data []byte) error {
	if strings.TrimSpace(outputPath) == "" {
		return errors.New("补丁输出路径不能为空")
	}
	repository, err := gitrepo.Open(repoPath)
	if err != nil {
		return fmt.Errorf("打开源 Git 工作区失败：%w", err)
	}
	repositoryRoot, err := filepath.EvalSymlinks(repository.Root())
	if err != nil {
		return fmt.Errorf("解析源 Git 工作区路径失败：%w", err)
	}
	repositoryRoot, err = filepath.Abs(repositoryRoot)
	if err != nil {
		return fmt.Errorf("解析源 Git 工作区绝对路径失败：%w", err)
	}

	absOutput, err := filepath.Abs(outputPath)
	if err != nil {
		return fmt.Errorf("解析补丁输出路径失败：%w", err)
	}
	if _, err := os.Lstat(absOutput); err == nil {
		return fmt.Errorf("目标路径已存在，未覆盖：%s", outputPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查补丁输出路径失败：%w", err)
	}
	resolvedOutput, err := resolveCommitRangePatchOutputPath(absOutput)
	if err != nil {
		return fmt.Errorf("解析补丁输出路径失败：%w", err)
	}
	relative, err := filepath.Rel(filepath.Clean(repositoryRoot), resolvedOutput)
	if err != nil {
		return fmt.Errorf("比较补丁输出与源工作区路径失败：%w", err)
	}
	if relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))) {
		return errors.New("补丁输出必须位于源 Git 工作区之外")
	}
	if err := os.MkdirAll(filepath.Dir(absOutput), 0o755); err != nil {
		return fmt.Errorf("创建补丁输出目录失败：%w", err)
	}
	output, err := os.OpenFile(absOutput, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("目标路径已存在，未覆盖：%s", outputPath)
		}
		return fmt.Errorf("创建补丁文件失败：%w", err)
	}
	if _, err := output.Write(data); err != nil {
		_ = output.Close()
		_ = os.Remove(absOutput)
		return fmt.Errorf("写入补丁文件失败：%w", err)
	}
	if err := output.Close(); err != nil {
		_ = os.Remove(absOutput)
		return fmt.Errorf("关闭补丁文件失败：%w", err)
	}
	return nil
}

func resolveCommitRangePatchOutputPath(path string) (string, error) {
	current := filepath.Clean(path)
	missing := make([]string, 0)
	for {
		if _, err := os.Lstat(current); err == nil {
			resolved, err := filepath.EvalSymlinks(current)
			if err != nil {
				return "", err
			}
			for index := len(missing) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, missing[index])
			}
			return filepath.Clean(resolved), nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", fmt.Errorf("无法解析输出路径：%s", path)
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}
