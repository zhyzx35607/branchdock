package compare_link

import (
	"errors"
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

func initTestRepository(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitTest(t, repo, "init", "--quiet")
	return filepath.Clean(repo)
}

func runGitTest(t *testing.T, repo string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = repo
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
}
