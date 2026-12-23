package branch_review_test

import (
	"reflect"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/branch_review"
	"github.com/zhyzx35607/branchdock/internal/sync_readiness"
)

func TestFileFilterMatches(t *testing.T) {
	tests := []struct {
		name    string
		filter  branch_review.FileFilter
		path    string
		oldPath string
		want    bool
	}{
		{name: "empty", path: "src/main.go", want: true},
		{name: "blank values", filter: branch_review.FileFilter{Paths: []string{" ", ""}, Extensions: []string{"", " . "}}, path: "src/main.go", want: true},
		{name: "path fragment", filter: branch_review.FileFilter{Paths: []string{"main"}}, path: "src/main.go", want: true},
		{name: "path alternatives", filter: branch_review.FileFilter{Paths: []string{"missing", " src/ "}}, path: "src/main.go", want: true},
		{name: "path case", filter: branch_review.FileFilter{Paths: []string{"SRC/"}}, path: "src/main.go"},
		{name: "literal path fragment", filter: branch_review.FileFilter{Paths: []string{"[one]"}}, path: "src/[one].go", want: true},
		{name: "extension", filter: branch_review.FileFilter{Extensions: []string{"go"}}, path: "src/main.go", want: true},
		{name: "dotted extension and case", filter: branch_review.FileFilter{Extensions: []string{" .GO "}}, path: "src/main.go", want: true},
		{name: "extension alternatives", filter: branch_review.FileFilter{Extensions: []string{"rs", "go"}}, path: "src/main.GO", want: true},
		{name: "extension mismatch", filter: branch_review.FileFilter{Extensions: []string{"go"}}, path: "src/main.go.txt"},
		{name: "extensionless", filter: branch_review.FileFilter{Extensions: []string{"go"}}, path: "README"},
		{name: "old path fragment", filter: branch_review.FileFilter{Paths: []string{"legacy/"}}, path: "src/main.go", oldPath: "legacy/main.txt", want: true},
		{name: "old extension", filter: branch_review.FileFilter{Extensions: []string{"txt"}}, path: "src/main.go", oldPath: "legacy/main.TXT", want: true},
		{name: "all categories", filter: branch_review.FileFilter{Paths: []string{"src/"}, Extensions: []string{".go"}, Type: branch_review.FileTypeCode}, path: "src/main.go", want: true},
		{name: "path and extension mismatch", filter: branch_review.FileFilter{Paths: []string{"docs/"}, Extensions: []string{"go"}}, path: "src/main.go"},
		{name: "extension and type mismatch", filter: branch_review.FileFilter{Extensions: []string{"go"}, Type: branch_review.FileTypeDocs}, path: "src/main.go"},
		{name: "rename categories", filter: branch_review.FileFilter{Paths: []string{"legacy/"}, Extensions: []string{"txt"}, Type: branch_review.FileTypeCode}, path: "src/main.go", oldPath: "legacy/main.txt", want: true},
		{name: "type follows current path", filter: branch_review.FileFilter{Type: branch_review.FileTypeDocs}, path: "src/main.go", oldPath: "docs/main.md"},
		{name: "directory classification", filter: branch_review.FileFilter{Type: branch_review.FileTypeDocs}, path: "docs/example.go", want: true},
		{name: "all types", filter: branch_review.FileFilter{Type: "all"}, path: "assets/image.bin", want: true},
		{name: "other type", filter: branch_review.FileFilter{Type: branch_review.FileTypeOther}, path: "assets/image.bin", want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.filter.Matches(test.path, test.oldPath); got != test.want {
				t.Fatalf("Matches(%q, %q) = %t, want %t", test.path, test.oldPath, got, test.want)
			}
		})
	}
}

func TestSummaryFilterPreservesMetadataAndRecountsFiles(t *testing.T) {
	code := branch_review.File{Path: "src/main.go", Type: branch_review.FileTypeCode, Status: "修改", Additions: 5, Deletions: 2, Diff: "code patch", ViewURL: "https://example.invalid/code"}
	docs := branch_review.File{Path: "docs/new.md", OldPath: "guide/old.txt", Type: branch_review.FileTypeDocs, Status: "重命名", Additions: 2, Deletions: 1, Diff: "docs patch", ViewError: "local comparison unavailable", ViewCommand: "git diff -- docs/new.md"}
	binary := branch_review.File{Path: "assets/logo.bin", Type: branch_review.FileTypeOther, Status: "新增", Binary: true, Diff: "binary patch"}
	original := branch_review.Summary{
		Base: "main", Head: "feature", Scope: branch_review.ScopeCommitted,
		Sync: sync_readiness.Status{
			Current: "feature", Target: "main", CurrentRef: "refs/heads/feature", TargetRef: "refs/heads/main",
			Ahead: 2, Behind: 1, Status: "diverged", Reason: "diverged", Message: "both branches contain commits",
			Commands: []sync_readiness.Command{{Label: "inspect", Command: "git status"}},
		},
		Additions: 7, Deletions: 3, TotalFiles: 3,
		Files: []branch_review.File{code, docs, binary},
	}
	tests := []struct {
		name      string
		filter    branch_review.FileFilter
		files     []branch_review.File
		additions int
		deletions int
	}{
		{name: "code", filter: branch_review.FileFilter{Type: branch_review.FileTypeCode}, files: []branch_review.File{code}, additions: 5, deletions: 2},
		{name: "old rename path", filter: branch_review.FileFilter{Paths: []string{"guide/"}}, files: []branch_review.File{docs}, additions: 2, deletions: 1},
		{name: "binary", filter: branch_review.FileFilter{Extensions: []string{".bin"}}, files: []branch_review.File{binary}},
		{name: "multiple paths", filter: branch_review.FileFilter{Paths: []string{"src/", "docs/"}}, files: []branch_review.File{code, docs}, additions: 7, deletions: 3},
		{name: "no matches", filter: branch_review.FileFilter{Paths: []string{"missing"}}, files: []branch_review.File{}},
		{name: "empty filter", files: []branch_review.File{code, docs, binary}, additions: 7, deletions: 3},
		{name: "blank filter", filter: branch_review.FileFilter{Paths: []string{" "}, Extensions: []string{" "}}, files: []branch_review.File{code, docs, binary}, additions: 7, deletions: 3},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := original.Filter(test.filter)
			want := original
			want.Files = test.files
			want.Additions = test.additions
			want.Deletions = test.deletions
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("filtered summary = %+v, want %+v", got, want)
			}
		})
	}
	if !reflect.DeepEqual(original.Files, []branch_review.File{code, docs, binary}) || original.Additions != 7 || original.Deletions != 3 {
		t.Fatalf("filtering changed the original summary: %+v", original)
	}
	filtered := original.Filter(branch_review.FileFilter{Paths: []string{"src/", "docs/"}}).Filter(branch_review.FileFilter{Extensions: []string{"go"}})
	if filtered.TotalFiles != 3 || !reflect.DeepEqual(filtered.Files, []branch_review.File{code}) {
		t.Fatalf("repeated filtering lost the original file count: %+v", filtered)
	}
	original.TotalFiles = 0
	if got := original.Filter(branch_review.FileFilter{}); got.TotalFiles != 3 {
		t.Fatalf("legacy summary total_files = %d, want 3", got.TotalFiles)
	}
}
