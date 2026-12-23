package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_review"
)

func TestBranchReviewCLITextAndJSONScopes(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	branchCleanupCLIGit(t, repo, "switch", "-c", "feature/review")
	for name, content := range map[string]string{
		"feature.go":    "package feature\n",
		"settings.json": "{}\n",
		"guide.md":      "# guide\n",
	} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	branchCleanupCLIGit(t, repo, "add", ".")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "-m", "已提交审阅内容")
	for name, content := range map[string]string{
		"base.txt":    "worktree\n",
		"staged.json": "{}\n",
		"new note.md": "untracked\n",
	} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	branchCleanupCLIGit(t, repo, "add", "staged.json")
	fetchHead := filepath.Join(repo, ".git", "FETCH_HEAD")
	if err := os.WriteFile(fetchHead, []byte("未执行 fetch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotBranchCommitRangeCLIRepo(t, repo)

	status, stdout, stderr := runBranchCleanupCLIForTest(t, "branch-review", "--repo", repo, "--base", "main")
	if status != 0 || stderr != "" {
		t.Fatalf("branch-review text failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{
		"当前分支：feature/review", "基准分支：main", "比较范围：committed（已提交，main...HEAD）",
		"文件变化：3 个，+3 / -0", "feature.go（类型：代码；+1 / -0）",
		"settings.json（类型：配置；+1 / -0）", "guide.md（类型：文档；+1 / -0）",
		"同步比较：feature/review → main", "同步状态：领先（ahead）", "领先/落后：1 / 0 个提交（当前相对目标）",
		"同步依据：仅基于本地 Git；未执行 fetch，远端状态未知。",
		"只读审阅：不 fetch、不切换分支、不修改仓库。",
		"以下命令分别供手动复制，本次均未执行；fetch、merge 等操作可能修改仓库",
		"可复制命令：branchdock branch-review --repo " + shellQuote(repo) + " --base " + shellQuote("main") + " --scope committed",
	} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("branch-review text omits %q: %s", expected, stdout)
		}
	}
	for _, unexpected := range []string{"staged.json", "new note.md", "base.txt"} {
		if strings.Contains(stdout, unexpected) {
			t.Errorf("committed output includes uncommitted file %q: %s", unexpected, stdout)
		}
	}

	for _, repoFlag := range []string{"--repo", "--root", "--path"} {
		for _, scope := range []branch_review.Scope{branch_review.ScopeCommitted, branch_review.ScopeUncommitted} {
			t.Run(repoFlag+"/"+string(scope), func(t *testing.T) {
				status, stdout, stderr := runBranchCleanupCLIForTest(t, "branch-review", repoFlag, repo, "--base", "main", "--scope", string(scope), "--json")
				if status != 0 || stderr != "" {
					t.Fatalf("branch-review JSON failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
				}
				var summary branch_review.Summary
				if err := json.Unmarshal([]byte(stdout), &summary); err != nil {
					t.Fatalf("decode pure JSON: %v; output=%s", err, stdout)
				}
				if summary.Base != "main" || summary.Head != "feature/review" || summary.Scope != scope {
					t.Errorf("unexpected branch-review identity: %+v", summary)
				}
				if summary.Sync.Current != "feature/review" || summary.Sync.Target != "main" || summary.Sync.Status != "ahead" || summary.Sync.Ahead != 1 || summary.Sync.Behind != 0 {
					t.Errorf("unexpected synchronization object: %+v", summary.Sync)
				}
				expectedPaths := "feature.go,guide.md,settings.json"
				expectedDeletions := 0
				if scope == branch_review.ScopeUncommitted {
					expectedPaths = "base.txt,new note.md,staged.json"
					expectedDeletions = 1
				}
				paths := make([]string, 0, len(summary.Files))
				for _, file := range summary.Files {
					paths = append(paths, file.Path)
					if file.Diff == "" {
						t.Errorf("JSON omits file diff: %+v", file)
					}
				}
				if strings.Join(paths, ",") != expectedPaths || summary.Additions != 3 || summary.Deletions != expectedDeletions {
					t.Errorf("scope %s returned unexpected files or counts: %+v", scope, summary)
				}
			})
		}
	}
	if after := snapshotBranchCommitRangeCLIRepo(t, repo); after != before {
		t.Errorf("branch-review mutated repository state: before %+v, after %+v", before, after)
	}
	if content, err := os.ReadFile(fetchHead); err != nil || string(content) != "未执行 fetch\n" {
		t.Errorf("branch-review changed FETCH_HEAD: content=%q err=%v", content, err)
	}
}

func TestBranchReviewCLIHelpArgumentsAndEmptyChanges(t *testing.T) {
	status, stdout, stderr := runBranchCleanupCLIForTest(t, "--help")
	if status != 0 || !strings.Contains(stdout, "branch-review") {
		t.Fatalf("top-level help omits branch-review: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	status, stdout, stderr = runBranchCleanupCLIForTest(t, "branch-review", "--help")
	if status != 0 || !strings.Contains(stdout+stderr, "远端状态未知") || !strings.Contains(stdout+stderr, "不含已提交改动") || !strings.Contains(stdout+stderr, "远程跟踪引用") || !strings.Contains(stdout+stderr, "所选基准") {
		t.Errorf("branch-review help omits scope or local-only semantics: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, testCase := range []struct {
		args     []string
		expected string
	}{
		{args: nil, expected: "请通过 --base"},
		{args: []string{"--base", "main", "--repo", ""}, expected: "Git 工作区目录不能为空"},
		{args: []string{"--base", "main", "--scope", "all"}, expected: "不支持的比较范围"},
		{args: []string{"--base", "main", "extra"}, expected: "不接受位置参数"},
	} {
		status, _, stderr := runBranchCleanupCLIForTest(t, append([]string{"branch-review"}, testCase.args...)...)
		if status == 0 || !strings.Contains(stderr, testCase.expected) {
			t.Errorf("arguments %v: status=%d stderr=%s; want %q", testCase.args, status, stderr, testCase.expected)
		}
	}
	repo := newBranchCleanupCLIRepo(t)
	for _, scope := range []string{"committed", "uncommitted"} {
		status, stdout, stderr := runBranchCleanupCLIForTest(t, "branch-review", "--repo", repo, "--base", "main", "--scope", scope)
		if status != 0 || stderr != "" || !strings.Contains(stdout, "文件清单：无文件变化。") {
			t.Errorf("empty %s scope: status=%d stdout=%s stderr=%s", scope, status, stdout, stderr)
		}
		if scope == "uncommitted" && !strings.Contains(stdout, "不含已提交改动") {
			t.Errorf("uncommitted text omits scope semantics: %s", stdout)
		}
		status, stdout, stderr = runBranchCleanupCLIForTest(t, "branch-review", "--repo", repo, "--base", "main", "--scope", scope, "--json")
		var summary branch_review.Summary
		if err := json.Unmarshal([]byte(stdout), &summary); err != nil || status != 0 || stderr != "" || summary.Files == nil || len(summary.Files) != 0 {
			t.Errorf("empty %s JSON: status=%d stdout=%s stderr=%s err=%v", scope, status, stdout, stderr, err)
		}
	}
}

func TestBranchReviewCLISelectedTargetSyncStates(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	branchCleanupCLIGit(t, repo, "branch", "review/ancestor")
	branchCleanupCLIGit(t, repo, "commit", "--quiet", "--allow-empty", "-m", "current commit")
	branchCleanupCLIGit(t, repo, "branch", "review/same")
	for _, branch := range []struct {
		name   string
		parent string
	}{
		{name: "review/future", parent: "main"},
		{name: "review/diverged", parent: "review/ancestor"},
		{name: "review/unrelated"},
	} {
		args := []string{"commit-tree", "HEAD^{tree}", "-m", branch.name}
		if branch.parent != "" {
			args = append(args, "-p", branch.parent)
		}
		oid := strings.TrimSpace(branchCleanupCLIGit(t, repo, args...))
		branchCleanupCLIGit(t, repo, "update-ref", "refs/heads/"+branch.name, oid)
	}
	branchCleanupCLIGit(t, repo, "branch", "--set-upstream-to=review/ancestor", "main")
	branchCleanupCLIGit(t, repo, "remote", "add", "origin", "https://example.invalid/review.git")
	branchCleanupCLIGit(t, repo, "update-ref", "refs/remotes/origin/main", "review/future")
	branchCleanupCLIGit(t, repo, "update-ref", "refs/remotes/lost/main", "main")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("dirty worktree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fetchHead := filepath.Join(repo, ".git", "FETCH_HEAD")
	if err := os.WriteFile(fetchHead, []byte("unchanged local snapshot\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotBranchCommitRangeCLIRepo(t, repo)
	beforeRefs := branchCleanupCLIGit(t, repo, "for-each-ref", "--format=%(refname) %(objectname)")

	for _, testCase := range []struct {
		name   string
		target string
		status string
		label  string
		reason string
		ahead  int
		behind int
	}{
		{name: "synced", target: "review/same", status: "synced", label: "已同步"},
		{name: "ahead", target: "review/ancestor", status: "ahead", label: "领先", ahead: 1},
		{name: "behind", target: "review/future", status: "behind", label: "落后", behind: 1},
		{name: "diverged", target: "review/diverged", status: "diverged", label: "已分叉", ahead: 1, behind: 1},
		{name: "remote", target: "origin/main", status: "behind", label: "落后", behind: 1},
		{name: "remote-full-ref", target: "refs/remotes/origin/main", status: "behind", label: "落后", behind: 1},
		{name: "missing-target", target: "missing", status: "uncomparable", label: "不可比较", reason: "missing_target"},
		{name: "missing-remote", target: "lost/main", status: "uncomparable", label: "不可比较", reason: "missing_remote"},
		{name: "missing-remote-ref", target: "origin/missing", status: "uncomparable", label: "不可比较", reason: "missing_target"},
		{name: "unrelated", target: "review/unrelated", status: "uncomparable", label: "不可比较", reason: "unrelated_histories"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			args := []string{"branch-review", "--repo", repo, "--base", testCase.target}
			status, text, stderr := runBranchCleanupCLIForTest(t, args...)
			if status != 0 || stderr != "" {
				t.Fatalf("text failed: status=%d stdout=%s stderr=%s", status, text, stderr)
			}
			status, output, stderr := runBranchCleanupCLIForTest(t, append(args, "--json")...)
			if status != 0 || stderr != "" {
				t.Fatalf("JSON failed: status=%d stdout=%s stderr=%s", status, output, stderr)
			}
			var summary branch_review.Summary
			if err := json.Unmarshal([]byte(output), &summary); err != nil {
				t.Fatalf("decode pure JSON: %v; output=%s", err, output)
			}
			if summary.Base != testCase.target || summary.Sync.Current != "main" || summary.Sync.Target != testCase.target || summary.Sync.Status != testCase.status || summary.Sync.Reason != testCase.reason || summary.Sync.Ahead != testCase.ahead || summary.Sync.Behind != testCase.behind {
				t.Errorf("selected-target synchronization = %+v, want %+v", summary.Sync, testCase)
			}
			for _, expected := range []string{
				"同步比较：main → " + testCase.target,
				"同步状态：" + testCase.label + "（" + testCase.status + "）",
				"同步说明：" + summary.Sync.Message,
				"未执行 fetch，远端状态未知",
				"以下命令分别供手动复制，本次均未执行",
			} {
				if !strings.Contains(text, expected) {
					t.Errorf("text omits %q: %s", expected, text)
				}
			}
			if summary.Sync.Message == "" || len(summary.Sync.Commands) == 0 {
				t.Errorf("missing synchronization guidance: %+v", summary.Sync)
			}
			for _, command := range summary.Sync.Commands {
				if command.Label == "" || command.Command == "" || !strings.Contains(text, "可复制命令（"+command.Label+"）："+command.Command+"\n") {
					t.Errorf("text omits independent command %+v: %s", command, text)
				}
			}
			if testCase.status == "uncomparable" {
				if !strings.Contains(text, "领先/落后：未知") || !strings.Contains(text, "文件变化：未知") || strings.Contains(text, "无文件变化") || strings.Contains(text, "文件变化：0 个") || strings.Contains(text, "领先/落后：0 / 0") {
					t.Errorf("uncomparable text claims empty changes or known counts: %s", text)
				}
				if summary.Files == nil || len(summary.Files) != 0 {
					t.Errorf("uncomparable committed files = %+v", summary.Files)
				}
			} else if !strings.Contains(text, fmt.Sprintf("领先/落后：%d / %d 个提交（当前相对目标）", testCase.ahead, testCase.behind)) {
				t.Errorf("text omits selected-target counts: %s", text)
			}
		})
	}
	status, output, stderr := runBranchCleanupCLIForTest(t, "branch-review", "--repo", repo, "--base", "missing", "--scope", "uncommitted", "--json")
	var summary branch_review.Summary
	decodeErr := json.Unmarshal([]byte(output), &summary)
	if status != 0 || stderr != "" || decodeErr != nil || summary.Sync.Status != "uncomparable" || len(summary.Files) != 1 || summary.Files[0].Path != "base.txt" {
		t.Errorf("uncomparable target lost worktree diff: status=%d stdout=%s stderr=%s err=%v", status, output, stderr, decodeErr)
	}
	if after := snapshotBranchCommitRangeCLIRepo(t, repo); after != before {
		t.Errorf("review mutated repository: before %+v, after %+v", before, after)
	}
	if afterRefs := branchCleanupCLIGit(t, repo, "for-each-ref", "--format=%(refname) %(objectname)"); afterRefs != beforeRefs {
		t.Errorf("review changed local or remote-tracking refs: before %s, after %s", beforeRefs, afterRefs)
	}
	if content, err := os.ReadFile(fetchHead); err != nil || string(content) != "unchanged local snapshot\n" {
		t.Errorf("review changed FETCH_HEAD: content=%q err=%v", content, err)
	}
}
