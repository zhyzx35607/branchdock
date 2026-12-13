package patch_equivalence

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareDetectsEquivalentPatchWithDifferentHash(t *testing.T) {
	repo := newCompareRepo(t)
	gitTest(t, repo, "switch", "-c", "source")
	writeFile(t, repo, "change.txt", "same patch\n")
	gitTest(t, repo, "add", "change.txt")
	gitTest(t, repo, "commit", "-m", "来源改动")
	sourceHash := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))

	gitTest(t, repo, "switch", "main")
	gitTest(t, repo, "switch", "-c", "target")
	gitTest(t, repo, "cherry-pick", "-x", sourceHash)
	targetHash := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))
	if sourceHash == targetHash {
		t.Fatal("测试要求 cherry-pick 后的提交编号不同")
	}

	result, err := Compare(repo, "source", "refs/heads/target")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Commits) != 1 || result.Commits[0].Hash != sourceHash {
		t.Fatalf("来源提交列表错误：%+v", result.Commits)
	}
	if result.Commits[0].Status != StatusEquivalent || result.EquivalentCount != 1 || result.PendingCount != 0 || result.UncertainCount != 0 {
		t.Fatalf("未识别不同 SHA 的等价补丁：%+v", result)
	}
	if !strings.Contains(result.Commits[0].DiffPreview, "+same patch") {
		t.Fatalf("未返回提交差异预览：%q", result.Commits[0].DiffPreview)
	}
}

func TestCompareMarksIndependentCommitPending(t *testing.T) {
	repo := newCompareRepo(t)
	gitTest(t, repo, "switch", "-c", "source")
	writeFile(t, repo, "source.txt", "source only\n")
	gitTest(t, repo, "add", "source.txt")
	gitTest(t, repo, "commit", "-m", "独立来源改动")

	result, err := Compare(repo, "source", "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Commits) != 1 || result.Commits[0].Status != StatusPending || result.PendingCount != 1 {
		t.Fatalf("独立提交应标记为待应用：%+v", result)
	}
}

func TestCompareMarksMergeCommitUncertain(t *testing.T) {
	repo := newCompareRepo(t)
	gitTest(t, repo, "switch", "-c", "target")
	writeFile(t, repo, "target.txt", "target change\n")
	gitTest(t, repo, "add", "target.txt")
	gitTest(t, repo, "commit", "-m", "目标改动")

	gitTest(t, repo, "switch", "main")
	gitTest(t, repo, "switch", "-c", "source")
	writeFile(t, repo, "source.txt", "source change\n")
	gitTest(t, repo, "add", "source.txt")
	gitTest(t, repo, "commit", "-m", "来源改动")
	gitTest(t, repo, "merge", "--no-ff", "target", "-m", "合并目标分支")
	mergeHash := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))

	result, err := Compare(repo, "source", "target")
	if err != nil {
		t.Fatal(err)
	}
	var merge *Commit
	for i := range result.Commits {
		if result.Commits[i].Hash == mergeHash {
			merge = &result.Commits[i]
			break
		}
	}
	if merge == nil || merge.Status != StatusUncertain || result.UncertainCount != 1 {
		t.Fatalf("合并提交应标记为不确定：%+v", result)
	}
}

func TestCompareReverseAndNoDifferences(t *testing.T) {
	repo := newCompareRepo(t)
	gitTest(t, repo, "switch", "-c", "source")
	writeFile(t, repo, "change.txt", "shared patch\n")
	gitTest(t, repo, "add", "change.txt")
	gitTest(t, repo, "commit", "-m", "来源改动")
	sourceHash := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))

	gitTest(t, repo, "switch", "main")
	gitTest(t, repo, "switch", "-c", "target")
	gitTest(t, repo, "cherry-pick", "-x", sourceHash)

	reverse, err := Compare(repo, "target", "source")
	if err != nil {
		t.Fatal(err)
	}
	if len(reverse.Commits) != 1 || reverse.Commits[0].Status != StatusEquivalent || reverse.EquivalentCount != 1 {
		t.Fatalf("反向比较应识别等价补丁：%+v", reverse)
	}

	unchanged, err := Compare(repo, "main", "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(unchanged.Commits) != 0 || unchanged.PendingCount != 0 || unchanged.EquivalentCount != 0 || unchanged.UncertainCount != 0 {
		t.Fatalf("无差异比较应返回空结果：%+v", unchanged)
	}
}

func TestCompareDoesNotModifyRepositoryAndRejectsNonLocalRef(t *testing.T) {
	repo := newCompareRepo(t)
	gitTest(t, repo, "switch", "-c", "source")
	writeFile(t, repo, "source.txt", "source\n")
	gitTest(t, repo, "add", "source.txt")
	gitTest(t, repo, "commit", "-m", "来源改动")
	gitTest(t, repo, "switch", "main")
	writeFile(t, repo, "uncommitted.txt", "keep me\n")
	beforeHead := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))
	beforeStatus := gitTest(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")

	if _, err := Compare(repo, "source", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := Compare(repo, "source", "refs/remotes/origin/main"); err == nil {
		t.Fatal("应拒绝远程引用")
	}
	afterHead := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))
	afterStatus := gitTest(t, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if beforeHead != afterHead || beforeStatus != afterStatus {
		t.Fatalf("比较操作修改了仓库状态：HEAD %s -> %s，status %q -> %q", beforeHead, afterHead, beforeStatus, afterStatus)
	}
}

func newCompareRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "init", "-b", "main")
	gitTest(t, repo, "config", "user.name", "测试用户")
	gitTest(t, repo, "config", "user.email", "test@example.invalid")
	writeFile(t, repo, "base.txt", "base\n")
	gitTest(t, repo, "add", "base.txt")
	gitTest(t, repo, "commit", "-m", "基础提交")
	return repo
}

func writeFile(t *testing.T, directory, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitTest(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s 失败：%v\n%s", strings.Join(args, " "), err, output)
	}
	return string(output)
}
