package branch_review_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_review"
)

func TestReviewIncludesSelectedTargetSyncWithoutWriting(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q", "--initial-branch=main")
	git(t, repo, "config", "user.name", "测试")
	git(t, repo, "config", "user.email", "test@example.invalid")
	write(t, repo, "shared.txt", "初始内容\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "初始提交")
	git(t, repo, "switch", "-qc", "feature")
	write(t, repo, "feature.txt", "功能内容\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "新增功能")
	git(t, repo, "switch", "-qc", "future")
	git(t, repo, "commit", "--allow-empty", "-qm", "后续提交")
	git(t, repo, "remote", "add", "origin", "https://example.invalid/team/demo.git")
	git(t, repo, "update-ref", "refs/remotes/origin/main", strings.TrimSpace(git(t, repo, "rev-parse", "HEAD")))
	git(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	git(t, repo, "switch", "-qc", "other", "main")
	git(t, repo, "commit", "--allow-empty", "-qm", "另一条历史")
	git(t, repo, "switch", "--orphan", "unrelated")
	git(t, repo, "commit", "--allow-empty", "-qm", "无关历史")
	git(t, repo, "switch", "-q", "feature")
	write(t, repo, "shared.txt", "初始内容\n暂存内容\n")
	git(t, repo, "add", "shared.txt")
	write(t, repo, "shared.txt", "初始内容\n暂存内容\n未暂存内容\n")
	write(t, repo, "local.txt", "未跟踪文件\n")

	indexBefore, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	refsBefore := git(t, repo, "show-ref")
	statusBefore := git(t, repo, "--no-optional-locks", "status", "--porcelain=v1", "--branch")
	for _, test := range []struct {
		target string
		state  string
		ahead  int
		behind int
	}{
		{target: "main", state: "ahead", ahead: 1},
		{target: "feature", state: "synced"},
		{target: "future", state: "behind", behind: 1},
		{target: "other", state: "diverged", ahead: 1, behind: 1},
		{target: "refs/remotes/origin/main", state: "behind", behind: 1},
		{target: "missing", state: "uncomparable"},
		{target: "refs/remotes/absent/main", state: "uncomparable"},
		{target: "unrelated", state: "uncomparable"},
	} {
		t.Run(test.target, func(t *testing.T) {
			summary, err := branch_review.Review(repo, test.target, branch_review.ScopeCommitted)
			if err != nil {
				t.Fatal(err)
			}
			if summary.Sync.Status != test.state || summary.Sync.Ahead != test.ahead || summary.Sync.Behind != test.behind {
				t.Fatalf("同步状态与所选目标不一致：%+v", summary.Sync)
			}
			if summary.Sync.Current != "feature" || summary.Sync.Target != test.target || summary.Sync.Message == "" {
				t.Fatalf("缺少双方分支名称或中文说明：%+v", summary.Sync)
			}
			if test.state == "uncomparable" && (summary.Sync.Reason == "" || len(summary.Files) != 0) {
				t.Fatalf("无法比较时不应伪造文件差异：%+v", summary)
			}
		})
	}
	withoutUpstream, err := branch_review.Review(repo, "", branch_review.ScopeCommitted)
	if err != nil || withoutUpstream.Sync.Reason != "no_upstream" {
		t.Fatalf("缺少上游时应展示可操作的同步状态：%+v，错误：%v", withoutUpstream, err)
	}
	git(t, repo, "branch", "--set-upstream-to=origin/main", "feature")
	withUpstream, err := branch_review.Review(repo, "", branch_review.ScopeCommitted)
	if err != nil || withUpstream.Sync.Status != "behind" || withUpstream.Base != "origin/main" {
		t.Fatalf("默认目标应使用已配置的上游：%+v，错误：%v", withUpstream, err)
	}
	git(t, repo, "branch", "--unset-upstream", "feature")
	uncommitted, err := branch_review.Review(repo, "missing", branch_review.ScopeUncommitted)
	if err != nil || len(uncommitted.Files) != 2 || uncommitted.Sync.Status != "uncomparable" {
		t.Fatalf("缺少目标不应阻止独立审阅未提交改动：%+v，错误：%v", uncommitted, err)
	}
	targets, err := branch_review.ReviewTargets(repo)
	if err != nil || !contains(targets, "refs/remotes/origin/main") || contains(targets, "refs/remotes/origin/HEAD") {
		t.Fatalf("审阅目标未正确处理远程跟踪引用：%v，错误：%v", targets, err)
	}
	branches, err := branch_review.ListBranches(repo)
	if err != nil || contains(branches, "refs/remotes/origin/main") {
		t.Fatalf("其他本地分支操作的列表不应变化：%v，错误：%v", branches, err)
	}
	indexAfter, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexBefore, indexAfter) || refsBefore != git(t, repo, "show-ref") || statusBefore != git(t, repo, "--no-optional-locks", "status", "--porcelain=v1", "--branch") {
		t.Fatal("只读审阅改写了索引、引用或工作区状态")
	}
}
