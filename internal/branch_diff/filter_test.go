package branch_diff_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_diff"
	"github.com/zhyzx35607/branchdock/internal/branch_review"
)

func TestResultFilterKeepsMatchingPatchAndComparisonMetadata(t *testing.T) {
	repo := initRepo(t)
	write(t, repo, "src/main.go", "before\n")
	write(t, repo, "docs/old[1].TXT", "rename contents\n")
	write(t, repo, "shared.txt", "common\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "base")
	git(t, repo, "switch", "-q", "-c", "feature")
	write(t, repo, "src/main.go", "after\nextra\n")
	git(t, repo, "mv", "docs/old[1].TXT", "docs/new[1].md")
	writeBytes(t, repo, "assets/binary.dat", []byte{0, 0x10, 0x80, 0xff})
	write(t, repo, "README.md", "feature documentation\n")
	write(t, repo, "config/app.yaml", "enabled: true\n")
	write(t, repo, "shared.txt", "feature conflict\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "feature changes")
	git(t, repo, "switch", "-q", "main")
	write(t, repo, "shared.txt", "base conflict\n")
	git(t, repo, "commit", "-qam", "base changes")
	write(t, repo, "local.txt", "staged\n")
	git(t, repo, "add", "local.txt")
	write(t, repo, "local.txt", "unstaged\n")
	write(t, repo, "untracked.txt", "local untracked\n")
	before := snapshotRepository(t, repo)

	original, err := branch_diff.Compare(repo, "main", "feature")
	if err != nil {
		t.Fatal(err)
	}
	if original.TotalFiles != 6 || !original.Conflicted || !reflect.DeepEqual(original.ConflictFiles, []string{"shared.txt"}) || original.Commits != 1 {
		t.Fatalf("comparison metadata incorrect: %+v", original)
	}
	files := make(map[string]branch_diff.FileStat, len(original.Files))
	for index := range original.Files {
		original.Files[index].ViewURL = "https://example.invalid/" + original.Files[index].Path
		original.Files[index].ViewError = "comparison fallback"
		original.Files[index].ViewCommand = "git diff -- " + original.Files[index].Path
		files[original.Files[index].Path] = original.Files[index]
	}
	originalFiles := append([]branch_diff.FileStat(nil), original.Files...)
	originalPatch := original.Patch
	tests := []struct {
		name       string
		filter     branch_review.FileFilter
		paths      []string
		insertions int
		deletions  int
		contains   []string
	}{
		{
			name: "combined categories", filter: branch_review.FileFilter{Paths: []string{"src/"}, Extensions: []string{".GO"}, Type: branch_review.FileTypeCode},
			paths: []string{"src/main.go"}, insertions: 2, deletions: 1, contains: []string{"+after", "+extra"},
		},
		{
			name: "old rename path", filter: branch_review.FileFilter{Paths: []string{"old[1]"}, Extensions: []string{"txt"}},
			paths: []string{"docs/new[1].md"}, contains: []string{"rename from docs/old[1].TXT", "rename to docs/new[1].md"},
		},
		{
			name: "binary", filter: branch_review.FileFilter{Extensions: []string{"DAT"}},
			paths: []string{"assets/binary.dat"}, contains: []string{"GIT binary patch"},
		},
		{
			name: "multiple paths", filter: branch_review.FileFilter{Paths: []string{"src/", "old[1]", "binary.dat"}},
			paths: []string{"assets/binary.dat", "docs/new[1].md", "src/main.go"}, insertions: 2, deletions: 1,
			contains: []string{"GIT binary patch", "rename from docs/old[1].TXT", "+after"},
		},
		{name: "no matches", filter: branch_review.FileFilter{Paths: []string{"missing"}}, paths: []string{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := original.Filter(repo, test.filter)
			if err != nil {
				t.Fatal(err)
			}
			want := original
			want.Files = make([]branch_diff.FileStat, 0, len(test.paths))
			for _, path := range test.paths {
				want.Files = append(want.Files, files[path])
			}
			want.Insertions = test.insertions
			want.Deletions = test.deletions
			want.Patch = got.Patch
			want.Empty = len(test.paths) == 0
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("filtered comparison = %+v, want %+v", got, want)
			}
			if strings.Contains(got.Patch, "feature conflict") || strings.Contains(got.Patch, "feature documentation") || strings.Contains(got.Patch, "enabled: true") {
				t.Fatalf("filtered patch contains an excluded file: %s", got.Patch)
			}
			if count := strings.Count(got.Patch, "diff --git "); count != len(test.paths) {
				t.Fatalf("patch contains %d file sections, want %d: %s", count, len(test.paths), got.Patch)
			}
			for _, text := range test.contains {
				if !strings.Contains(got.Patch, text) {
					t.Fatalf("patch is missing %q: %s", text, got.Patch)
				}
			}
			if len(test.paths) == 0 {
				if got.Patch != "" {
					t.Fatalf("empty filtered patch = %q", got.Patch)
				}
				return
			}
			applyCheck(t, repo, got.Patch)
		})
	}
	if !reflect.DeepEqual(original.Files, originalFiles) || original.Patch != originalPatch || original.TotalFiles != 6 {
		t.Fatalf("filtering changed the original comparison: %+v", original)
	}
	assertRepositoryUnchanged(t, repo, before)

	filtered, err := original.Filter(repo, branch_review.FileFilter{Paths: []string{"src/", "binary.dat"}})
	if err != nil {
		t.Fatal(err)
	}
	filtered, err = filtered.Filter(repo, branch_review.FileFilter{Extensions: []string{"go"}})
	if err != nil {
		t.Fatal(err)
	}
	if filtered.TotalFiles != 6 || !reflect.DeepEqual(filtered.Files, []branch_diff.FileStat{files["src/main.go"]}) {
		t.Fatalf("repeated filtering lost the original file count: %+v", filtered)
	}
	if _, err := original.Filter(t.TempDir(), branch_review.FileFilter{Paths: []string{"src/"}}); err == nil {
		t.Fatal("partial filtering succeeded without a valid Git repository")
	}
}

func TestResultFilterSkipsGitForUnchangedOrEmptySelection(t *testing.T) {
	original := branch_diff.Result{
		Base: "main", Target: "feature", Files: []branch_diff.FileStat{{Path: "one.go", Additions: 1}},
		Insertions: 1, Patch: "original patch", Conflicted: true, ConflictFiles: []string{"elsewhere.txt"},
	}
	tests := []branch_review.FileFilter{
		{},
		{Type: "all"},
		{Paths: []string{" "}},
		{Extensions: []string{"go"}},
	}
	for _, filter := range tests {
		got, err := original.Filter(t.TempDir(), filter)
		if err != nil {
			t.Fatal(err)
		}
		want := original
		want.TotalFiles = 1
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("unmodified filter result = %+v, want %+v", got, want)
		}
	}
	got, err := original.Filter(t.TempDir(), branch_review.FileFilter{Paths: []string{"missing"}})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Empty || got.Files == nil || len(got.Files) != 0 || got.Insertions != 0 || got.Deletions != 0 || got.Patch != "" || got.TotalFiles != 1 || !got.Conflicted || !reflect.DeepEqual(got.ConflictFiles, original.ConflictFiles) {
		t.Fatalf("empty filter result = %+v", got)
	}
}

func TestResultFilterKeepsResolvedSnapshotsAfterBranchesMove(t *testing.T) {
	comparisons := []struct {
		name    string
		compare func(string, string, string) (branch_diff.Result, error)
	}{
		{name: "branches", compare: branch_diff.Compare},
		{name: "exact endpoints", compare: branch_diff.CompareRefs},
	}
	for _, comparison := range comparisons {
		t.Run(comparison.name, func(t *testing.T) {
			repo := initRepo(t)
			write(t, repo, "selected.go", "before\n")
			write(t, repo, "excluded.go", "before\n")
			git(t, repo, "add", ".")
			git(t, repo, "commit", "-q", "-m", "base")
			git(t, repo, "switch", "-q", "-c", "feature")
			write(t, repo, "selected.go", "snapshot selected\n")
			write(t, repo, "excluded.go", "snapshot excluded\n")
			git(t, repo, "commit", "-qam", "original target")
			original, err := comparison.compare(repo, "main", "feature")
			if err != nil {
				t.Fatal(err)
			}
			expectedPatch, err := original.FilePatch(repo, "selected.go")
			if err != nil {
				t.Fatal(err)
			}
			write(t, repo, "selected.go", "moved target\n")
			git(t, repo, "commit", "-qam", "move target")
			git(t, repo, "branch", "-f", "main", "feature")
			before := snapshotRepository(t, repo)

			filtered, err := original.Filter(repo, branch_review.FileFilter{Paths: []string{"selected.go"}})
			if err != nil {
				t.Fatal(err)
			}
			if filtered.Patch != expectedPatch || filtered.TotalFiles != 2 || len(filtered.Files) != 1 {
				t.Fatalf("filter used moved refs: %+v", filtered)
			}
			patch, err := filtered.FilePatch(repo, "selected.go")
			if err != nil {
				t.Fatal(err)
			}
			if patch != expectedPatch {
				t.Fatalf("filtered comparison lost resolved snapshots: %s", patch)
			}
			assertRepositoryUnchanged(t, repo, before)
		})
	}
}
