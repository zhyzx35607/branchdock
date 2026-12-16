package merged_branch_cleanup_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/merged_branch_cleanup"
)

func TestListReportsEligibilityAndBranchMetadata(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "switch", "-q", "-c", "feature/merged")
	write(t, repo, "merged.txt", "merged branch\n")
	git(t, repo, "add", "merged.txt")
	git(t, repo, "commit", "-q", "-m", "merged feature")
	git(t, repo, "switch", "-q", "main")
	git(t, repo, "merge", "-q", "--no-ff", "feature/merged", "-m", "merge feature")

	git(t, repo, "switch", "-q", "-c", "feature/unmerged")
	write(t, repo, "unmerged.txt", "unmerged branch\n")
	git(t, repo, "add", "unmerged.txt")
	git(t, repo, "commit", "-q", "-m", "unmerged feature")
	git(t, repo, "switch", "-q", "main")

	branches, err := merged_branch_cleanup.List(repo, "main", merged_branch_cleanup.Options{
		SkipCurrent:   true,
		SkipProtected: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	byName := branchMap(t, branches)

	main := byName["main"]
	if !main.Merged || !main.Current || !main.Protected || main.CanDelete {
		t.Fatalf("main state is incorrect: %+v", main)
	}
	if main.Reason != "不能删除所选目标分支" {
		t.Fatalf("target reason = %q", main.Reason)
	}

	merged := byName["feature/merged"]
	if merged.LastCommit == "" || merged.LastMessage != "merged feature" || merged.CommitTime == "" {
		t.Fatalf("merged branch metadata is incomplete: %+v", merged)
	}
	if !merged.Merged || !merged.CanDelete || merged.HasUnpushedChanges {
		t.Fatalf("merged branch should be eligible: %+v", merged)
	}

	unmerged := byName["feature/unmerged"]
	if unmerged.Merged || unmerged.CanDelete || !unmerged.HasUnpushedChanges || unmerged.Reason != "分支有未合并到目标分支的提交，且未配置上游分支" {
		t.Fatalf("unmerged branch state is incorrect: %+v", unmerged)
	}
}

func TestListPreviewDoesNotMutateGitRefsOrCheckout(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "branch", "feature/merged")
	refsBefore := git(t, repo, "show-ref", "--heads")
	currentBefore := strings.TrimSpace(git(t, repo, "symbolic-ref", "--quiet", "--short", "HEAD"))

	branches, err := merged_branch_cleanup.List(repo, "main", merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !branchMap(t, branches)["feature/merged"].Merged {
		t.Fatal("branch at the selected target should be marked merged")
	}

	if refsAfter := git(t, repo, "show-ref", "--heads"); refsAfter != refsBefore {
		t.Fatalf("List changed local refs:\nbefore:\n%s\nafter:\n%s", refsBefore, refsAfter)
	}
	if currentAfter := strings.TrimSpace(git(t, repo, "symbolic-ref", "--quiet", "--short", "HEAD")); currentAfter != currentBefore {
		t.Fatalf("List changed the current branch from %q to %q", currentBefore, currentAfter)
	}
}

func TestListAndDeleteHandleBranchNameMatchingTag(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "branch", "feature/tagged")
	git(t, repo, "tag", "feature/tagged")

	branches, err := merged_branch_cleanup.List(repo, "main", merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	branch := branchMap(t, branches)["feature/tagged"]
	if !branch.CanDelete {
		t.Fatalf("branch name should be resolved despite a same-named tag: %+v", branch)
	}

	result, err := merged_branch_cleanup.Delete(repo, "main", []string{"feature/tagged"}, merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "feature/tagged" {
		t.Fatalf("same-named branch was not deleted: %+v", result)
	}
	if !branchExists(t, repo, "feature/tagged") {
		if _, err := exec.Command("git", "-C", repo, "show-ref", "--verify", "--quiet", "refs/tags/feature/tagged").CombinedOutput(); err != nil {
			t.Fatal("same-named tag was unexpectedly removed")
		}
	}
}

func TestDeleteRetainsBranchAtObjectIDTarget(t *testing.T) {
	repo := newRepository(t)
	commit := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "switch", "-q", "-c", "work")

	result, err := merged_branch_cleanup.Delete(repo, commit[:len(commit)-1], []string{"main"}, merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Deleted) != 0 || len(result.Skipped) != 1 {
		t.Fatalf("target commit branch should be retained: %+v", result)
	}
	if result.Skipped[0].Reason != "不能删除目标提交对应的分支" {
		t.Fatalf("target commit skip reason = %q", result.Skipped[0].Reason)
	}
	if !branchExists(t, repo, "main") {
		t.Fatal("branch at the selected commit was deleted")
	}
}

func TestDeleteRemovesOnlyMergedBranches(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "switch", "-q", "-c", "delete-me")
	write(t, repo, "merged.txt", "merged\n")
	git(t, repo, "add", "merged.txt")
	git(t, repo, "commit", "-q", "-m", "merged")
	git(t, repo, "switch", "-q", "main")
	git(t, repo, "merge", "-q", "--no-ff", "delete-me", "-m", "merge delete-me")

	git(t, repo, "switch", "-q", "-c", "keep-me")
	write(t, repo, "unmerged.txt", "unmerged\n")
	git(t, repo, "add", "unmerged.txt")
	git(t, repo, "commit", "-q", "-m", "unmerged")
	git(t, repo, "switch", "-q", "main")

	result, err := merged_branch_cleanup.Delete(repo, "main", []string{"delete-me", "keep-me", "missing"}, merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "delete-me" {
		t.Fatalf("deleted branches = %v", result.Deleted)
	}
	if len(result.Skipped) != 2 || result.Skipped[0].Name != "keep-me" || result.Skipped[0].Reason != "分支有未合并到目标分支的提交，且未配置上游分支" || result.Skipped[1].Name != "missing" {
		t.Fatalf("skipped branches = %+v", result.Skipped)
	}
	if branchExists(t, repo, "delete-me") || !branchExists(t, repo, "keep-me") {
		t.Fatal("delete result does not match repository refs")
	}
}

func TestDeleteRechecksMergeEligibilityAfterPreview(t *testing.T) {
	repo := newRepository(t)
	baseCommit := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	git(t, repo, "switch", "-q", "-c", "feature/merged")
	write(t, repo, "merged.txt", "merged\n")
	git(t, repo, "add", "merged.txt")
	git(t, repo, "commit", "-q", "-m", "merged feature")
	git(t, repo, "switch", "-q", "main")
	git(t, repo, "merge", "-q", "--no-ff", "feature/merged", "-m", "merge feature")

	preview, err := merged_branch_cleanup.List(repo, "main", merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !branchMap(t, preview)["feature/merged"].CanDelete {
		t.Fatal("merged branch should be deletable in the initial preview")
	}

	git(t, repo, "reset", "-q", "--hard", baseCommit)
	result, err := merged_branch_cleanup.Delete(repo, "main", []string{"feature/merged"}, merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Deleted) != 0 || len(result.Skipped) != 1 {
		t.Fatalf("stale preview candidate should be skipped: %+v", result)
	}
	if result.Skipped[0].Name != "feature/merged" || result.Skipped[0].Reason != "分支有未合并到目标分支的提交，且未配置上游分支" {
		t.Fatalf("stale preview skip = %+v", result.Skipped[0])
	}
	if !branchExists(t, repo, "feature/merged") {
		t.Fatal("branch no longer merged into the selected target was deleted")
	}
}

func TestDeleteNeverRemovesSelectedSlashContainingTarget(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "branch", "feature/target")

	result, err := merged_branch_cleanup.Delete(repo, "feature/target", []string{"feature/target"}, merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Deleted) != 0 || len(result.Skipped) != 1 {
		t.Fatalf("result = %+v", result)
	}
	if result.Skipped[0].Reason != "不能删除所选目标分支" {
		t.Fatalf("target skip reason = %q", result.Skipped[0].Reason)
	}
	if !branchExists(t, repo, "feature/target") {
		t.Fatal("selected target branch was deleted")
	}
}

func TestDeleteNeverRemovesSelectedTargetThroughCommitExpression(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "branch", "feature/target")

	result, err := merged_branch_cleanup.Delete(repo, "feature/target^{commit}", []string{"feature/target"}, merged_branch_cleanup.Options{
		ProtectedBranches: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Deleted) != 0 || len(result.Skipped) != 1 {
		t.Fatalf("result = %+v", result)
	}
	if result.Skipped[0].Reason != "不能删除所选目标分支" {
		t.Fatalf("target skip reason = %q", result.Skipped[0].Reason)
	}
	if !branchExists(t, repo, "feature/target") {
		t.Fatal("selected target branch was deleted")
	}
}

func TestListProtectsRemoteDefaultBranch(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "branch", "stable")

	remote := filepath.Join(t.TempDir(), "origin.git")
	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, remote, "init", "-q", "--bare", "--initial-branch=stable")
	git(t, repo, "remote", "add", "origin", remote)
	git(t, repo, "push", "-q", "origin", "stable")
	git(t, repo, "fetch", "-q", "origin")
	git(t, repo, "remote", "set-head", "origin", "stable")

	branches, err := merged_branch_cleanup.List(repo, "main", merged_branch_cleanup.Options{
		SkipProtected:     true,
		ProtectedBranches: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	stable := branchMap(t, branches)["stable"]
	if !stable.Default || !stable.Protected || stable.CanDelete || stable.Reason != "受保护分支已设置为跳过" {
		t.Fatalf("remote default branch should be protected: %+v", stable)
	}
}

func TestListReportsLinkedWorktreeAndDirtyState(t *testing.T) {
	repo := newRepository(t)
	worktreePath := filepath.Join(t.TempDir(), "linked")
	git(t, repo, "worktree", "add", "-q", "-b", "linked", worktreePath, "main")
	write(t, worktreePath, "dirty.txt", "uncommitted\n")

	branches, err := merged_branch_cleanup.List(repo, "main", merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	linked := branchMap(t, branches)["linked"]
	if !linked.CheckedOut || !linked.WorkingTreeDirty || linked.CanDelete {
		t.Fatalf("linked worktree branch should be protected: %+v", linked)
	}
	if linked.Reason != "分支正在其他工作区中检出" {
		t.Fatalf("linked branch reason = %q", linked.Reason)
	}
}

func TestDeleteRetainsCurrentAndDirtyWorktreeBranches(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "switch", "-q", "-c", "feature/current")
	write(t, repo, "merged.txt", "merged\n")
	git(t, repo, "add", "merged.txt")
	git(t, repo, "commit", "-q", "-m", "merged feature")
	git(t, repo, "switch", "-q", "main")
	git(t, repo, "merge", "-q", "--no-ff", "feature/current", "-m", "merge feature")

	worktreePath := filepath.Join(t.TempDir(), "dirty")
	git(t, repo, "worktree", "add", "-q", "-b", "feature/dirty", worktreePath, "main")
	write(t, worktreePath, "dirty.txt", "uncommitted\n")
	git(t, repo, "switch", "-q", "feature/current")

	result, err := merged_branch_cleanup.Delete(repo, "main", []string{"feature/current", "feature/dirty"}, merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Deleted) != 0 || len(result.Skipped) != 2 {
		t.Fatalf("current and dirty branches should be retained: %+v", result)
	}
	if result.Skipped[0].Name != "feature/current" || result.Skipped[0].Reason != "当前工作分支不能删除" {
		t.Fatalf("current branch skip = %+v", result.Skipped[0])
	}
	if result.Skipped[1].Name != "feature/dirty" || result.Skipped[1].Reason != "分支正在其他工作区中检出" {
		t.Fatalf("dirty worktree branch skip = %+v", result.Skipped[1])
	}
	if !branchExists(t, repo, "feature/current") || !branchExists(t, repo, "feature/dirty") {
		t.Fatal("current or dirty-worktree branch was deleted")
	}
}

func TestDeleteSkipsBranchWithUnpushedUpstreamCommits(t *testing.T) {
	repo := newRepository(t)
	origin := filepath.Join(t.TempDir(), "origin.git")
	if err := os.MkdirAll(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, origin, "init", "-q", "--bare")
	git(t, repo, "remote", "add", "origin", origin)
	git(t, repo, "push", "-q", "-u", "origin", "main")

	git(t, repo, "switch", "-q", "-c", "feature")
	write(t, repo, "feature.txt", "pushed commit\n")
	git(t, repo, "add", "feature.txt")
	git(t, repo, "commit", "-q", "-m", "pushed feature")
	git(t, repo, "push", "-q", "-u", "origin", "feature")
	write(t, repo, "feature.txt", "pushed commit\nunpushed commit\n")
	git(t, repo, "commit", "-q", "-a", "-m", "unpushed feature")
	git(t, repo, "switch", "-q", "main")

	branches, err := merged_branch_cleanup.List(repo, "main", merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	feature := branchMap(t, branches)["feature"]
	if !feature.HasUnpushedChanges || feature.CanDelete || feature.Reason != "分支有尚未推送到上游的提交" {
		t.Fatalf("branch with an unpushed commit should be retained: %+v", feature)
	}

	result, err := merged_branch_cleanup.Delete(repo, "main", []string{"feature"}, merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Deleted) != 0 || len(result.Skipped) != 1 || result.Skipped[0].Name != "feature" {
		t.Fatalf("un-pushed branch deletion result = %+v", result)
	}
}

func TestProtectedBranchOverridesAndOptions(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "branch", "keep-safe")

	branches, err := merged_branch_cleanup.List(repo, "main", merged_branch_cleanup.Options{
		SkipProtected:     true,
		ProtectedBranches: []string{"keep-safe"},
	})
	if err != nil {
		t.Fatal(err)
	}
	byName := branchMap(t, branches)
	if byName["main"].Protected || !byName["keep-safe"].Protected {
		t.Fatalf("custom protected names were not applied: main=%+v keep-safe=%+v", byName["main"], byName["keep-safe"])
	}
	if byName["keep-safe"].Default {
		t.Fatalf("custom protected branch should not be annotated as a remote default: %+v", byName["keep-safe"])
	}
	if byName["keep-safe"].CanDelete || byName["keep-safe"].Reason != "受保护分支已设置为跳过" {
		t.Fatalf("protected branch should be skipped: %+v", byName["keep-safe"])
	}
}

func newRepository(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git(t, repo, "init", "-q", "--initial-branch=main")
	git(t, repo, "config", "user.name", "Test User")
	git(t, repo, "config", "user.email", "test@example.invalid")
	write(t, repo, "README.md", "base\n")
	git(t, repo, "add", "README.md")
	git(t, repo, "commit", "-q", "-m", "initial commit")
	return repo
}

func branchMap(t *testing.T, branches []merged_branch_cleanup.Branch) map[string]merged_branch_cleanup.Branch {
	t.Helper()
	result := make(map[string]merged_branch_cleanup.Branch, len(branches))
	for _, branch := range branches {
		if _, exists := result[branch.Name]; exists {
			t.Fatalf("duplicate branch in result: %q", branch.Name)
		}
		result[branch.Name] = branch
	}
	return result
}

func branchExists(t *testing.T, repo, name string) bool {
	t.Helper()
	command := exec.Command("git", "-C", repo, "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	err := command.Run()
	return err == nil
}

func git(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

func write(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListTargetMayBeRemoteRef(t *testing.T) {
	repo := newRepository(t)
	git(t, repo, "remote", "add", "origin", "https://example.invalid/branchdock.git")
	git(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	git(t, repo, "branch", "feature")
	branches, err := merged_branch_cleanup.List(repo, "origin/main", merged_branch_cleanup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := branchMap(t, branches)["feature"]; !got.CanDelete {
		t.Fatalf("branch at the remote target commit should be deletable: %+v", got)
	}
	if got := branchMap(t, branches)["main"]; got.CanDelete || got.Reason != "不能删除所选目标分支" {
		t.Fatalf("local branch matching the remote target should be protected: %+v", got)
	}
}
