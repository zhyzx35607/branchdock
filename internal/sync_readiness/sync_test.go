package sync_readiness_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unicode"

	"github.com/zhyzx35607/branchdock/internal/sync_readiness"
)

func TestInspectLocalStatesAndDirection(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		ahead  int
		behind int
	}{
		{name: "synced"},
		{name: "ahead", ahead: 2},
		{name: "behind", behind: 3},
		{name: "diverged", ahead: 2, behind: 3},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			repo := newSyncReadinessRepo(t)
			syncReadinessGit(t, repo, "switch", "--quiet", "-c", "feature/readiness")
			for count := 0; count < testCase.ahead; count++ {
				syncReadinessCommit(t, repo, fmt.Sprintf("feature %d", count))
			}
			syncReadinessGit(t, repo, "switch", "--quiet", "main")
			for count := 0; count < testCase.behind; count++ {
				syncReadinessCommit(t, repo, fmt.Sprintf("main %d", count))
			}
			syncReadinessGit(t, repo, "switch", "--quiet", "feature/readiness")
			before := snapshotSyncReadinessRepo(t, repo)
			for _, current := range []string{"", "HEAD", "feature/readiness", "refs/heads/feature/readiness"} {
				for _, target := range []string{"main", "refs/heads/main"} {
					status, err := sync_readiness.Inspect(repo, current, target)
					if err != nil {
						t.Fatalf("Inspect(%q, %q): %v", current, target, err)
					}
					if status.Status != testCase.name || status.Ahead != testCase.ahead || status.Behind != testCase.behind || status.Reason != "" {
						t.Errorf("Inspect(%q, %q) = %+v; want %s ahead=%d behind=%d", current, target, status, testCase.name, testCase.ahead, testCase.behind)
					}
					if status.Current != "feature/readiness" || status.CurrentRef != "refs/heads/feature/readiness" || status.TargetRef != "refs/heads/main" || status.Target != target {
						t.Errorf("unexpected comparison identity: %+v", status)
					}
					assertSyncReadinessChinese(t, status)
					if !strings.Contains(status.Message, "未执行 fetch") || !strings.Contains(status.Message, "不代表实时远端状态") {
						t.Errorf("comparison omits local-snapshot limitation: %s", status.Message)
					}
					mergeCommand := syncReadinessMergeCommand(status)
					if testCase.behind == 0 && mergeCommand != "" {
						t.Errorf("up-to-date branch offers a merge: %s", mergeCommand)
					}
					if testCase.behind > 0 && mergeCommand == "" {
						t.Errorf("checked-out branch omits manual merge suggestion: %+v", status.Commands)
					}
					if testCase.behind > 0 && strings.Contains(mergeCommand, "--ff-only") != (testCase.ahead == 0) {
						t.Errorf("incorrect fast-forward advice for %s: %s", testCase.name, mergeCommand)
					}
				}
			}
			reverse, err := sync_readiness.Inspect(repo, "main", "feature/readiness")
			if err != nil || reverse.Ahead != testCase.behind || reverse.Behind != testCase.ahead {
				t.Errorf("reverse comparison does not reverse counts: status=%+v err=%v", reverse, err)
			}
			if command := syncReadinessMergeCommand(reverse); command != "" {
				t.Errorf("non-checked-out current branch offers unsafe merge: %s", command)
			}
			assertSyncReadinessRepoUnchanged(t, repo, before)
		})
	}
}

func TestInspectUnavailableComparisonsAreNotErrors(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		current string
		target  string
		reason  string
		setup   func(*testing.T, string)
	}{
		{name: "missing current", current: "missing/current", target: "main", reason: "missing_current"},
		{name: "missing target", target: "missing", reason: "missing_target"},
		{name: "missing remote", target: "refs/remotes/origin/main", reason: "missing_remote"},
		{name: "missing upstream", reason: "no_upstream"},
		{
			name: "missing remote ref", target: "origin/main", reason: "missing_target",
			setup: func(t *testing.T, repo string) {
				syncReadinessGit(t, repo, "remote", "add", "origin", filepath.Join(t.TempDir(), "unfetched.git"))
			},
		},
		{
			name: "unfetched upstream", reason: "missing_target",
			setup: func(t *testing.T, repo string) {
				syncReadinessGit(t, repo, "remote", "add", "origin", filepath.Join(t.TempDir(), "unfetched.git"))
				syncReadinessGit(t, repo, "config", "branch.main.remote", "origin")
				syncReadinessGit(t, repo, "config", "branch.main.merge", "refs/heads/main")
			},
		},
		{
			name: "detached HEAD", target: "main", reason: "detached_head",
			setup: func(t *testing.T, repo string) {
				syncReadinessGit(t, repo, "switch", "--quiet", "--detach")
			},
		},
		{
			name: "unrelated histories", target: "main", reason: "unrelated_histories",
			setup: func(t *testing.T, repo string) {
				syncReadinessGit(t, repo, "switch", "--quiet", "--orphan", "isolated")
				syncReadinessCommit(t, repo, "unrelated root")
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			repo := newSyncReadinessRepo(t)
			if testCase.setup != nil {
				testCase.setup(t, repo)
			}
			before := snapshotSyncReadinessRepo(t, repo)
			status, err := sync_readiness.Inspect(repo, testCase.current, testCase.target)
			if err != nil {
				t.Fatalf("unavailable comparison returned an error: %v", err)
			}
			if status.Status != "uncomparable" || status.Reason != testCase.reason || status.Ahead != 0 || status.Behind != 0 {
				t.Errorf("unexpected unavailable status: %+v; want reason %s", status, testCase.reason)
			}
			assertSyncReadinessChinese(t, status)
			if command := syncReadinessMergeCommand(status); command != "" {
				t.Errorf("unavailable comparison offers unsafe merge: %s", command)
			}
			assertSyncReadinessRepoUnchanged(t, repo, before)
		})
	}
	t.Run("unborn current branch", func(t *testing.T) {
		repo := t.TempDir()
		syncReadinessGit(t, repo, "init", "--quiet", "--initial-branch=main")
		status, err := sync_readiness.Inspect(repo, "", "main")
		if err != nil || status.Status != "uncomparable" || status.Reason != "unborn_branch" {
			t.Errorf("unborn current branch: status=%+v err=%v", status, err)
		}
		assertSyncReadinessChinese(t, status)
	})
}

func TestInspectRejectsInvalidInputs(t *testing.T) {
	repo := newSyncReadinessRepo(t)
	for _, testCase := range []struct {
		name    string
		repo    string
		current string
		target  string
	}{
		{name: "empty path", target: "main"},
		{name: "blank path", repo: " \t", target: "main"},
		{name: "missing path", repo: filepath.Join(t.TempDir(), "missing"), target: "main"},
		{name: "non Git path", repo: t.TempDir(), target: "main"},
		{name: "invalid current", repo: repo, current: "feature/../invalid", target: "main"},
		{name: "current must be local", repo: repo, current: "refs/remotes/origin/main", target: "main"},
		{name: "invalid target", repo: repo, target: "main..other"},
		{name: "target revision expression", repo: repo, target: "main~1"},
		{name: "unsupported namespace", repo: repo, target: "refs/tags/v1"},
		{name: "newline target", repo: repo, target: "main\nother"},
		{name: "NUL target", repo: repo, target: "main\x00other"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if status, err := sync_readiness.Inspect(testCase.repo, testCase.current, testCase.target); err == nil {
				t.Errorf("invalid parameters unexpectedly accepted: %+v", status)
			}
		})
	}
}

func TestInspectRemoteUsesLocalSnapshotAndPreservesDirtyRepository(t *testing.T) {
	repo := newSyncReadinessRepo(t)
	remote := filepath.Join(t.TempDir(), "origin's remote.git")
	syncReadinessGit(t, repo, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	syncReadinessGit(t, repo, "remote", "add", "origin", remote)
	syncReadinessGit(t, repo, "push", "--quiet", "--set-upstream", "origin", "main")
	syncReadinessGit(t, repo, "switch", "--quiet", "-c", "feature/readiness", "--track", "origin/main")
	publisher := filepath.Join(t.TempDir(), "publisher")
	syncReadinessGit(t, repo, "clone", "--quiet", remote, publisher)
	syncReadinessIdentity(t, publisher)
	syncReadinessCommit(t, publisher, "new remote commit")
	syncReadinessGit(t, publisher, "push", "--quiet", "origin", "main")
	writeSyncReadinessFile(t, repo, "base.txt", "staged change\n")
	syncReadinessGit(t, repo, "add", "base.txt")
	writeSyncReadinessFile(t, repo, "base.txt", "unstaged change\n")
	writeSyncReadinessFile(t, repo, "untracked note.txt", "do not touch\n")
	writeSyncReadinessFile(t, repo, filepath.Join(".git", "FETCH_HEAD"), "preserve FETCH_HEAD without fetching\n")
	before := snapshotSyncReadinessRepo(t, repo)
	for _, target := range []string{"", "origin/main", "refs/remotes/origin/main"} {
		status, err := sync_readiness.Inspect(repo, "", target)
		if err != nil || status.Status != "synced" || status.Ahead != 0 || status.Behind != 0 || status.TargetRef != "refs/remotes/origin/main" {
			t.Errorf("stale local remote ref should remain synced for target %q: status=%+v err=%v", target, status, err)
		}
		assertSyncReadinessChinese(t, status)
	}
	if after := snapshotSyncReadinessRepo(t, repo); !reflect.DeepEqual(after, before) {
		t.Error("Inspect fetched or changed refs, index, config, FETCH_HEAD, or worktree")
	}
	syncReadinessGit(t, repo, "fetch", "--quiet", "--", "origin")
	afterFetch := snapshotSyncReadinessRepo(t, repo)
	status, err := sync_readiness.Inspect(repo, "", "")
	if err != nil || status.Status != "behind" || status.Ahead != 0 || status.Behind != 1 {
		t.Errorf("explicitly refreshed upstream not compared correctly: status=%+v err=%v", status, err)
	}
	if !strings.Contains(syncReadinessMergeCommand(status), "merge --ff-only -- 'refs/remotes/origin/main'") {
		t.Errorf("remote behind state omits explicit manual fast-forward command: %+v", status.Commands)
	}
	if after := snapshotSyncReadinessRepo(t, repo); !reflect.DeepEqual(after, afterFetch) {
		t.Error("Inspect mutated dirty repository after explicit fetch")
	}
}

func TestInspectSuggestedCommandsAreShellSafe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("suggested POSIX shell commands require a POSIX shell")
	}
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("POSIX shell is unavailable")
	}
	repo := newSyncReadinessRepo(t)
	current := "feature/quote'price$USD;printf${IFS}bad"
	target := "base/quote'price$USD;printf${IFS}bad"
	syncReadinessGit(t, repo, "branch", target)
	syncReadinessGit(t, repo, "switch", "--quiet", "-c", current)
	syncReadinessCommit(t, repo, "current commit")
	syncReadinessGit(t, repo, "switch", "--quiet", target)
	syncReadinessCommit(t, repo, "target commit")
	syncReadinessGit(t, repo, "switch", "--quiet", current)
	status, err := sync_readiness.Inspect(repo, "", target)
	if err != nil || status.Status != "diverged" {
		t.Fatalf("special branch comparison failed: status=%+v err=%v", status, err)
	}
	remote := "remote'quote;printf${IFS}bad"
	unavailable, err := sync_readiness.Inspect(repo, "", "refs/remotes/"+remote+"/main")
	if err != nil || unavailable.Reason != "missing_remote" {
		t.Fatalf("special missing remote comparison failed: status=%+v err=%v", unavailable, err)
	}
	bin := t.TempDir()
	argumentPath := filepath.Join(t.TempDir(), "git arguments")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!"+shell+"\nprintf '%s\\000' \"$@\" > \"$BRANCHDOCK_SYNC_ARGS\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	commands := append(append([]sync_readiness.Command{}, status.Commands...), unavailable.Commands...)
	foundLog, foundMerge, foundFetch := false, false, false
	for _, suggestion := range commands {
		if err := os.Remove(argumentPath); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		command := exec.Command(shell, "-c", suggestion.Command)
		command.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "BRANCHDOCK_SYNC_ARGS="+argumentPath)
		output, err := command.CombinedOutput()
		if err != nil || len(output) != 0 {
			t.Fatalf("suggestion is not safely copyable: %q output=%q err=%v", suggestion.Command, output, err)
		}
		captured, err := os.ReadFile(argumentPath)
		if err != nil {
			t.Fatal(err)
		}
		arguments := strings.Split(strings.TrimSuffix(string(captured), "\x00"), "\x00")
		if len(arguments) < 3 || arguments[0] != "-C" || arguments[1] != repo {
			t.Fatalf("quoted repository path changed: %q", arguments)
		}
		switch arguments[2] {
		case "log":
			foundLog = true
			expected := []string{"-C", repo, "log", "--oneline", "--left-right", "refs/heads/" + current + "...refs/heads/" + target, "--"}
			if !reflect.DeepEqual(arguments, expected) {
				t.Errorf("shell changed literal branch range: got %q want %q", arguments, expected)
			}
		case "merge":
			foundMerge = true
			expected := []string{"-C", repo, "merge", "--", "refs/heads/" + target}
			if !reflect.DeepEqual(arguments, expected) {
				t.Errorf("shell changed literal merge target: got %q want %q", arguments, expected)
			}
		case "fetch":
			foundFetch = true
			expected := []string{"-C", repo, "fetch", "--prune", "--", remote}
			if !reflect.DeepEqual(arguments, expected) {
				t.Errorf("shell changed literal remote name: got %q want %q", arguments, expected)
			}
		}
	}
	if !foundLog || !foundMerge || !foundFetch {
		t.Errorf("commands did not exercise branch range, merge, and remote quoting: log=%t merge=%t fetch=%t", foundLog, foundMerge, foundFetch)
	}
}

func newSyncReadinessRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo's work tree")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	syncReadinessGit(t, repo, "init", "--quiet", "--initial-branch=main")
	syncReadinessIdentity(t, repo)
	writeSyncReadinessFile(t, repo, "base.txt", "initial\n")
	syncReadinessGit(t, repo, "add", "base.txt")
	syncReadinessCommit(t, repo, "initial commit")
	return repo
}

func syncReadinessIdentity(t *testing.T, repo string) {
	t.Helper()
	syncReadinessGit(t, repo, "config", "user.name", "Branchdock Sync Test")
	syncReadinessGit(t, repo, "config", "user.email", "sync-test@example.invalid")
}

func syncReadinessCommit(t *testing.T, repo, message string) {
	t.Helper()
	syncReadinessGit(t, repo, "commit", "--quiet", "--allow-empty", "-m", message)
}

func syncReadinessGit(t *testing.T, repo string, arguments ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", repo}, arguments...)...)
	command.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q failed: %v\n%s", arguments, err, output)
	}
	return string(output)
}

func writeSyncReadinessFile(t *testing.T, repo, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func snapshotSyncReadinessRepo(t *testing.T, repo string) map[string]string {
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

func assertSyncReadinessRepoUnchanged(t *testing.T, repo string, before map[string]string) {
	t.Helper()
	after := snapshotSyncReadinessRepo(t, repo)
	for path, content := range before {
		if actual, exists := after[path]; !exists {
			t.Errorf("Inspect removed repository file %q", path)
		} else if actual != content {
			t.Errorf("Inspect changed repository file %q", path)
		}
	}
	for path := range after {
		if _, exists := before[path]; !exists {
			t.Errorf("Inspect added repository file %q", path)
		}
	}
}

func assertSyncReadinessChinese(t *testing.T, status sync_readiness.Status) {
	t.Helper()
	if !strings.ContainsFunc(status.Message, func(character rune) bool { return unicode.Is(unicode.Han, character) }) {
		t.Errorf("status message is not Chinese: %q", status.Message)
	}
	if len(status.Commands) == 0 {
		t.Error("status omits copyable troubleshooting or review commands")
	}
	for _, command := range status.Commands {
		if command.Command == "" || !strings.ContainsFunc(command.Label, func(character rune) bool { return unicode.Is(unicode.Han, character) }) {
			t.Errorf("command is empty or lacks a Chinese label: %+v", command)
		}
	}
}

func syncReadinessMergeCommand(status sync_readiness.Status) string {
	for _, command := range status.Commands {
		if strings.Contains(command.Command, " merge ") {
			return command.Command
		}
	}
	return ""
}
