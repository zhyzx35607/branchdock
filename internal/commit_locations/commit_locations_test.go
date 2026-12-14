package commit_locations

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestFindListsTrueAncestryRefsAndWorktreesInStableOrder(t *testing.T) {
	repo := newLocationsRepo(t)
	locationsGit(t, repo, "switch", "-c", "feature/source")
	writeLocationsFile(t, repo, "target.txt", "目标内容\n")
	locationsGit(t, repo, "add", "target.txt")
	locationsGit(t, repo, "commit", "-m", "目标提交")
	target := locationsGit(t, repo, "rev-parse", "HEAD")

	locationsGit(t, repo, "branch", "a-local", target)
	locationsGit(t, repo, "branch", "z-local", target)
	locationsGit(t, repo, "switch", "z-local")
	writeLocationsFile(t, repo, "descendant.txt", "后续内容\n")
	locationsGit(t, repo, "add", "descendant.txt")
	locationsGit(t, repo, "commit", "-m", "后续提交")
	descendant := locationsGit(t, repo, "rev-parse", "HEAD")
	locationsGit(t, repo, "switch", "main")
	locationsGit(t, repo, "cherry-pick", "-x", target)
	cherryPicked := locationsGit(t, repo, "rev-parse", "HEAD")
	if target == cherryPicked {
		t.Fatal("cherry-pick 应生成不同的提交哈希")
	}

	locationsGit(t, repo, "tag", "z-light", target)
	locationsGit(t, repo, "tag", "-a", "a-annotated", descendant, "-m", "注释标签")
	locationsGit(t, repo, "tag", "older", locationsGit(t, repo, "rev-parse", "HEAD~1"))
	locationsGit(t, repo, "tag", "equivalent-only", cherryPicked)
	locationsGit(t, repo, "update-ref", "refs/remotes/origin/source", descendant)
	locationsGit(t, repo, "update-ref", "refs/remotes/zeta/source", target)
	locationsGit(t, repo, "update-ref", "refs/remotes/origin/equivalent-only", cherryPicked)
	locationsGit(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/source")

	parent := filepath.Dir(repo)
	aPath := filepath.Join(parent, "关联工作区 with tabs\t\nand newlines")
	zPath := filepath.Join(parent, "linked-z")
	locationsGit(t, repo, "worktree", "add", "--quiet", aPath, "a-local")
	locationsGit(t, repo, "worktree", "add", "--quiet", zPath, "z-local")

	for _, repoPath := range []string{repo, aPath} {
		result, err := Find(repoPath, target)
		if err != nil {
			t.Fatalf("Find(%q, target): %v", repoPath, err)
		}
		if result.Commit != target {
			t.Errorf("resolved commit = %q, want %q", result.Commit, target)
		}
		wantLocal := []Branch{
			{Name: "a-local", WorktreePaths: []string{aPath}},
			{Name: "feature/source", WorktreePaths: []string{}},
			{Name: "z-local", WorktreePaths: []string{zPath}},
		}
		if !reflect.DeepEqual(result.LocalBranches, wantLocal) {
			t.Errorf("local branches = %#v, want %#v", result.LocalBranches, wantLocal)
		}
		wantRemote := []Branch{
			{Name: "origin/source", WorktreePaths: []string{}},
			{Name: "zeta/source", WorktreePaths: []string{}},
		}
		if !reflect.DeepEqual(result.RemoteBranches, wantRemote) {
			t.Errorf("remote branches = %#v, want %#v", result.RemoteBranches, wantRemote)
		}
		if wantTags := []string{"a-annotated", "z-light"}; !reflect.DeepEqual(result.Tags, wantTags) {
			t.Errorf("tags = %#v, want %#v", result.Tags, wantTags)
		}
	}

	for _, query := range []string{strings.ToUpper(target), target[:8]} {
		result, err := Find(repo, query)
		if err != nil || result.Commit != target {
			t.Errorf("Find with hash %q = (%q, %v), want %q", query, result.Commit, err, target)
		}
	}
}

func TestFindAcceptsUnreferencedCommitAndReturnsInitializedEmptySlices(t *testing.T) {
	repo := newLocationsRepo(t)
	tree := locationsGit(t, repo, "rev-parse", "HEAD^{tree}")
	unreferenced := locationsGit(t, repo, "commit-tree", tree, "-m", "未引用提交")

	result, err := Find(repo, unreferenced)
	if err != nil {
		t.Fatal(err)
	}
	if result.Commit != unreferenced || len(result.LocalBranches) != 0 || len(result.RemoteBranches) != 0 || len(result.Tags) != 0 {
		t.Fatalf("unexpected result for unreferenced commit: %+v", result)
	}
	if result.LocalBranches == nil || result.RemoteBranches == nil || result.Tags == nil {
		t.Fatalf("empty result slices must be initialized: %+v", result)
	}
}

func TestFindRejectsRevisionsMissingHashesAndNonCommitObjects(t *testing.T) {
	repo := newLocationsRepo(t)
	commit := locationsGit(t, repo, "rev-parse", "HEAD")
	blob := locationsGit(t, repo, "rev-parse", "HEAD:base.txt")
	tree := locationsGit(t, repo, "rev-parse", "HEAD^{tree}")
	locationsGit(t, repo, "tag", "annotated", "-a", "HEAD", "-m", "注释标签")
	tagObject := locationsGit(t, repo, "rev-parse", "refs/tags/annotated^{tag}")
	for _, value := range []string{"", "HEAD", "main", "HEAD^", "--all", commit + " ", "abc", strings.Repeat("a", 65)} {
		if _, err := Find(repo, value); err == nil {
			t.Errorf("Find unexpectedly accepted invalid input %q", value)
		}
	}
	if _, err := Find(repo, strings.Repeat("f", 64)); err == nil {
		t.Fatal("Find unexpectedly accepted a missing local hash")
	}
	for _, object := range []string{blob, tree, tagObject} {
		if _, err := Find(repo, object); err == nil {
			t.Errorf("Find unexpectedly accepted non-commit object %q", object)
		}
	}
}

func TestFindRejectsAmbiguousShortObjectPrefix(t *testing.T) {
	repo := newLocationsRepo(t)
	target := locationsGit(t, repo, "rev-parse", "HEAD")
	var contents string
	for counter := 0; ; counter++ {
		contents = fmt.Sprintf("前缀碰撞 %d\n", counter)
		header := fmt.Sprintf("blob %d\x00%s", len(contents), contents)
		hash := fmt.Sprintf("%x", sha1.Sum([]byte(header)))
		if hash[:4] == target[:4] {
			break
		}
	}
	locationsGitInput(t, repo, []byte(contents), "hash-object", "-w", "--stdin")
	if _, err := Find(repo, target[:4]); err == nil || !strings.Contains(err.Error(), "歧义") {
		t.Fatalf("ambiguous commit/blob prefix error = %v, want ambiguity error", err)
	}
}

func TestFindIgnoresReplacementAndGraftAncestry(t *testing.T) {
	repo := newLocationsRepo(t)
	target := locationsGit(t, repo, "rev-parse", "HEAD")
	locationsGit(t, repo, "switch", "--orphan", "independent")
	writeLocationsFile(t, repo, "independent.txt", "独立提交\n")
	locationsGit(t, repo, "add", "independent.txt")
	locationsGit(t, repo, "commit", "-m", "独立提交")
	independent := locationsGit(t, repo, "rev-parse", "HEAD")
	locationsGit(t, repo, "switch", "main")
	locationsGit(t, repo, "replace", "--graft", independent, target)
	t.Setenv("GIT_NO_REPLACE_OBJECTS", "0")
	t.Setenv("GIT_GRAFT_FILE", filepath.Join(repo, ".git", "info", "grafts"))
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "grafts"), []byte(independent+" "+target+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := Find(repo, target)
	if err != nil {
		t.Fatal(err)
	}
	for _, branch := range result.LocalBranches {
		if branch.Name == "independent" {
			t.Fatalf("replacement/graft made independent branch appear to contain target: %+v", result.LocalBranches)
		}
	}
}

func TestFindDoesNotModifyIndexOrRepositoryFiles(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	initLocationsRepo(t, repo)
	commit := locationsGit(t, repo, "rev-parse", "HEAD")
	writeLocationsFile(t, repo, "staged.txt", "已暂存\n")
	locationsGit(t, repo, "add", "staged.txt")
	writeLocationsFile(t, repo, "base.txt", "已修改但未暂存\n")
	writeLocationsFile(t, repo, "untracked.txt", "未跟踪\n")
	unreferenced := locationsGit(t, repo, "commit-tree", locationsGit(t, repo, "rev-parse", "HEAD^{tree}"), "-m", "未引用提交")
	indexPath := filepath.Join(repo, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshotLocationsTree(t, root)

	if _, err := Find(repo, commit); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(repo, unreferenced); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(repo, "HEAD"); err == nil {
		t.Fatal("invalid query should return an error")
	}

	after := snapshotLocationsTree(t, root)
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(indexBefore, indexAfter) {
		t.Fatal("Find modified the raw Git index")
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("Find modified repository files or metadata:\nbefore: %#v\nafter:  %#v", before, after)
	}
}

func TestFindDoesNotInvokeRemoteHelperForMissingPromisorAncestor(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "promisor repository")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	initLocationsRepo(t, repo)
	query := locationsGit(t, repo, "rev-parse", "HEAD")
	writeLocationsFile(t, repo, "middle.txt", "中间提交\n")
	locationsGit(t, repo, "add", "middle.txt")
	locationsGit(t, repo, "commit", "-m", "中间提交")
	missingAncestor := locationsGit(t, repo, "rev-parse", "HEAD")
	writeLocationsFile(t, repo, "tip.txt", "末端提交\n")
	locationsGit(t, repo, "add", "tip.txt")
	locationsGit(t, repo, "commit", "-m", "末端提交")
	locationsGit(t, repo, "config", "extensions.partialClone", "origin")
	locationsGit(t, repo, "config", "remote.origin.promisor", "true")
	locationsGit(t, repo, "config", "remote.origin.partialclonefilter", "blob:none")
	locationsGit(t, repo, "config", "remote.origin.url", "probe::missing")

	helperDirectory := filepath.Join(root, "helpers")
	if err := os.MkdirAll(helperDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "remote-helper-invoked")
	helper := filepath.Join(helperDirectory, "git-remote-probe")
	helperScript := "#!/bin/sh\nprintf invoked > \"$REMOTE_HELPER_MARKER\"\nexit 1\n"
	if err := os.WriteFile(helper, []byte(helperScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", helperDirectory+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("REMOTE_HELPER_MARKER", marker)

	objectPath := filepath.Join(repo, ".git", "objects", missingAncestor[:2], missingAncestor[2:])
	if err := os.Remove(objectPath); err != nil {
		t.Fatalf("remove loose ancestor object %s: %v", missingAncestor, err)
	}
	if _, err := os.Stat(objectPath); !os.IsNotExist(err) {
		t.Fatalf("ancestor object still exists or cannot be checked: %v", err)
	}
	before := snapshotLocationsTree(t, root)
	if _, err := Find(repo, query); err == nil {
		t.Fatal("query unexpectedly succeeded despite a missing promisor ancestor")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("remote helper was invoked despite offline protection: stat error %v", err)
	}
	if after := snapshotLocationsTree(t, root); !reflect.DeepEqual(before, after) {
		t.Fatalf("offline query changed repository state:\nbefore: %#v\nafter:  %#v", before, after)
	}

	command := exec.Command("git", "-C", repo, "cat-file", "-t", missingAncestor)
	command.Env = append(os.Environ(), "GIT_ALLOW_PROTOCOL=probe", "GIT_NO_LAZY_FETCH=0")
	if output, err := command.CombinedOutput(); err == nil {
		t.Fatalf("unprotected cat-file unexpectedly found missing object %s: %s", missingAncestor, output)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("unprotected cat-file did not invoke the configured remote helper: %v", err)
	}
}

func newLocationsRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repository")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	initLocationsRepo(t, repo)
	return repo
}

func initLocationsRepo(t *testing.T, repo string) {
	t.Helper()
	locationsGit(t, repo, "init", "--quiet", "--initial-branch=main", "--object-format=sha1")
	locationsGit(t, repo, "config", "user.name", "测试用户")
	locationsGit(t, repo, "config", "user.email", "test@example.invalid")
	writeLocationsFile(t, repo, "base.txt", "基础内容\n")
	locationsGit(t, repo, "add", "base.txt")
	locationsGit(t, repo, "commit", "-m", "基础提交")
}

func writeLocationsFile(t *testing.T, directory, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func locationsGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	return locationsGitInput(t, directory, nil, args...)
}

func locationsGitInput(t *testing.T, directory string, input []byte, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	command.Stdin = bytes.NewReader(input)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

type locationsFileState struct {
	Path    string
	Mode    os.FileMode
	ModTime time.Time
	Data    []byte
	Link    string
}

func snapshotLocationsTree(t *testing.T, root string) []locationsFileState {
	t.Helper()
	var snapshot []locationsFileState
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		state := locationsFileState{Path: path, Mode: info.Mode(), ModTime: info.ModTime()}
		if info.Mode()&os.ModeSymlink != 0 {
			state.Link, err = os.Readlink(path)
			if err != nil {
				return err
			}
		} else if info.Mode().IsRegular() {
			state.Data, err = os.ReadFile(path)
			if err != nil {
				return err
			}
		}
		snapshot = append(snapshot, state)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %q: %v", root, err)
	}
	sort.Slice(snapshot, func(left, right int) bool { return snapshot[left].Path < snapshot[right].Path })
	return snapshot
}
