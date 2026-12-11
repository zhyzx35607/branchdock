package workspace_search

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSearchAcrossWorktrees(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init", "-q", "--initial-branch=main")
	runGit(t, root, "config", "user.name", "测试")
	runGit(t, root, "config", "user.email", "test@example.invalid")
	write(t, filepath.Join(root, "code.txt"), "前文\nfoo.bar 在主分支\n后文\n")
	runGit(t, root, "add", "code.txt")
	runGit(t, root, "commit", "-q", "-m", "初始版本")

	featurePath := filepath.Join(t.TempDir(), "feature")
	runGit(t, root, "worktree", "add", "-q", "-b", "feature", featurePath)
	write(t, filepath.Join(featurePath, "code.txt"), "前文\nfoo.bar 在功能分支\n尾文\n")

	workspaces, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(workspaces) != 2 {
		t.Fatalf("List() found %d workspaces, want 2", len(workspaces))
	}
	results, err := Search(context.Background(), workspaces, "foo.bar", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("Search() found %d matches, want 2", len(results))
	}
	branches := map[string]string{}
	for _, result := range results {
		branches[result.Branch] = result.Text
		if result.Line != 2 || result.Before[0].Text != "前文" || result.After[0].Text == "" {
			t.Fatalf("unexpected match context: %#v", result)
		}
		if result.AbsolutePath != filepath.Join(result.WorkspacePath, "code.txt") {
			t.Fatalf("absolute path escaped workspace: %#v", result)
		}
	}
	if branches["main"] != "foo.bar 在主分支" || branches["feature"] != "foo.bar 在功能分支" {
		t.Fatalf("unexpected branch results: %#v", branches)
	}
	if results, err := Search(context.Background(), workspaces, "nothing-here", 0); err != nil || len(results) != 0 {
		t.Fatalf("no-match search = (%v, %v), want empty results", results, err)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
