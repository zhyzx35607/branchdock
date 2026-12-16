package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBranchCleanupCLIListShowsProtectionMarkers(t *testing.T) {
	repo := newStandaloneBranchCleanupRepo(t)
	standaloneBranchCleanupAddMerged(t, repo, "feature/merged")
	standaloneBranchCleanupSetDefaultRemote(t, repo, "main")
	worktree := filepath.Join(t.TempDir(), "checked-out")
	standaloneBranchCleanupGit(t, repo, "worktree", "add", worktree, "feature/merged")
	if err := os.WriteFile(filepath.Join(worktree, "feature-merged.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err := run([]string{"branch-cleanup", "list", "--repo", repo, "--target", "main", "--protect", "feature/merged"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("branch-cleanup list failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	for _, marker := range []string{"已合并", "当前", "默认", "受保护", "已检出", "工作区脏"} {
		if !strings.Contains(stdout.String(), marker) {
			t.Errorf("list omitted %q marker: %s", marker, stdout.String())
		}
	}
	for _, line := range strings.Split(stdout.String(), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 7 && fields[0] == "feature/merged" {
			want := []string{"feature/merged", "是", "否", "否", "是", "是", "是"}
			for index, expected := range want {
				if fields[index] != expected {
					t.Fatalf("branch state columns = %v, want %v", fields[:len(want)], want)
				}
			}
			return
		}
	}
	t.Fatalf("feature/merged row not found: %s", stdout.String())
}

func TestBranchCleanupCLIPreviewPreservesRefs(t *testing.T) {
	repo := newStandaloneBranchCleanupRepo(t)
	standaloneBranchCleanupAddMerged(t, repo, "feature/merged")
	refsBefore := standaloneBranchCleanupGit(t, repo, "show-ref", "--heads")

	var stdout, stderr bytes.Buffer
	err := run([]string{"branch-cleanup", "preview", "--repo", repo, "--target", "main", "--branch", "feature/merged"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("branch-cleanup preview failed: %v; stdout=%s stderr=%s", err, stdout.String(), stderr.String())
	}
	if refsAfter := standaloneBranchCleanupGit(t, repo, "show-ref", "--heads"); refsAfter != refsBefore {
		t.Fatalf("preview changed local refs:\nbefore:\n%s\nafter:\n%s", refsBefore, refsAfter)
	}
}
