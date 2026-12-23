package compare_link

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRemoteVariants(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "https", raw: "https://github.com/octo/project.git", want: "octo/project"},
		{name: "https without suffix", raw: "https://github.com/octo/project", want: "octo/project"},
		{name: "https with trailing slash", raw: "https://github.com/octo/project.git/", want: "octo/project"},
		{name: "scp ssh", raw: "git@github.com:octo/project.git", want: "octo/project"},
		{name: "ssh url", raw: "ssh://git@github.com/octo/project.git", want: "octo/project"},
		{name: "credentials are discarded", raw: "https://token:secret@github.com/octo/project.git", want: "octo/project"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			remote, err := ParseRemote(test.raw)
			if err != nil {
				t.Fatalf("ParseRemote() error = %v", err)
			}
			if got := remote.Owner + "/" + remote.Repository; got != test.want {
				t.Fatalf("owner/repository = %q, want %q", got, test.want)
			}
			if remote.URL != "https://github.com/"+test.want {
				t.Fatalf("URL = %q, want credential-free canonical URL", remote.URL)
			}
			if test.name == "credentials are discarded" && remote.URL == test.raw {
				t.Fatal("returned URL retained credentials")
			}
		})
	}
}

func TestParseRemoteRejectsOtherHostAndMalformedPath(t *testing.T) {
	if _, err := ParseRemote("https://gitlab.com/octo/project.git"); !errors.Is(err, ErrNotGitHub) {
		t.Fatalf("non-GitHub error = %v, want ErrNotGitHub", err)
	}
	for _, raw := range []string{
		"file://github.com/octo/project.git",
		"ftp://github.com/octo/project.git",
		"https://github.com/octo/project/extra.git",
		"https://github.com/octo/project?token=secret",
		"https://github.com/octo/project#fragment",
	} {
		if _, err := ParseRemote(raw); err == nil {
			t.Fatalf("ParseRemote(%q) succeeded for malformed remote", raw)
		}
	}
}

func TestParseRemoteErrorsDoNotExposeCredentials(t *testing.T) {
	_, err := ParseRemote("https://token:secret@github.com/octo/invalid%zz")
	if err == nil {
		t.Fatal("ParseRemote() succeeded for malformed URL")
	}
	if strings.Contains(err.Error(), "token") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("ParseRemote() exposed credentials in error %q", err)
	}
}

func TestCompareURLEscapesBranches(t *testing.T) {
	repo := initTestRepository(t)
	runGitTest(t, repo, "remote", "add", "origin", "git@github.com:octo/project.git")
	got, err := CompareURL(repo, "release/1+2", "feature/login#fragment%+value")
	if err != nil {
		t.Fatalf("CompareURL() error = %v", err)
	}
	want := "https://github.com/octo/project/compare/release%2F1+2...feature%2Flogin%23fragment%25+value"
	if got != want {
		t.Fatalf("CompareURL() = %q, want %q", got, want)
	}
}

func TestCompareURLNoRemote(t *testing.T) {
	repo := initTestRepository(t)
	_, err := CompareURL(repo, "main", "feature")
	if !errors.Is(err, ErrNoRemote) {
		t.Fatalf("CompareURL() error = %v, want ErrNoRemote", err)
	}
}

func TestCompareURLRejectsNonGitHubRemote(t *testing.T) {
	repo := initTestRepository(t)
	runGitTest(t, repo, "remote", "add", "origin", "https://gitlab.com/octo/project.git")
	_, err := CompareURL(repo, "main", "feature")
	if !errors.Is(err, ErrNotGitHub) {
		t.Fatalf("CompareURL() error = %v, want ErrNotGitHub", err)
	}
}

func TestCompareURLPrefersOriginGitHubRemote(t *testing.T) {
	repo := initTestRepository(t)
	runGitTest(t, repo, "remote", "add", "upstream", "https://github.com/upstream/project.git")
	runGitTest(t, repo, "remote", "add", "origin", "git@github.com:octo/project.git")
	got, err := CompareURL(repo, "main", "feature/foo")
	if err != nil {
		t.Fatalf("CompareURL() error = %v", err)
	}
	want := "https://github.com/octo/project/compare/main...feature%2Ffoo"
	if got != want {
		t.Fatalf("CompareURL() = %q, want %q", got, want)
	}
}

func TestCompareURLRejectsNonGitHubOriginWithGitHubUpstream(t *testing.T) {
	repo := initTestRepository(t)
	runGitTest(t, repo, "remote", "add", "origin", "https://gitlab.com/octo/project.git")
	runGitTest(t, repo, "remote", "add", "upstream", "https://github.com/octo/project.git")
	_, err := CompareURL(repo, "main", "feature")
	if !errors.Is(err, ErrNotGitHub) {
		t.Fatalf("CompareURL() error = %v, want ErrNotGitHub for origin", err)
	}
}

func TestCompareURLUsesGitHubRemoteWhenOriginIsAbsent(t *testing.T) {
	repo := initTestRepository(t)
	runGitTest(t, repo, "remote", "add", "upstream", "ssh://git@github.com/octo/project.git")
	got, err := CompareURL(repo, "main", "feature")
	if err != nil {
		t.Fatalf("CompareURL() error = %v", err)
	}
	want := "https://github.com/octo/project/compare/main...feature"
	if got != want {
		t.Fatalf("CompareURL() = %q, want %q", got, want)
	}
}

func TestFileCompareURLAnchorsExactPath(t *testing.T) {
	repo := initTestRepository(t)
	runGitTest(t, repo, "remote", "add", "origin", "git@github.com:octo/project.git")
	got, err := FileCompareURL(repo, "main", "feature/foo", "src/文件 [v1]#%.go")
	if err != nil {
		t.Fatalf("FileCompareURL() error = %v", err)
	}
	want := "https://github.com/octo/project/compare/main...feature%2Ffoo#diff-cc3473ee83e14e3381e875afa6cac5621b33f83c4d1f45dc4ac2ad026e723364"
	if got != want {
		t.Fatalf("FileCompareURL() = %q, want %q", got, want)
	}
}

func TestFileURLAnchorsExactPathAndHandlesEmptyCompareURL(t *testing.T) {
	const path = "src/文件 [v1]#%.go"
	const compareURL = "https://github.com/octo/project/compare/main...feature"
	want := compareURL + "#diff-cc3473ee83e14e3381e875afa6cac5621b33f83c4d1f45dc4ac2ad026e723364"
	if got := FileURL(compareURL, path); got != want {
		t.Fatalf("FileURL() = %q, want %q", got, want)
	}
	if got := FileURL("", path); got != "" {
		t.Fatalf("FileURL() with empty compare URL = %q, want empty string", got)
	}
}

func TestFileCompareURLReturnsRemoteError(t *testing.T) {
	got, err := FileCompareURL(initTestRepository(t), "main", "feature", "file.go")
	if got != "" || !errors.Is(err, ErrNoRemote) {
		t.Fatalf("FileCompareURL() = %q, %v, want empty URL and ErrNoRemote", got, err)
	}
}

func TestFileCommandQuotesArguments(t *testing.T) {
	got := FileCommand("/tmp/octo's repo", "main...feature/o'clock", "new/my file's [x].go", "old/:(glob)*.go")
	want := `git -C '/tmp/octo'"'"'s repo' --literal-pathspecs diff --no-ext-diff --no-textconv -M --end-of-options 'main...feature/o'"'"'clock' -- 'old/:(glob)*.go' 'new/my file'"'"'s [x].go'`
	if got != want {
		t.Fatalf("FileCommand() = %q, want %q", got, want)
	}
}

func TestFileCommandUsesOnePathWithoutRename(t *testing.T) {
	const path = "file.go"
	for _, oldPath := range []string{"", path} {
		got := FileCommand("/tmp/repo", "HEAD", path, oldPath)
		want := "git -C '/tmp/repo' --literal-pathspecs diff --no-ext-diff --no-textconv -M --end-of-options 'HEAD' -- 'file.go'"
		if got != want {
			t.Fatalf("FileCommand() = %q with oldPath %q, want %q", got, oldPath, want)
		}
	}
}

func TestFileCommandRunsForModifiedDeletedAndRenamedFiles(t *testing.T) {
	repo := initTestRepository(t)
	modifiedPath := "-odd's\nname [literal].go"
	deletedPath := "deleted.go"
	oldRenamedPath := "old/renamed.go"
	newRenamedPath := "new/renamed.go"
	writeTestFile(t, repo, modifiedPath, "before modification\n")
	writeTestFile(t, repo, deletedPath, "deleted contents\n")
	writeTestFile(t, repo, oldRenamedPath, "same rename contents\n")
	runGitTest(t, repo, "add", "--", modifiedPath, deletedPath, oldRenamedPath)
	runGitTest(t, repo, "-c", "user.name=Branchdock test", "-c", "user.email=test@example.invalid", "commit", "--quiet", "-m", "initial")

	writeTestFile(t, repo, modifiedPath, "after modification\n")
	if err := os.Remove(filepath.Join(repo, filepath.FromSlash(deletedPath))); err != nil {
		t.Fatalf("remove deleted file: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "new"), 0o755); err != nil {
		t.Fatalf("create rename directory: %v", err)
	}
	if err := os.Rename(filepath.Join(repo, "old", "renamed.go"), filepath.Join(repo, "new", "renamed.go")); err != nil {
		t.Fatalf("rename file: %v", err)
	}

	tests := []struct {
		name    string
		path    string
		oldPath string
		content string
	}{
		{name: "modified file with shell and pathspec metacharacters", path: modifiedPath, content: "after modification"},
		{name: "deleted file", path: deletedPath, content: "deleted contents"},
		{name: "renamed file", path: newRenamedPath, oldPath: oldRenamedPath, content: "same rename contents"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			output := runDiffCommand(t, FileCommand(repo, "HEAD", test.path, test.oldPath))
			if !strings.Contains(output, test.content) {
				t.Fatalf("diff output %q does not contain %q", output, test.content)
			}
		})
	}
}

func TestUntrackedFileCommandRunsForOptionLikeAndShellSensitivePaths(t *testing.T) {
	repo := initTestRepository(t)
	tests := []struct {
		path    string
		content string
	}{
		{path: "-", content: "dash file contents"},
		{path: "-leading", content: "leading hyphen contents"},
		{path: "odd's\nname [literal].go", content: "shell-sensitive path contents"},
	}
	for _, test := range tests {
		writeTestFile(t, repo, test.path, test.content+"\n")
		output := runDiffCommand(t, UntrackedFileCommand(repo, test.path))
		if !strings.Contains(output, test.content) {
			t.Fatalf("diff output for path %q is %q, want it to contain %q", test.path, output, test.content)
		}
	}
}

func initTestRepository(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitTest(t, repo, "init", "--quiet")
	return filepath.Clean(repo)
}

func writeTestFile(t *testing.T, repo, path, content string) {
	t.Helper()
	file := filepath.Join(repo, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatalf("create parent directory for %q: %v", path, err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatalf("write file %q: %v", path, err)
	}
}

func runDiffCommand(t *testing.T, command string) string {
	t.Helper()
	output, err := exec.Command("sh", "-c", command).CombinedOutput()
	if err == nil {
		return string(output)
	}
	if exitError, ok := err.(*exec.ExitError); !ok || exitError.ExitCode() != 1 {
		t.Fatalf("diff command error = %v, output = %q, want exit status 1", err, output)
	}
	return string(output)
}

func runGitTest(t *testing.T, repo string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = repo
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
}
