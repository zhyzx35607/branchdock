package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/sync_readiness"
)

func TestBranchReviewSyncCLIPreservesStaleRemoteSnapshot(t *testing.T) {
	repo := newBranchCleanupCLIRepo(t)
	remote := t.TempDir()
	branchCleanupCLIGit(t, remote, "init", "--quiet", "--bare", "--initial-branch=main")
	branchCleanupCLIGit(t, repo, "remote", "add", "origin", remote)
	branchCleanupCLIGit(t, repo, "push", "--quiet", "origin", "main")
	branchCleanupCLIGit(t, repo, "switch", "--quiet", "-c", "feature/sync")
	for count := 0; count < 2; count++ {
		branchCleanupCLIGit(t, repo, "commit", "--quiet", "--allow-empty", "-m", fmt.Sprintf("feature %d", count))
	}
	branchCleanupCLIGit(t, repo, "switch", "--quiet", "main")
	for count := 0; count < 3; count++ {
		branchCleanupCLIGit(t, repo, "commit", "--quiet", "--allow-empty", "-m", fmt.Sprintf("local main %d", count))
	}
	branchCleanupCLIGit(t, repo, "switch", "--quiet", "feature/sync")
	branchCleanupCLIGit(t, repo, "branch", "--set-upstream-to=main", "feature/sync")
	publisherRoot := t.TempDir()
	publisher := filepath.Join(publisherRoot, "publisher")
	branchCleanupCLIGit(t, publisherRoot, "clone", "--quiet", remote, publisher)
	branchCleanupCLIGit(t, publisher, "config", "user.name", "Remote Publisher")
	branchCleanupCLIGit(t, publisher, "config", "user.email", "publisher@example.invalid")
	branchCleanupCLIGit(t, publisher, "fetch", "--quiet", repo, "feature/sync")
	branchCleanupCLIGit(t, publisher, "reset", "--quiet", "--hard", "FETCH_HEAD")
	branchCleanupCLIGit(t, publisher, "commit", "--quiet", "--allow-empty", "-m", "remote is now ahead")
	branchCleanupCLIGit(t, publisher, "push", "--quiet", "origin", "main")
	for name, content := range map[string]string{
		"base.txt":        "unstaged worktree change\n",
		"staged.go":       "package staged\n",
		"untracked.md":    "untracked worktree change\n",
		".git/FETCH_HEAD": "retain this local fetch snapshot\n",
	} {
		if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(name)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	branchCleanupCLIGit(t, repo, "add", "staged.go")
	before := snapshotBranchReviewSyncCLIRepo(t, repo)
	for _, target := range []string{"origin/main", "refs/remotes/origin/main"} {
		for _, scope := range []string{"committed", "uncommitted"} {
			t.Run(target+"/"+scope, func(t *testing.T) {
				args := []string{"branch-review", "--repo", repo, "--base", target, "--scope", scope}
				status, output, stderr := runBranchCleanupCLIForTest(t, append(args, "--json")...)
				if status != 0 || stderr != "" {
					t.Fatalf("JSON command failed: status=%d stdout=%s stderr=%s", status, output, stderr)
				}
				var payload struct {
					Sync *sync_readiness.Status `json:"sync"`
				}
				if err := json.Unmarshal([]byte(output), &payload); err != nil || payload.Sync == nil {
					t.Fatalf("missing JSON sync object: err=%v output=%s", err, output)
				}
				comparison := payload.Sync
				if comparison.Status != "ahead" || comparison.Ahead != 2 || comparison.Behind != 0 || comparison.Reason != "" || comparison.Current != "feature/sync" || comparison.CurrentRef != "refs/heads/feature/sync" || comparison.Target != target || comparison.TargetRef != "refs/remotes/origin/main" {
					t.Errorf("must compare selected local remote-tracking ref, not upstream or live remote: %+v", comparison)
				}
				status, text, stderr := runBranchCleanupCLIForTest(t, args...)
				if status != 0 || stderr != "" {
					t.Fatalf("text command failed: status=%d stdout=%s stderr=%s", status, text, stderr)
				}
				for _, expected := range []string{
					"同步比较：feature/sync → " + target,
					"同步状态：领先（ahead）",
					"领先/落后：2 / 0 个提交（当前相对目标）",
					"同步说明：" + comparison.Message,
					"同步依据：仅基于本地 Git；未执行 fetch，远端状态未知。",
					"只读审阅：不 fetch、不切换分支、不修改仓库。",
					"以下命令分别供手动复制，本次均未执行",
				} {
					if !strings.Contains(text, expected) {
						t.Errorf("text omits %q: %s", expected, text)
					}
				}
				if comparison.Message == "" || len(comparison.Commands) == 0 {
					t.Errorf("sync JSON omits guidance: %+v", comparison)
				}
				for _, suggestion := range comparison.Commands {
					if suggestion.Label == "" || suggestion.Command == "" || !strings.Contains(text, "可复制命令（"+suggestion.Label+"）："+suggestion.Command+"\n") {
						t.Errorf("text and JSON commands differ: %+v; text=%s", suggestion, text)
					}
				}
			})
		}
	}
	if after := snapshotBranchReviewSyncCLIRepo(t, repo); !reflect.DeepEqual(after, before) {
		t.Error("branch-review changed worktree, index, refs, repository metadata, or FETCH_HEAD")
	}
	branchCleanupCLIGit(t, repo, "fetch", "--quiet", "origin")
	status, output, stderr := runBranchCleanupCLIForTest(t, "branch-review", "--repo", repo, "--base", "origin/main", "--json")
	var refreshed struct {
		Sync *sync_readiness.Status `json:"sync"`
	}
	decodeErr := json.Unmarshal([]byte(output), &refreshed)
	if status != 0 || stderr != "" || decodeErr != nil || refreshed.Sync == nil || refreshed.Sync.Status != "behind" || refreshed.Sync.Ahead != 0 || refreshed.Sync.Behind != 1 {
		t.Errorf("manual fetch must expose newer remote snapshot: status=%d err=%v stdout=%s stderr=%s", status, decodeErr, output, stderr)
	}
}

func snapshotBranchReviewSyncCLIRepo(t *testing.T, repo string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	if err := filepath.WalkDir(repo, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(repo, path)
		if err != nil {
			return err
		}
		files[relative] = string(content)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return files
}
