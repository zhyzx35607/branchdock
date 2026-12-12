package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/gitrepo"
)

const safetyTopicBranch = "safety/topic"

type safetyRepo struct {
	root      string
	source    string
	target    string
	topicHash string
}

type safetySnapshot struct {
	head      string
	branch    string
	refs      string
	index     string
	status    string
	files     map[string]string
	operation map[string]string
}

func TestSafetyIntegrationPendingGitOperationsPreserveState(t *testing.T) {
	installIsolatedGitConfig(t)

	for _, operation := range []string{"merge", "rebase", "cherry-pick"} {
		t.Run(operation, func(t *testing.T) {
			repo := newSafetyRepo(t)
			commitSafetyTargetChange(t, repo)
			beforeOperation := snapshotSafetyWorktree(t, repo.target)

			switch operation {
			case "merge":
				requireSafetyGitFailure(t, repo.target, "merge", safetyTopicBranch)
			case "rebase":
				requireSafetyGitFailure(t, repo.target, "rebase", safetyTopicBranch)
			case "cherry-pick":
				requireSafetyGitFailure(t, repo.target, "cherry-pick", repo.topicHash)
			}

			pendingSnapshot := snapshotSafetyWorktree(t, repo.target)
			if pendingSnapshot.status == "" || !strings.Contains(pendingSnapshot.status, "conflict.txt") {
				t.Fatalf("expected an unresolved conflict, got status %q", pendingSnapshot.status)
			}
			server := newWorktreeAPI(t, repo.root)
			defer server.Close()
			query := url.Values{"path": {repo.target}}
			statusCode, statusBody := apiResponse(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees/pick/status?"+query.Encode(), nil)
			if statusCode != http.StatusOK {
				t.Fatalf("pick status returned %d: %s", statusCode, statusBody)
			}
			var pickStatus struct {
				Pending       bool     `json:"pending"`
				Conflict      bool     `json:"conflict"`
				Operation     string   `json:"operation"`
				ConflictFiles []string `json:"conflict_files"`
			}
			if err := json.Unmarshal(statusBody, &pickStatus); err != nil {
				t.Fatalf("decode pick status: %v: %s", err, statusBody)
			}
			if !pickStatus.Pending || !pickStatus.Conflict || pickStatus.Operation != operation || !containsSafetyString(pickStatus.ConflictFiles, "conflict.txt") {
				t.Fatalf("pick status did not report the %s conflict: %s", operation, statusBody)
			}
			assertSafetySnapshotEqual(t, pendingSnapshot, snapshotSafetyWorktree(t, repo.target), "pick status")

			applyBody := safetyJSON(t, map[string]string{
				"path": repo.target, "branch": safetyTopicBranch, "hash": repo.topicHash,
			})
			applyStatus, applyResponse := apiResponse(t, server.Client(), http.MethodPost, server.URL+"/api/worktrees/pick/apply", applyBody)
			if applyStatus < http.StatusBadRequest {
				t.Fatalf("pick apply should reject a pending %s, got %d: %s", operation, applyStatus, applyResponse)
			}
			assertSafetySnapshotEqual(t, pendingSnapshot, snapshotSafetyWorktree(t, repo.target), "pick apply")

			abortStatus, abortResponse := apiResponse(t, server.Client(), http.MethodPost, server.URL+"/api/worktrees/pick/abort", safetyJSON(t, map[string]string{"path": repo.target}))
			if operation == "cherry-pick" {
				if abortStatus != http.StatusOK {
					t.Fatalf("API abort failed: %d: %s", abortStatus, abortResponse)
				}
			} else {
				if abortStatus < http.StatusBadRequest {
					t.Fatalf("API abort should not abort a %s operation, got %d: %s", operation, abortStatus, abortResponse)
				}
				assertSafetySnapshotEqual(t, pendingSnapshot, snapshotSafetyWorktree(t, repo.target), "unsupported API abort")
				if operation == "merge" {
					safetyGit(t, repo.target, "merge", "--abort")
				} else {
					safetyGit(t, repo.target, "rebase", "--abort")
				}
			}
			assertSafetySnapshotEqual(t, beforeOperation, snapshotSafetyWorktree(t, repo.target), "abort recovery")
		})
	}
}

func TestSafetyIntegrationDirtyPickPreservesMixedAndBinaryChanges(t *testing.T) {
	installIsolatedGitConfig(t)
	repo := newSafetyRepo(t)
	trackedPath := filepath.Join(repo.target, "tracked.txt")
	writeSafetyFile(t, trackedPath, []byte("base tracked\nstaged edit\n"))
	safetyGit(t, repo.target, "add", "tracked.txt")
	writeSafetyFile(t, trackedPath, []byte("base tracked\nstaged edit\nunstaged edit\n"))
	writeSafetyFile(t, filepath.Join(repo.target, "untracked-data.bin"), []byte{0, 0xff, 0x10, 0, 0x80, 0x01})
	before := snapshotSafetyWorktree(t, repo.target)

	server := newWorktreeAPI(t, repo.root)
	defer server.Close()
	body := safetyJSON(t, map[string]string{
		"path": repo.target, "branch": safetyTopicBranch, "hash": repo.topicHash,
	})
	status, response := apiResponse(t, server.Client(), http.MethodPost, server.URL+"/api/worktrees/pick/apply", body)
	if status < http.StatusBadRequest {
		t.Fatalf("pick apply should reject a dirty target, got %d: %s", status, response)
	}
	assertSafetySnapshotEqual(t, before, snapshotSafetyWorktree(t, repo.target), "dirty pick rejection")
	if got := string(before.files["untracked-data.bin"]); !strings.Contains(got, string([]byte{0, 0xff, 0x10, 0, 0x80, 0x01})) {
		t.Fatal("snapshot did not preserve the full untracked binary payload")
	}
}

func TestSafetyIntegrationWorktreeRemovalGuards(t *testing.T) {
	installIsolatedGitConfig(t)
	repo := newSafetyRepo(t)
	detachedPath := filepath.Join(filepath.Dir(repo.target), "detached workspace")
	safetyGit(t, repo.root, "worktree", "add", "--detach", detachedPath, "main")
	server := newWorktreeAPI(t, repo.root)
	defer server.Close()

	listStatus, listBody := apiResponse(t, server.Client(), http.MethodGet, server.URL+"/api/worktrees", nil)
	if listStatus != http.StatusOK {
		t.Fatalf("worktree list returned %d: %s", listStatus, listBody)
	}
	var worktrees []gitrepo.Worktree
	if err := json.Unmarshal(listBody, &worktrees); err != nil {
		t.Fatalf("decode worktree list: %v: %s", err, listBody)
	}
	if len(worktrees) != 4 {
		t.Fatalf("expected main, source, target, and detached worktrees; got %d: %s", len(worktrees), listBody)
	}
	var foundDetached bool
	for _, worktree := range worktrees {
		if worktree.Path == detachedPath {
			foundDetached = worktree.Detached && worktree.Branch == ""
		}
	}
	if !foundDetached {
		t.Fatalf("detached worktree was not identified correctly: %s", listBody)
	}

	mainBefore := snapshotSafetyWorktree(t, repo.root)
	mainStatus, mainResponse := postSafetyRemoval(t, server.Client(), server.URL, repo.root)
	if mainStatus < http.StatusBadRequest {
		t.Fatalf("main worktree removal should be rejected, got %d: %s", mainStatus, mainResponse)
	}
	assertSafetySnapshotEqual(t, mainBefore, snapshotSafetyWorktree(t, repo.root), "main worktree removal")

	outsidePath := filepath.Join(filepath.Dir(repo.root), "not a worktree")
	if err := os.MkdirAll(outsidePath, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinelPath := filepath.Join(outsidePath, "keep.bin")
	writeSafetyFile(t, sentinelPath, []byte{0, 0xfe, 0x04})
	nonGitStatus, nonGitResponse := postSafetyRemoval(t, server.Client(), server.URL, outsidePath)
	if nonGitStatus < http.StatusBadRequest {
		t.Fatalf("non-worktree removal should be rejected, got %d: %s", nonGitStatus, nonGitResponse)
	}
	if content, err := os.ReadFile(sentinelPath); err != nil || !reflect.DeepEqual(content, []byte{0, 0xfe, 0x04}) {
		t.Fatalf("non-worktree path was modified: %v, %v", content, err)
	}

	writeSafetyFile(t, filepath.Join(repo.target, "dirty.bin"), []byte{0, 0xff, 0x00})
	dirtyBefore := snapshotSafetyWorktree(t, repo.target)
	dirtyStatus, dirtyResponse := postSafetyRemoval(t, server.Client(), server.URL, repo.target)
	if dirtyStatus < http.StatusBadRequest {
		t.Fatalf("dirty worktree removal should be rejected, got %d: %s", dirtyStatus, dirtyResponse)
	}
	assertSafetySnapshotEqual(t, dirtyBefore, snapshotSafetyWorktree(t, repo.target), "dirty worktree removal")

	detachedBefore := snapshotSafetyWorktree(t, detachedPath)
	detachedStatus, detachedResponse := postSafetyRemoval(t, server.Client(), server.URL, detachedPath)
	if detachedStatus >= http.StatusBadRequest {
		t.Fatalf("clean detached worktree removal failed: %d: %s", detachedStatus, detachedResponse)
	}
	if _, err := os.Stat(detachedPath); !os.IsNotExist(err) {
		t.Fatalf("detached worktree directory still exists: %v", err)
	}
	if strings.TrimSpace(safetyGit(t, repo.root, "show-ref", "--verify", "refs/heads/"+safetyTopicBranch)) == "" {
		t.Fatal("removing the detached worktree unexpectedly removed the topic branch")
	}
	if got := safetyGit(t, repo.root, "worktree", "list", "--porcelain"); strings.Contains(got, "worktree "+detachedPath) {
		t.Fatalf("detached worktree remains registered after removal: %s", got)
	}
	if reflect.DeepEqual(detachedBefore.files, map[string]string{}) {
		t.Fatal("detached worktree snapshot unexpectedly had no files")
	}
}

func installIsolatedGitConfig(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	emptyConfig := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(emptyConfig, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", emptyConfig)
	t.Setenv("GIT_CONFIG_SYSTEM", filepath.Join(home, "no-system-config"))
	t.Setenv("GIT_CONFIG_PARAMETERS", "")
}

func newSafetyRepo(t *testing.T) safetyRepo {
	t.Helper()
	base := t.TempDir()
	repo := safetyRepo{
		root:   filepath.Join(base, "repository"),
		source: filepath.Join(base, "source workspace"),
		target: filepath.Join(base, "target workspace"),
	}
	if err := os.MkdirAll(repo.root, 0o755); err != nil {
		t.Fatal(err)
	}
	safetyGit(t, repo.root, "init", "-b", "main")
	safetyGit(t, repo.root, "config", "user.name", "Branchdock Safety Test")
	safetyGit(t, repo.root, "config", "user.email", "branchdock-safety@example.invalid")
	writeSafetyFile(t, filepath.Join(repo.root, "conflict.txt"), []byte("base conflict content\n"))
	writeSafetyFile(t, filepath.Join(repo.root, "tracked.txt"), []byte("base tracked\n"))
	safetyGit(t, repo.root, "add", "conflict.txt", "tracked.txt")
	safetyGit(t, repo.root, "commit", "-m", "safety test base")
	safetyGit(t, repo.root, "worktree", "add", "-b", safetyTopicBranch, repo.source, "main")
	safetyGit(t, repo.root, "worktree", "add", "-b", "safety/target", repo.target, "main")
	writeSafetyFile(t, filepath.Join(repo.source, "conflict.txt"), []byte("topic conflict content\n"))
	safetyGit(t, repo.source, "add", "conflict.txt")
	safetyGit(t, repo.source, "commit", "-m", "topic conflict")
	repo.topicHash = strings.TrimSpace(safetyGit(t, repo.source, "rev-parse", "HEAD"))
	return repo
}

func commitSafetyTargetChange(t *testing.T, repo safetyRepo) {
	t.Helper()
	writeSafetyFile(t, filepath.Join(repo.target, "conflict.txt"), []byte("target conflict content\n"))
	safetyGit(t, repo.target, "add", "conflict.txt")
	safetyGit(t, repo.target, "commit", "-m", "target conflict")
}

func snapshotSafetyWorktree(t *testing.T, root string) safetySnapshot {
	t.Helper()
	branch, branchErr := runSafetyGit(root, "symbolic-ref", "-q", "HEAD")
	if branchErr != nil {
		if exitErr, ok := branchErr.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			t.Fatalf("read symbolic HEAD: %v", branchErr)
		}
	}
	return safetySnapshot{
		head:      strings.TrimSpace(safetyGit(t, root, "rev-parse", "HEAD")),
		branch:    strings.TrimSpace(branch),
		refs:      safetyGit(t, root, "for-each-ref", "--format=%(refname)%00%(objectname)"),
		index:     safetyGit(t, root, "ls-files", "--stage", "-z"),
		status:    safetyGit(t, root, "status", "--porcelain=v1", "-z", "--untracked-files=all"),
		files:     safetyWorktreeFiles(t, root),
		operation: safetyOperationFiles(t, root),
	}
}

func safetyWorktreeFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		if entry.Name() == ".git" && entry.IsDir() {
			return filepath.SkipDir
		}
		if entry.Name() == ".git" && filepath.Dir(path) == root {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			files[filepath.ToSlash(relative)] = "symlink:" + target
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(relative)] = fmt.Sprintf("%#o:", info.Mode().Perm()) + string(content)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot worktree files: %v", err)
	}
	return files
}

func safetyOperationFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	operationPaths := []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"}
	files := make(map[string]string)
	for _, operation := range operationPaths {
		path := strings.TrimSpace(safetyGit(t, root, "rev-parse", "--git-path", operation))
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatalf("inspect Git operation marker %s: %v", operation, err)
		}
		if !info.IsDir() {
			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read Git operation marker %s: %v", operation, err)
			}
			files[operation] = string(content)
			continue
		}
		files[operation+"/"] = "directory"
		if err := filepath.WalkDir(path, func(child string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if child == path {
				return nil
			}
			relative, err := filepath.Rel(path, child)
			if err != nil {
				return err
			}
			key := operation + "/" + filepath.ToSlash(relative)
			if entry.IsDir() {
				files[key+"/"] = "directory"
				return nil
			}
			content, err := os.ReadFile(child)
			if err != nil {
				return err
			}
			files[key] = string(content)
			return nil
		}); err != nil {
			t.Fatalf("snapshot Git operation marker %s: %v", operation, err)
		}
	}
	return files
}

func safetyGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	output, err := runSafetyGit(directory, args...)
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, output)
	}
	return output
}

func runSafetyGit(directory string, args ...string) (string, error) {
	command := exec.Command("git", args...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	return string(output), err
}

func requireSafetyGitFailure(t *testing.T, directory string, args ...string) {
	t.Helper()
	output, err := runSafetyGit(directory, args...)
	if err == nil {
		t.Fatalf("git %s unexpectedly succeeded", strings.Join(args, " "))
	}
	if strings.TrimSpace(output) == "" {
		t.Fatalf("git %s failed without diagnostic output", strings.Join(args, " "))
	}
}

func writeSafetyFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func safetyJSON(t *testing.T, value any) []byte {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func postSafetyRemoval(t *testing.T, client *http.Client, serverURL, path string) (int, []byte) {
	t.Helper()
	return apiResponse(t, client, http.MethodPost, serverURL+"/api/worktrees/remove", safetyJSON(t, map[string]any{
		"path": path, "confirmed": true,
	}))
}

func assertSafetySnapshotEqual(t *testing.T, expected, actual safetySnapshot, operation string) {
	t.Helper()
	if !reflect.DeepEqual(expected, actual) {
		t.Fatalf("%s changed Git or worktree state:\nexpected: %#v\nactual:   %#v", operation, expected, actual)
	}
}

func containsSafetyString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
