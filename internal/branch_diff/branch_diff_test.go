package branch_diff_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
)

func TestCompareProducesApplyableThreeDotBinaryPatch(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "text.txt", "before\n")
	write(t, repo, "deleted.txt", "remove me\n")
	write(t, repo, "rename-old.txt", "renamed content\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "基准提交")
	mergeBase := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	git(t, repo, "switch", "-q", "-c", "feature")
	write(t, repo, "text.txt", "after\n")
	write(t, repo, "added.txt", "new file\n")
	writeBytes(t, repo, "binary.dat", []byte{0x00, 0x10, 0x80, 0xff, 0x01})
	git(t, repo, "mv", "rename-old.txt", "rename-new.txt")
	if err := os.Remove(filepath.Join(repo, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "功能分支变更")
	git(t, repo, "switch", "-q", "main")
	write(t, repo, "local-staged.txt", "staged version\n")
	git(t, repo, "add", "local-staged.txt")
	write(t, repo, "local-staged.txt", "unstaged version\n")
	write(t, repo, "local-untracked.txt", "untracked worktree data\n")
	before := snapshotRepository(t, repo)

	result, err := branch_diff.Compare(repo, "main", "refs/heads/feature")
	if err != nil {
		t.Fatal(err)
	}
	if result.Base != "main" || result.Target != "feature" || result.MergeBase != mergeBase {
		t.Fatalf("branch identity or merge base incorrect: %+v", result)
	}
	if result.Commits != 1 || result.Empty || result.Conflicted {
		t.Fatalf("summary incorrect: %+v", result)
	}
	if len(result.BaseCommits) != 0 || len(result.TargetCommits) != 1 || result.TargetCommits[0].Subject != "功能分支变更" {
		t.Fatalf("commit lists = base:%+v target:%+v, want one target commit", result.BaseCommits, result.TargetCommits)
	}
	if result.Insertions != 2 || result.Deletions != 2 {
		t.Fatalf("total line counts = +%d -%d, want +2 -2", result.Insertions, result.Deletions)
	}
	files := make(map[string]branch_diff.FileStat, len(result.Files))
	for _, file := range result.Files {
		files[file.Path] = file
	}
	assertFile(t, files, "added.txt", "新增", 1, 0, false)
	assertFile(t, files, "binary.dat", "新增", 0, 0, true)
	assertFile(t, files, "deleted.txt", "删除", 0, 1, false)
	assertFile(t, files, "rename-new.txt", "重命名", 0, 0, false)
	assertFile(t, files, "text.txt", "修改", 1, 1, false)
	if !strings.Contains(result.Patch, "GIT binary patch") {
		t.Fatalf("patch does not include the binary payload: %q", result.Patch)
	}
	applyCheck(t, repo, result.Patch)
	assertRepositoryUnchanged(t, repo, before)
}

func TestCompareRefsUsesExactCommitEndpointsAndKeepsRepositoryUnchanged(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "shared.txt", "root\n")
	write(t, repo, "目录/旧名.txt", "保留重命名内容\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "根提交")
	rootOID := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))

	git(t, repo, "switch", "-q", "-c", "base")
	write(t, repo, "shared.txt", "基准侧\n")
	write(t, repo, "base-only.txt", "仅基准侧\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "基准端点")
	baseOID := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))

	git(t, repo, "switch", "-q", "--detach", rootOID)
	git(t, repo, "switch", "-q", "-c", "target")
	write(t, repo, "shared.txt", "目标侧\n")
	git(t, repo, "mv", "目录/旧名.txt", "目录/新名.txt")
	writeBytes(t, repo, "binary.dat", []byte{0x00, 0x10, 0x80, 0xff})
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "目标端点")
	targetOID := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	git(t, repo, "tag", "release/测试", targetOID)

	git(t, repo, "switch", "-q", "base")
	write(t, repo, "staged-local.txt", "暂存版本\n")
	git(t, repo, "add", "staged-local.txt")
	write(t, repo, "staged-local.txt", "未暂存版本\n")
	write(t, repo, "untracked-local.txt", "未跟踪内容\n")
	before := snapshotRepository(t, repo)

	result, err := branch_diff.CompareRefs(repo, baseOID, "refs/tags/release/测试")
	if err != nil {
		t.Fatal(err)
	}
	if result.ComparisonMode != branch_diff.ComparisonModeExactEndpoints || result.ComparisonRange != baseOID+"..refs/tags/release/测试" {
		t.Fatalf("comparison metadata = mode %q, range %q", result.ComparisonMode, result.ComparisonRange)
	}
	if !result.ReadOnly || result.UncommittedChangesIncluded || result.MergeBase != "" || result.Commits != 0 || len(result.BaseCommits) != 0 || len(result.TargetCommits) != 0 {
		t.Fatalf("endpoint comparison metadata incorrect: %+v", result)
	}
	if result.Conflicted || len(result.ConflictFiles) != 0 {
		t.Fatalf("endpoint comparison unexpectedly ran a merge preview: %+v", result)
	}
	files := make(map[string]branch_diff.FileStat, len(result.Files))
	for _, file := range result.Files {
		files[file.Path] = file
	}
	assertFile(t, files, "shared.txt", "修改", 1, 1, false)
	assertFile(t, files, "base-only.txt", "删除", 0, 1, false)
	assertFile(t, files, "binary.dat", "新增", 0, 0, true)
	renamed, ok := files["目录/新名.txt"]
	if !ok || renamed.Status != "重命名" || renamed.OldPath != "目录/旧名.txt" {
		t.Fatalf("Chinese rename stats = %+v, want original path preserved", renamed)
	}
	if result.Insertions != 1 || result.Deletions != 2 || result.Empty || !strings.Contains(result.Patch, "GIT binary patch") {
		t.Fatalf("endpoint diff summary or binary patch incorrect: %+v", result)
	}
	filePatch, err := result.FilePatch(repo, "目录/旧名.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filePatch, "rename from ") || !strings.Contains(filePatch, "rename to ") {
		t.Fatalf("rename file patch = %q, want both endpoint paths", filePatch)
	}
	assertRepositoryUnchanged(t, repo, before)

	empty, err := branch_diff.CompareRefs(repo, baseOID, baseOID)
	if err != nil {
		t.Fatal(err)
	}
	if !empty.Empty || len(empty.Files) != 0 || empty.Patch != "" || empty.Insertions != 0 || empty.Deletions != 0 {
		t.Fatalf("identical endpoints should produce an empty diff: %+v", empty)
	}
}

func TestCompareRefsRejectsRefsThatDoNotResolveToCommits(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "file.txt", "内容\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "初始提交")

	for _, ref := range []string{"", "missing", "HEAD:file.txt", " refs/heads/main"} {
		t.Run(ref, func(t *testing.T) {
			if _, err := branch_diff.CompareRefs(repo, ref, "HEAD"); err == nil {
				t.Fatalf("CompareRefs(%q, HEAD) succeeded, want invalid-ref error", ref)
			}
		})
	}
}

func TestCompareReportsMergeConflictsWithoutWorktreeChanges(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "shared.txt", "common\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "基准提交")
	git(t, repo, "switch", "-q", "-c", "feature")
	write(t, repo, "shared.txt", "feature side\n")
	git(t, repo, "commit", "-qam", "功能分支修改")
	git(t, repo, "switch", "-q", "main")
	write(t, repo, "shared.txt", "base side\n")
	git(t, repo, "commit", "-qam", "基准分支修改")
	write(t, repo, "local-untracked.txt", "untracked worktree data\n")
	before := snapshotRepository(t, repo)

	result, err := branch_diff.Compare(repo, "main", "feature")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Conflicted || len(result.ConflictFiles) != 1 || result.ConflictFiles[0] != "shared.txt" {
		t.Fatalf("conflicts = %v (conflicted=%t), want shared.txt", result.ConflictFiles, result.Conflicted)
	}
	if len(result.BaseCommits) != 1 || result.BaseCommits[0].Subject != "基准分支修改" || len(result.TargetCommits) != 1 || result.TargetCommits[0].Subject != "功能分支修改" {
		t.Fatalf("diverged commit lists = base:%+v target:%+v, want one commit on each side", result.BaseCommits, result.TargetCommits)
	}
	assertRepositoryUnchanged(t, repo, before)
}

func TestCompareThreeDotDiffMatchesGitInBothDirections(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "shared.txt", "common\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "common base")
	git(t, repo, "switch", "-q", "-c", "feature")
	write(t, repo, "feature.txt", "feature side\n")
	git(t, repo, "add", "feature.txt")
	git(t, repo, "commit", "-q", "-m", "feature change")
	git(t, repo, "switch", "-q", "main")
	write(t, repo, "main.txt", "main side\n")
	git(t, repo, "add", "main.txt")
	git(t, repo, "commit", "-q", "-m", "main change")

	for _, testCase := range []struct {
		base   string
		target string
		path   string
	}{
		{base: "main", target: "feature", path: "feature.txt"},
		{base: "feature", target: "main", path: "main.txt"},
	} {
		t.Run(testCase.base+"..."+testCase.target, func(t *testing.T) {
			result, err := branch_diff.Compare(repo, testCase.base, testCase.target)
			if err != nil {
				t.Fatal(err)
			}
			if result.ComparisonRange != testCase.base+"..."+testCase.target || len(result.Files) != 1 || result.Files[0].Path != testCase.path {
				t.Fatalf("comparison = range %q, files %+v, want only %q", result.ComparisonRange, result.Files, testCase.path)
			}

			wantPatch := git(t, repo, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--binary", "-M", testCase.base+"..."+testCase.target)
			if result.Patch != wantPatch {
				t.Errorf("three-dot patch differs from Git for %s...%s:\ngot:\n%s\nwant:\n%s", testCase.base, testCase.target, result.Patch, wantPatch)
			}
		})
	}
}

func TestCompareEmptyWhenTargetIsBehindBase(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "base.txt", "base\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "基准提交")
	git(t, repo, "switch", "-q", "-c", "feature")
	write(t, repo, "feature.txt", "feature\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "功能分支提交")
	git(t, repo, "switch", "-q", "main")
	git(t, repo, "merge", "-q", "--ff-only", "feature")

	result, err := branch_diff.Compare(repo, "main", "feature")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Empty || len(result.Files) != 0 || result.Patch != "" || result.Commits != 0 {
		t.Fatalf("comparison should be empty when target is behind base: %+v", result)
	}
}

func TestCompareRejectsNonLocalOrInvalidBranchRefs(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "base.txt", "base\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "基准提交")
	git(t, repo, "branch", "feature")

	for _, invalid := range []string{"", "refs/remotes/origin/main", "missing", "bad name"} {
		t.Run(invalid, func(t *testing.T) {
			if _, err := branch_diff.Compare(repo, "main", invalid); err == nil {
				t.Fatalf("Compare(%q) succeeded, want invalid branch error", invalid)
			}
		})
	}
}

func TestCompareUsesTargetSnapshotAttributes(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "shared.txt", "before\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "基准提交")
	git(t, repo, "switch", "-q", "-c", "feature")
	write(t, repo, "shared.txt", "after\n")
	git(t, repo, "commit", "-qam", "功能分支修改")
	git(t, repo, "switch", "-q", "main")
	write(t, repo, ".gitattributes", "*.txt binary\n")

	result, err := branch_diff.Compare(repo, "main", "feature")
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]branch_diff.FileStat, len(result.Files))
	for _, file := range result.Files {
		files[file.Path] = file
	}
	assertFile(t, files, "shared.txt", "修改", 1, 1, false)
	if !strings.Contains(result.Patch, "+after") || strings.Contains(result.Patch, "GIT binary patch") {
		t.Fatalf("patch used dirty worktree attributes instead of the target snapshot: %q", result.Patch)
	}

	write(t, repo, ".gitattributes", "*.txt -diff\n")
	filePatch, err := result.FilePatch(repo, "shared.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(filePatch, "+after") || strings.Contains(filePatch, "GIT binary patch") {
		t.Fatalf("file patch changed after worktree attributes changed: %q", filePatch)
	}
}

func TestCompareReportsMissingCommonBaseInChinese(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "main.txt", "main\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "主分支提交")
	git(t, repo, "switch", "--orphan", "unrelated")
	write(t, repo, "unrelated.txt", "unrelated\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "无关历史提交")

	_, err := branch_diff.Compare(repo, "main", "unrelated")
	if err == nil || !strings.Contains(err.Error(), "没有共同基线") {
		t.Fatalf("Compare error = %v, want a clear missing-common-base message", err)
	}
}

func TestCompareAndFilePatchKeepResolvedCommitSnapshot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test Git wrapper requires a POSIX shell")
	}
	repo := initRepo(t)
	write(t, repo, "shared.txt", "common\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "base")
	git(t, repo, "switch", "-q", "-c", "feature")
	write(t, repo, "shared.txt", "feature side\n")
	git(t, repo, "commit", "-qam", "feature snapshot")
	git(t, repo, "branch", "future")
	write(t, repo, "shared.txt", "base side\n")
	git(t, repo, "commit", "-qam", "moved feature snapshot")
	movedOID := strings.TrimSpace(git(t, repo, "rev-parse", "feature"))
	originalOID := strings.TrimSpace(git(t, repo, "rev-parse", "future"))
	git(t, repo, "switch", "-q", "main")
	git(t, repo, "branch", "-f", "feature", originalOID)
	write(t, repo, "shared.txt", "base side\n")
	git(t, repo, "commit", "-qam", "base snapshot")

	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	wrapperDir := t.TempDir()
	marker := filepath.Join(wrapperDir, "updated")
	wrapper := filepath.Join(wrapperDir, "git")
	contents := "#!/bin/sh\n" +
		"if [ \"$1\" = \"-C\" ] && [ \"$2\" = \"$BRANCH_DIFF_TEST_REPO\" ]; then\n" +
		"  for argument in \"$@\"; do\n" +
		"    if [ \"$argument\" = \"--binary\" ] && [ ! -e \"$BRANCH_DIFF_TEST_MARKER\" ]; then\n" +
		"      \"$BRANCH_DIFF_TEST_REAL_GIT\" -C \"$BRANCH_DIFF_TEST_REPO\" update-ref refs/heads/feature \"$BRANCH_DIFF_TEST_MOVED_OID\" || exit 1\n" +
		"      : > \"$BRANCH_DIFF_TEST_MARKER\"\n" +
		"      break\n" +
		"    fi\n" +
		"  done\n" +
		"fi\n" +
		"exec \"$BRANCH_DIFF_TEST_REAL_GIT\" \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(contents), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BRANCH_DIFF_TEST_REPO", repo)
	t.Setenv("BRANCH_DIFF_TEST_REAL_GIT", gitPath)
	t.Setenv("BRANCH_DIFF_TEST_MOVED_OID", movedOID)
	t.Setenv("BRANCH_DIFF_TEST_MARKER", marker)
	t.Setenv("PATH", wrapperDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	result, err := branch_diff.Compare(repo, "main", "feature")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Conflicted || !reflect.DeepEqual(result.ConflictFiles, []string{"shared.txt"}) {
		t.Fatalf("comparison did not preview the original feature commit: conflicted=%t files=%v", result.Conflicted, result.ConflictFiles)
	}
	if len(result.TargetCommits) != 1 || result.TargetCommits[0].Subject != "feature snapshot" {
		t.Fatalf("comparison commit list did not use the original feature commit: %+v", result.TargetCommits)
	}
	if got := strings.TrimSpace(git(t, repo, "rev-parse", "refs/heads/feature")); got != movedOID {
		t.Fatalf("test did not move feature ref: got %s, want %s", got, movedOID)
	}
	patch, err := result.FilePatch(repo, "shared.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(patch, "+feature side") {
		t.Fatalf("per-file patch did not use the original feature commit: %q", patch)
	}
	if _, err := result.FilePatch(repo, "unrelated.txt"); err == nil {
		t.Fatal("FilePatch accepted a path outside the comparison result")
	}
}

func assertFile(t *testing.T, files map[string]branch_diff.FileStat, path, status string, additions, deletions int, binary bool) {
	t.Helper()
	file, ok := files[path]
	if !ok {
		t.Fatalf("file stats missing %q: %+v", path, files)
	}
	if file.Status != status || file.Additions != additions || file.Deletions != deletions || file.Binary != binary {
		t.Fatalf("file %q stats = %+v, want status=%q +%d -%d binary=%t", path, file, status, additions, deletions, binary)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git(t, repo, "init", "-q", "--initial-branch=main")
	git(t, repo, "config", "user.name", "Branch Diff Test")
	git(t, repo, "config", "user.email", "branch-diff@example.invalid")
	return repo
}

func git(t *testing.T, repo string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", repo}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

func applyCheck(t *testing.T, repo, patch string) {
	t.Helper()
	command := exec.Command("git", "-C", repo, "apply", "--check", "-")
	command.Stdin = strings.NewReader(patch)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git apply --check failed: %v\n%s", err, output)
	}
}

type repositorySnapshot struct {
	head      string
	branchRef string
	refs      string
	index     []byte
	worktree  map[string][]byte
}

func snapshotRepository(t *testing.T, repo string) repositorySnapshot {
	t.Helper()
	indexPath := strings.TrimSpace(git(t, repo, "rev-parse", "--git-path", "index"))
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(repo, indexPath)
	}
	index, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	worktree := make(map[string][]byte)
	err = filepath.WalkDir(repo, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(repo, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		if relative == ".git" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		worktree[relative] = contents
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return repositorySnapshot{
		head:      strings.TrimSpace(git(t, repo, "rev-parse", "HEAD")),
		branchRef: strings.TrimSpace(git(t, repo, "symbolic-ref", "-q", "HEAD")),
		refs:      git(t, repo, "for-each-ref", "--format=%(refname) %(objectname)"),
		index:     index,
		worktree:  worktree,
	}
}

func assertRepositoryUnchanged(t *testing.T, repo string, before repositorySnapshot) {
	t.Helper()
	after := snapshotRepository(t, repo)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("Compare changed repository state:\nbefore: %+v\nafter:  %+v", before, after)
	}
}

func write(t *testing.T, repo, path, content string) {
	t.Helper()
	writeBytes(t, repo, path, []byte(content))
}

func writeBytes(t *testing.T, repo, path string, content []byte) {
	t.Helper()
	fullPath := filepath.Join(repo, path)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
}
