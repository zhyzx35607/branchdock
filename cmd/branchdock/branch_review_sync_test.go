package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/sync_readiness"
)

func TestBranchReviewSyncStandalonePreservesStaleRemoteSnapshot(t *testing.T) {
	repo := newStandaloneBranchCleanupRepo(t)
	remote := t.TempDir()
	standaloneBranchCleanupGit(t, remote, "init", "--quiet", "--bare", "--initial-branch=main")
	standaloneBranchCleanupGit(t, repo, "remote", "add", "origin", remote)
	standaloneBranchCleanupGit(t, repo, "push", "--quiet", "origin", "main")
	standaloneBranchCleanupGit(t, repo, "switch", "--quiet", "-c", "feature/sync")
	for count := 0; count < 2; count++ {
		standaloneBranchCleanupGit(t, repo, "commit", "--quiet", "--allow-empty", "-m", fmt.Sprintf("feature %d", count))
	}
	standaloneBranchCleanupGit(t, repo, "switch", "--quiet", "main")
	for count := 0; count < 3; count++ {
		standaloneBranchCleanupGit(t, repo, "commit", "--quiet", "--allow-empty", "-m", fmt.Sprintf("local main %d", count))
	}
	standaloneBranchCleanupGit(t, repo, "switch", "--quiet", "feature/sync")
	standaloneBranchCleanupGit(t, repo, "branch", "--set-upstream-to=main", "feature/sync")
	publisherRoot := t.TempDir()
	publisher := filepath.Join(publisherRoot, "publisher")
	standaloneBranchCleanupGit(t, publisherRoot, "clone", "--quiet", remote, publisher)
	standaloneBranchCleanupGit(t, publisher, "config", "user.name", "Remote Publisher")
	standaloneBranchCleanupGit(t, publisher, "config", "user.email", "publisher@example.invalid")
	standaloneBranchCleanupGit(t, publisher, "fetch", "--quiet", repo, "feature/sync")
	standaloneBranchCleanupGit(t, publisher, "reset", "--quiet", "--hard", "FETCH_HEAD")
	standaloneBranchCleanupGit(t, publisher, "commit", "--quiet", "--allow-empty", "-m", "remote is now ahead")
	standaloneBranchCleanupGit(t, publisher, "push", "--quiet", "origin", "main")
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
	standaloneBranchCleanupGit(t, repo, "add", "staged.go")
	before := snapshotStandaloneBranchReviewSyncRepo(t, repo)
	for _, target := range []string{"origin/main", "refs/remotes/origin/main"} {
		for _, scope := range []string{"committed", "uncommitted"} {
			t.Run(target+"/"+scope, func(t *testing.T) {
				args := []string{"branch-review", "--repo", repo, "--base", target, "--scope", scope}
				var stdout, stderr bytes.Buffer
				if err := run(append(args, "--json"), &stdout, &stderr); err != nil || stderr.Len() != 0 {
					t.Fatalf("JSON command failed: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
				}
				var payload struct {
					Sync *sync_readiness.Status `json:"sync"`
				}
				if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil || payload.Sync == nil {
					t.Fatalf("missing JSON sync object: err=%v output=%s", err, stdout.String())
				}
				comparison := payload.Sync
				if comparison.Status != "ahead" || comparison.Ahead != 2 || comparison.Behind != 0 || comparison.Reason != "" || comparison.Current != "feature/sync" || comparison.CurrentRef != "refs/heads/feature/sync" || comparison.Target != target || comparison.TargetRef != "refs/remotes/origin/main" {
					t.Errorf("must compare selected local remote-tracking ref, not upstream or live remote: %+v", comparison)
				}
				stdout.Reset()
				if err := run(args, &stdout, &stderr); err != nil || stderr.Len() != 0 {
					t.Fatalf("text command failed: err=%v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
				}
				text := stdout.String()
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
	if after := snapshotStandaloneBranchReviewSyncRepo(t, repo); !reflect.DeepEqual(after, before) {
		t.Error("branch-review changed worktree, index, refs, repository metadata, or FETCH_HEAD")
	}
	standaloneBranchCleanupGit(t, repo, "fetch", "--quiet", "origin")
	var stdout, stderr bytes.Buffer
	err := run([]string{"branch-review", "--repo", repo, "--base", "origin/main", "--json"}, &stdout, &stderr)
	var refreshed struct {
		Sync *sync_readiness.Status `json:"sync"`
	}
	decodeErr := json.Unmarshal(stdout.Bytes(), &refreshed)
	if err != nil || stderr.Len() != 0 || decodeErr != nil || refreshed.Sync == nil || refreshed.Sync.Status != "behind" || refreshed.Sync.Ahead != 0 || refreshed.Sync.Behind != 1 {
		t.Errorf("manual fetch must expose newer remote snapshot: err=%v decodeErr=%v stdout=%s stderr=%s", err, decodeErr, stdout.String(), stderr.String())
	}
}

func snapshotStandaloneBranchReviewSyncRepo(t *testing.T, repo string) map[string]string {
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
