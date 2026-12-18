package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMergePreviewCLIShowsEndpointOIDs(t *testing.T) {
	repo := newBranchDiffCLIRepo(t)
	branchDiffCLIGit(t, repo, "checkout", "-b", "source")
	if err := os.WriteFile(filepath.Join(repo, "source.txt"), []byte("source change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	branchDiffCLIGit(t, repo, "add", "source.txt")
	branchDiffCLIGit(t, repo, "commit", "--quiet", "-m", "source change")
	sourceOID := strings.TrimSpace(branchDiffCLIGit(t, repo, "rev-parse", "refs/heads/source"))
	targetOID := strings.TrimSpace(branchDiffCLIGit(t, repo, "rev-parse", "refs/heads/main"))
	stateBefore := branchDiffCLIState(t, repo)

	status, stdout, stderr := runBranchDiffCLIForTest(t, "merge-preview", "--repo", repo, "--source", "source", "--target", "main")
	if status != 0 {
		t.Fatalf("merge-preview failed: status=%d stdout=%s stderr=%s", status, stdout, stderr)
	}
	for _, expected := range []string{
		"预览方向：来源分支 source → 目标分支 main",
		"来源提交：" + sourceOID,
		"目标提交：" + targetOID,
	} {
		if !strings.Contains(stdout, expected) {
			t.Errorf("merge-preview output omitted %q: %s", expected, stdout)
		}
	}
	if got := branchDiffCLIState(t, repo); got != stateBefore {
		t.Errorf("merge-preview changed repository state:\nbefore: %q\nafter:  %q", stateBefore, got)
	}
}
