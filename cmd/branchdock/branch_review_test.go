package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_review"
)

func TestBranchReviewCommandScopesAndAliases(t *testing.T) {
	repo := newBranchCommitRangeRepo(t)
	writeBranchCommitRangeFile(t, repo, "root.txt", "worktree\n")
	writeBranchCommitRangeFile(t, repo, "staged.go", "package staged\n")
	gitForBranchCommitRangeTest(t, repo, "add", "staged.go")
	fetchHead := filepath.Join(repo, ".git", "FETCH_HEAD")
	if err := os.WriteFile(fetchHead, []byte("未执行 fetch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotBranchCommitRangeRepo(t, repo)

	var stdout, stderr bytes.Buffer
	if err := run([]string{"branch-review", "--repo", repo, "--base", "base"}, &stdout, &stderr); err != nil || stderr.Len() != 0 {
		t.Fatalf("branch-review text failed: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	for _, expected := range []string{
		"当前分支：target", "基准分支：base", "比较范围：committed（已提交，base...HEAD）",
		"文件变化：2 个，+2 / -0", "target-one.txt（类型：文档；+1 / -0）", "target-two.txt",
		"同步比较：target → base", "同步状态：已分叉（diverged）", "领先/落后：2 / 1 个提交（当前相对目标）",
		"同步依据：仅基于本地 Git；未执行 fetch，远端状态未知。",
		"只读审阅：不 fetch、不切换分支、不修改仓库。",
		"以下命令分别供手动复制，本次均未执行；fetch、merge 等操作可能修改仓库",
		"可复制命令：branchdock branch-review --repo " + shellQuote(repo) + " --base " + shellQuote("base") + " --scope committed",
	} {
		if !strings.Contains(stdout.String(), expected) {
			t.Errorf("branch-review text omits %q: %s", expected, stdout.String())
		}
	}
	for _, unexpected := range []string{"base.txt", "root.txt", "staged.go", "untracked.txt"} {
		if strings.Contains(stdout.String(), unexpected) {
			t.Errorf("committed output includes base-only or uncommitted file %q: %s", unexpected, stdout.String())
		}
	}

	for _, repoFlag := range []string{"--repo", "--root", "--path"} {
		for _, scope := range []branch_review.Scope{branch_review.ScopeCommitted, branch_review.ScopeUncommitted} {
			t.Run(repoFlag+"/"+string(scope), func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				err := run([]string{"branch-review", repoFlag, repo, "--base", "base", "--scope", string(scope), "--json"}, &stdout, &stderr)
				if err != nil || stderr.Len() != 0 {
					t.Fatalf("branch-review JSON failed: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
				}
				var summary branch_review.Summary
				if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
					t.Fatalf("decode pure JSON: %v; output=%s", err, stdout.String())
				}
				if summary.Base != "base" || summary.Head != "target" || summary.Scope != scope {
					t.Errorf("unexpected branch-review identity: %+v", summary)
				}
				if summary.Sync.Current != "target" || summary.Sync.Target != "base" || summary.Sync.Status != "diverged" || summary.Sync.Ahead != 2 || summary.Sync.Behind != 1 {
					t.Errorf("unexpected synchronization object: %+v", summary.Sync)
				}
				expectedPaths := "target-one.txt,target-two.txt"
				expectedAdditions, expectedDeletions := 2, 0
				if scope == branch_review.ScopeUncommitted {
					expectedPaths = "root.txt,staged.go,untracked.txt"
					expectedAdditions, expectedDeletions = 3, 1
				}
				paths := make([]string, 0, len(summary.Files))
				for _, file := range summary.Files {
					paths = append(paths, file.Path)
					if file.Diff == "" {
						t.Errorf("JSON omits file diff: %+v", file)
					}
				}
				if strings.Join(paths, ",") != expectedPaths || summary.Additions != expectedAdditions || summary.Deletions != expectedDeletions {
					t.Errorf("scope %s returned unexpected files or counts: %+v", scope, summary)
				}
			})
		}
	}
	if after := snapshotBranchCommitRangeRepo(t, repo); after != before {
		t.Errorf("branch-review mutated repository state: before %+v, after %+v", before, after)
	}
	if content, err := os.ReadFile(fetchHead); err != nil || string(content) != "未执行 fetch\n" {
		t.Errorf("branch-review changed FETCH_HEAD: content=%q err=%v", content, err)
	}
}

func TestBranchReviewCommandHelpArgumentsAndEmptyChanges(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run([]string{"--help"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "branch-review") {
		t.Fatalf("top-level help omits branch-review: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	err = run([]string{"branch-review", "--help"}, &stdout, &stderr)
	help := stdout.String() + stderr.String()
	if err != nil || !strings.Contains(help, "远端状态未知") || !strings.Contains(help, "不含已提交改动") || !strings.Contains(help, "远程跟踪引用") || !strings.Contains(help, "所选基准") {
		t.Errorf("branch-review help omits scope or local-only semantics: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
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
		stdout.Reset()
		stderr.Reset()
		err := run(append([]string{"branch-review"}, testCase.args...), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), testCase.expected) {
			t.Errorf("arguments %v: err=%v; want %q", testCase.args, err, testCase.expected)
		}
	}
	repo := newBranchCommitRangeRepo(t)
	gitForBranchCommitRangeTest(t, repo, "clean", "-f", "--", "untracked.txt")
	for _, scope := range []string{"committed", "uncommitted"} {
		stdout.Reset()
		stderr.Reset()
		err := run([]string{"branch-review", "--repo", repo, "--base", "target", "--scope", scope}, &stdout, &stderr)
		if err != nil || stderr.Len() != 0 || !strings.Contains(stdout.String(), "文件清单：无文件变化。") {
			t.Errorf("empty %s scope: err=%v stdout=%s stderr=%s", scope, err, stdout.String(), stderr.String())
		}
		if scope == "uncommitted" && !strings.Contains(stdout.String(), "不含已提交改动") {
			t.Errorf("uncommitted text omits scope semantics: %s", stdout.String())
		}
		stdout.Reset()
		stderr.Reset()
		err = run([]string{"branch-review", "--repo", repo, "--base", "target", "--scope", scope, "--json"}, &stdout, &stderr)
		var summary branch_review.Summary
		decodeErr := json.Unmarshal(stdout.Bytes(), &summary)
		if err != nil || decodeErr != nil || stderr.Len() != 0 || summary.Files == nil || len(summary.Files) != 0 {
			t.Errorf("empty %s JSON: err=%v decodeErr=%v stdout=%s stderr=%s", scope, err, decodeErr, stdout.String(), stderr.String())
		}
	}
}

func TestBranchReviewCommandSelectedTargetSyncStates(t *testing.T) {
	repo := newBranchCommitRangeRepo(t)
	gitForBranchCommitRangeTest(t, repo, "branch", "--set-upstream-to=main", "target")
	for _, branch := range []struct {
		name   string
		parent string
	}{
		{name: "review/future", parent: "target"},
		{name: "review/unrelated"},
	} {
		args := []string{"commit-tree", "HEAD^{tree}", "-m", branch.name}
		if branch.parent != "" {
			args = append(args, "-p", branch.parent)
		}
		oid := strings.TrimSpace(gitForBranchCommitRangeTest(t, repo, args...))
		gitForBranchCommitRangeTest(t, repo, "update-ref", "refs/heads/"+branch.name, oid)
	}
	gitForBranchCommitRangeTest(t, repo, "remote", "add", "origin", "https://example.invalid/review.git")
	gitForBranchCommitRangeTest(t, repo, "update-ref", "refs/remotes/origin/main", "review/future")
	gitForBranchCommitRangeTest(t, repo, "update-ref", "refs/remotes/lost/main", "target")
	writeBranchCommitRangeFile(t, repo, "root.txt", "dirty worktree\n")
	fetchHead := filepath.Join(repo, ".git", "FETCH_HEAD")
	if err := os.WriteFile(fetchHead, []byte("unchanged local snapshot\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotBranchCommitRangeRepo(t, repo)
	beforeRefs := gitForBranchCommitRangeTest(t, repo, "for-each-ref", "--format=%(refname) %(objectname)")

	for _, testCase := range []struct {
		name   string
		target string
		status string
		label  string
		reason string
		ahead  int
		behind int
	}{
		{name: "synced", target: "target", status: "synced", label: "已同步"},
		{name: "ahead", target: "main", status: "ahead", label: "领先", ahead: 2},
		{name: "behind", target: "review/future", status: "behind", label: "落后", behind: 1},
		{name: "diverged", target: "base", status: "diverged", label: "已分叉", ahead: 2, behind: 1},
		{name: "remote", target: "origin/main", status: "behind", label: "落后", behind: 1},
		{name: "remote-full-ref", target: "refs/remotes/origin/main", status: "behind", label: "落后", behind: 1},
		{name: "missing-target", target: "missing", status: "uncomparable", label: "不可比较", reason: "missing_target"},
		{name: "missing-remote", target: "lost/main", status: "uncomparable", label: "不可比较", reason: "missing_remote"},
		{name: "missing-remote-ref", target: "origin/missing", status: "uncomparable", label: "不可比较", reason: "missing_target"},
		{name: "unrelated", target: "review/unrelated", status: "uncomparable", label: "不可比较", reason: "unrelated_histories"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			args := []string{"branch-review", "--repo", repo, "--base", testCase.target}
			var stdout, stderr bytes.Buffer
			if err := run(args, &stdout, &stderr); err != nil || stderr.Len() != 0 {
				t.Fatalf("text failed: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
			}
			text := stdout.String()
			stdout.Reset()
			if err := run(append(args, "--json"), &stdout, &stderr); err != nil || stderr.Len() != 0 {
				t.Fatalf("JSON failed: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
			}
			var summary branch_review.Summary
			if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
				t.Fatalf("decode pure JSON: %v; output=%s", err, stdout.String())
			}
			if summary.Base != testCase.target || summary.Sync.Current != "target" || summary.Sync.Target != testCase.target || summary.Sync.Status != testCase.status || summary.Sync.Reason != testCase.reason || summary.Sync.Ahead != testCase.ahead || summary.Sync.Behind != testCase.behind {
				t.Errorf("selected-target synchronization = %+v, want %+v", summary.Sync, testCase)
			}
			for _, expected := range []string{
				"同步比较：target → " + testCase.target,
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
	var stdout, stderr bytes.Buffer
	err := run([]string{"branch-review", "--repo", repo, "--base", "missing", "--scope", "uncommitted", "--json"}, &stdout, &stderr)
	var summary branch_review.Summary
	decodeErr := json.Unmarshal(stdout.Bytes(), &summary)
	if err != nil || stderr.Len() != 0 || decodeErr != nil || summary.Sync.Status != "uncomparable" || len(summary.Files) != 2 || summary.Files[0].Path != "root.txt" || summary.Files[1].Path != "untracked.txt" {
		t.Errorf("uncomparable target lost worktree diff: err=%v stdout=%s stderr=%s decodeErr=%v", err, stdout.String(), stderr.String(), decodeErr)
	}
	if after := snapshotBranchCommitRangeRepo(t, repo); after != before {
		t.Errorf("review mutated repository: before %+v, after %+v", before, after)
	}
	if afterRefs := gitForBranchCommitRangeTest(t, repo, "for-each-ref", "--format=%(refname) %(objectname)"); afterRefs != beforeRefs {
		t.Errorf("review changed local or remote-tracking refs: before %s, after %s", beforeRefs, afterRefs)
	}
	if content, err := os.ReadFile(fetchHead); err != nil || string(content) != "unchanged local snapshot\n" {
		t.Errorf("review changed FETCH_HEAD: content=%q err=%v", content, err)
	}
}
