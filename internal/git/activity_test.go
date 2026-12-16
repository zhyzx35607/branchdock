package git

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestListBranchActivityOrdersByCommitTimeAndIncludesMetadata(t *testing.T) {
	repoPath := setupStatusRepository(t)
	gitStatus(t, repoPath, "switch", "-c", "offset-older")
	commitActivityAtTime(t, repoPath, "older subject", "2030-01-02T00:00:00+14:00")
	gitStatus(t, repoPath, "switch", "main")
	gitStatus(t, repoPath, "switch", "-c", "newer")
	commitActivityAtTime(t, repoPath, "newer subject", "2030-01-01T12:00:00+00:00")
	gitStatus(t, repoPath, "update-ref", "refs/remotes/origin/remote-only", "HEAD")

	beforeBranch := string(gitOutput(t, repoPath, "branch", "--show-current"))
	beforeHead := string(gitOutput(t, repoPath, "rev-parse", "HEAD"))
	beforeRefs := gitOutput(t, repoPath, "for-each-ref", "--format=%(refname) %(objectname)")

	activities, err := ListBranchActivity(repoPath)
	if err != nil {
		t.Fatalf("ListBranchActivity() error = %v", err)
	}
	wantBranches := []string{"newer", "offset-older", "main"}
	gotBranches := make([]string, len(activities))
	for index, activity := range activities {
		gotBranches[index] = activity.Branch
	}
	if !reflect.DeepEqual(gotBranches, wantBranches) {
		t.Fatalf("branch order = %v, want %v", gotBranches, wantBranches)
	}

	for _, want := range []struct {
		branch  string
		subject string
	}{
		{branch: "newer", subject: "newer subject"},
		{branch: "offset-older", subject: "older subject"},
		{branch: "main", subject: "initial commit"},
	} {
		var activity BranchActivity
		for _, got := range activities {
			if got.Branch == want.branch {
				activity = got
				break
			}
		}
		if activity.LastCommit != string(gitOutput(t, repoPath, "rev-parse", "refs/heads/"+want.branch)) {
			t.Errorf("%s last commit hash = %q, want branch head", want.branch, activity.LastCommit)
		}
		if activity.LastCommitMessage != want.subject {
			t.Errorf("%s subject = %q, want %q", want.branch, activity.LastCommitMessage, want.subject)
		}
		wantCommitTime := string(gitOutput(t, repoPath, "show", "-s", "--format=%cI", "refs/heads/"+want.branch))
		if activity.LastCommitTime != wantCommitTime {
			t.Errorf("%s commit time = %q, want %q", want.branch, activity.LastCommitTime, wantCommitTime)
		}
	}

	encoded, err := json.Marshal(activities[0])
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	for _, field := range []string{"branch", "last_commit", "last_commit_time", "last_commit_message"} {
		if _, ok := fields[field]; !ok {
			t.Errorf("JSON field %q is missing from %s", field, encoded)
		}
	}

	if got := string(gitOutput(t, repoPath, "branch", "--show-current")); got != beforeBranch {
		t.Errorf("current branch changed from %q to %q", beforeBranch, got)
	}
	if got := string(gitOutput(t, repoPath, "rev-parse", "HEAD")); got != beforeHead {
		t.Errorf("HEAD changed from %q to %q", beforeHead, got)
	}
	if got := gitOutput(t, repoPath, "for-each-ref", "--format=%(refname) %(objectname)"); !bytes.Equal(got, beforeRefs) {
		t.Errorf("refs changed during listing: before %q, after %q", beforeRefs, got)
	}
}

func TestListBranchActivityRejectsEmptyAndInvalidRepositories(t *testing.T) {
	if _, err := ListBranchActivity(" "); err == nil {
		t.Fatal("ListBranchActivity() error = nil for empty path")
	}
	if _, err := ListBranchActivity(filepath.Join(t.TempDir(), "not-a-repository")); err == nil {
		t.Fatal("ListBranchActivity() error = nil for invalid repository")
	}

	emptyRepo := filepath.Join(t.TempDir(), "empty-repository")
	if err := os.Mkdir(emptyRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitStatus(t, emptyRepo, "init", "-q")
	if _, err := ListBranchActivity(emptyRepo); err == nil {
		t.Fatal("ListBranchActivity() error = nil for repository without local branches")
	}
}

func commitActivityAtTime(t *testing.T, repoPath, subject, date string) {
	t.Helper()
	command := exec.Command("git", "-C", repoPath, "-c", "user.name=Activity Test", "-c", "user.email=activity-test@example.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", subject, "--date", date)
	command.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+date)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git commit at %q failed: %v\n%s", date, err, output)
	}
}
