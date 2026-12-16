package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	gitstatus "github.com/zhyzx35607/branchdock/internal/git"
)

type branchActivityJSONRow struct {
	gitstatus.BranchActivity
	RecentActive bool `json:"recent_active"`
}

type branchActivityJSON struct {
	StaleAfter string                  `json:"stale_after"`
	Branches   []branchActivityJSONRow `json:"branches"`
}

type timestampedBranchActivity struct {
	activity    gitstatus.BranchActivity
	committedAt time.Time
}

func branchActivity(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("branch-activity", flag.ContinueOnError)
	flags.SetOutput(stderr)
	repoPath := flags.String("repo", "", "Git 仓库或工作区路径")
	staleAfterText := flags.String("stale-after", "30d", "可能停滞的提交时间阈值（支持 30d 或 Go duration，例如 720h）")
	jsonOutput := flags.Bool("json", false, "以 JSON 输出")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "用法：branchdock branch-activity --repo DIR [--stale-after 30d] [--json]")
		fmt.Fprintln(flags.Output(), "只读列出全部本地分支，按最近提交时间倒序；阈值仅用于标记近期活跃或可能停滞，不会隐藏旧分支。")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("解析 branch-activity 选项失败：%w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("branch-activity 不接受位置参数")
	}
	if strings.TrimSpace(*repoPath) == "" {
		return errors.New("请通过 --repo 指定 Git 仓库目录")
	}
	staleAfter, err := parseBranchActivityDuration(*staleAfterText)
	if err != nil {
		return err
	}

	activities, err := gitstatus.ListBranchActivity(*repoPath)
	if err != nil {
		return fmt.Errorf("读取本地分支活跃度失败：%w", err)
	}
	ordered, err := orderBranchActivities(activities)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-staleAfter)
	rows := make([]branchActivityJSONRow, 0, len(ordered))
	for _, item := range ordered {
		rows = append(rows, branchActivityJSONRow{
			BranchActivity: item.activity,
			RecentActive:   !item.committedAt.Before(cutoff),
		})
	}
	if *jsonOutput {
		return json.NewEncoder(stdout).Encode(branchActivityJSON{
			StaleAfter: strings.TrimSpace(*staleAfterText),
			Branches:   rows,
		})
	}

	fmt.Fprintf(stdout, "本地分支最近提交（活跃阈值：%s）\n", strings.TrimSpace(*staleAfterText))
	if len(rows) == 0 {
		fmt.Fprintln(stdout, "仓库中没有本地分支。")
		return nil
	}
	writer := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "分支\t活跃度\t最近提交\t提交时间\t提交说明")
	for _, row := range rows {
		activityLabel := "可能停滞"
		if row.RecentActive {
			activityLabel = "近期活跃"
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\n",
			branchCleanupCell(row.Branch), activityLabel, branchCleanupCell(row.LastCommit),
			branchCleanupCell(row.LastCommitTime), branchCleanupCell(row.LastCommitMessage))
	}
	return writer.Flush()
}

func parseBranchActivityDuration(value string) (time.Duration, error) {
	value = strings.TrimSpace(value)
	invalid := func() (time.Duration, error) {
		return 0, errors.New("--stale-after 必须是正时长，例如 30d 或 720h")
	}
	if value == "" {
		return invalid()
	}
	if strings.HasSuffix(value, "d") {
		days, err := strconv.ParseInt(strings.TrimSuffix(value, "d"), 10, 64)
		if err != nil || days <= 0 || days > int64((1<<63-1)/int64(24*time.Hour)) {
			return invalid()
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return invalid()
	}
	return duration, nil
}

func orderBranchActivities(activities []gitstatus.BranchActivity) ([]timestampedBranchActivity, error) {
	ordered := make([]timestampedBranchActivity, 0, len(activities))
	for _, activity := range activities {
		committedAt, err := time.Parse(time.RFC3339, activity.LastCommitTime)
		if err != nil {
			return nil, fmt.Errorf("解析分支 %q 的最近提交时间失败：%w", activity.Branch, err)
		}
		ordered = append(ordered, timestampedBranchActivity{activity: activity, committedAt: committedAt})
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].committedAt.Equal(ordered[j].committedAt) {
			return ordered[i].activity.Branch < ordered[j].activity.Branch
		}
		return ordered[i].committedAt.After(ordered[j].committedAt)
	})
	return ordered, nil
}
