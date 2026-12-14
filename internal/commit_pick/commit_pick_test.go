package commit_pick

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPickAppliesCommitToSelectedWorktree(t *testing.T) {
	repo, target := newPickRepo(t, false)
	rootHash := strings.TrimSpace(gitTest(t, repo, "rev-parse", "main"))
	rootFiles, err := commitFiles(repo, rootHash)
	if err != nil || len(rootFiles) != 1 || rootFiles[0].Path != "base.txt" {
		t.Fatalf("根提交文件列表不正确：%+v，错误：%v", rootFiles, err)
	}
	commits, err := ListCommits(target, "source")
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].Subject != "来源更新" || commits[0].Author != "测试用户" || len(commits[0].Files) != 1 {
		t.Fatalf("来源提交详情不正确：%+v", commits)
	}
	if _, err := Pick(target, "source", commits[0].Hash); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(filepath.Join(target, "source.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "已挑选\n" {
		t.Fatalf("目标工作区内容错误：%q", contents)
	}
	log := gitTest(t, target, "log", "-1", "--format=%s")
	if strings.TrimSpace(log) != "来源更新" {
		t.Fatalf("目标工作区提交记录错误：%q", log)
	}
	if repo == target {
		t.Fatal("测试要求目标工作区与主工作区分离")
	}
}

func TestPickConflictCanContinueOrAbort(t *testing.T) {
	t.Run("继续", func(t *testing.T) {
		_, target := newPickRepo(t, true)
		commits, err := ListCommits(target, "source")
		if err != nil {
			t.Fatal(err)
		}
		result, err := Pick(target, "source", commits[0].Hash)
		if err != nil {
			t.Fatal(err)
		}
		if !result.Conflict || !result.Pending || len(result.ConflictFiles) != 1 || result.ConflictFiles[0] != "story.txt" {
			t.Fatalf("未报告真实冲突：%+v", result)
		}
		if err := os.WriteFile(filepath.Join(target, "story.txt"), []byte("已解决\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitTest(t, target, "add", "story.txt")
		continued, err := Continue(target)
		if err != nil {
			t.Fatal(err)
		}
		if !continued.Applied || continued.Pending {
			t.Fatalf("继续 cherry-pick 失败：%+v", continued)
		}
		if got := strings.TrimSpace(gitTest(t, target, "status", "--porcelain")); got != "" {
			t.Fatalf("继续后工作区应干净，实际状态：%s", got)
		}
		if got, _ := os.ReadFile(filepath.Join(target, "story.txt")); string(got) != "已解决\n" {
			t.Fatalf("继续后冲突解决内容丢失：%q", got)
		}
	})

	t.Run("放弃", func(t *testing.T) {
		_, target := newPickRepo(t, true)
		commits, err := ListCommits(target, "source")
		if err != nil {
			t.Fatal(err)
		}
		result, err := Pick(target, "source", commits[0].Hash)
		if err != nil || !result.Conflict {
			t.Fatalf("应产生冲突，结果=%+v 错误=%v", result, err)
		}
		aborted, err := Abort(target)
		if err != nil {
			t.Fatal(err)
		}
		if !aborted.Aborted || aborted.Pending {
			t.Fatalf("放弃 cherry-pick 失败：%+v", aborted)
		}
		if got := strings.TrimSpace(gitTest(t, target, "status", "--porcelain")); got != "" {
			t.Fatalf("放弃后工作区应干净，实际状态：%s", got)
		}
		if got, _ := os.ReadFile(filepath.Join(target, "story.txt")); string(got) != "目标版本\n" {
			t.Fatalf("放弃后目标文件未恢复：%q", got)
		}
	})
}

func TestStatusOnConflictDoesNotRefreshIndex(t *testing.T) {
	repo, target := newPickRepo(t, true)
	commits, err := ListCommits(target, "source")
	if err != nil {
		t.Fatal(err)
	}
	picked, err := Pick(target, "source", commits[0].Hash)
	if err != nil || !picked.Conflict {
		t.Fatalf("应产生冲突，结果=%+v 错误=%v", picked, err)
	}

	stablePath := filepath.Join(target, "stable.txt")
	staleFileTime := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stablePath, staleFileTime, staleFileTime); err != nil {
		t.Fatal(err)
	}
	indexPath := strings.TrimSpace(gitTest(t, target, "rev-parse", "--git-path", "index"))
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(target, indexPath)
	}
	staleIndexTime := time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(indexPath, staleIndexTime, staleIndexTime); err != nil {
		t.Fatal(err)
	}
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	indexInfoBefore, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	status, err := Status(target)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Conflict || !status.Pending || status.Operation != "cherry-pick" || len(status.ConflictFiles) != 1 || status.ConflictFiles[0] != "story.txt" {
		t.Fatalf("冲突状态报告不正确：%+v", status)
	}
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	indexInfoAfter, err := os.Stat(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(indexAfter) != string(indexBefore) || !indexInfoAfter.ModTime().Equal(indexInfoBefore.ModTime()) {
		t.Fatal("读取冲突状态刷新了 Git 索引")
	}
	if repo == target {
		t.Fatal("测试要求目标工作区与主工作区分离")
	}
}

func newPickRepo(t *testing.T, conflict bool) (string, string) {
	t.Helper()
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	target := filepath.Join(base, "target")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "init", "-b", "main")
	gitTest(t, repo, "config", "user.name", "测试用户")
	gitTest(t, repo, "config", "user.email", "test@example.invalid")
	if conflict {
		if err := os.WriteFile(filepath.Join(repo, "story.txt"), []byte("共同内容\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "stable.txt"), []byte("未冲突文件\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("基础\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-m", "基础提交")
	gitTest(t, repo, "switch", "-c", "source")
	if conflict {
		if err := os.WriteFile(filepath.Join(repo, "story.txt"), []byte("来源版本\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(filepath.Join(repo, "source.txt"), []byte("已挑选\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-m", "来源更新")
	gitTest(t, repo, "switch", "main")
	gitTest(t, repo, "worktree", "add", "-b", "target", target, "main")
	if conflict {
		if err := os.WriteFile(filepath.Join(target, "story.txt"), []byte("目标版本\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitTest(t, target, "add", "story.txt")
		gitTest(t, target, "commit", "-m", "目标更新")
	}
	return repo, target
}

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s 失败：%v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}
