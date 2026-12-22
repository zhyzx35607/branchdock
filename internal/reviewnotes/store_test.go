package reviewnotes_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zhyzx35607/branchdock/internal/reviewnotes"
)

func TestStoreUpsertListAndDelete(t *testing.T) {
	store := reviewnotes.New(filepath.Join(t.TempDir(), "nested", "notes.json"))
	first, err := store.Upsert(reviewnotes.Note{
		Scope:           "committed",
		ComparisonRange: "main...feature",
		Base:            "main",
		Target:          "feature",
		MergeBase:       "abc123",
		File:            "internal/app.go",
		Line:            12,
		Context:         "return nil",
		Text:            "Check this branch-specific behavior.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == "" || first.UpdatedAt.IsZero() {
		t.Fatalf("Upsert returned incomplete note metadata: %+v", first)
	}

	updated, err := store.Upsert(reviewnotes.Note{
		Scope: "committed",
		File:  "internal/app.go",
		Line:  12,
		Text:  "Updated note text.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != first.ID {
		t.Fatalf("updating the same location changed ID: %q != %q", updated.ID, first.ID)
	}

	if _, err := store.Upsert(reviewnotes.Note{Scope: "uncommitted", File: "internal/app.go", Line: 12, Text: "Other scope."}); err != nil {
		t.Fatal(err)
	}
	committed, err := store.List("committed")
	if err != nil {
		t.Fatal(err)
	}
	if len(committed) != 1 || committed[0].Text != "Updated note text." {
		t.Fatalf("List(committed) = %+v, want the updated committed note", committed)
	}
	all, err := store.List("")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("List(all) returned %d notes, want 2", len(all))
	}

	if err := store.Delete("committed", first.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("committed", first.ID); err == nil || !errors.Is(err, reviewnotes.ErrNotFound) || !strings.Contains(err.Error(), first.ID) {
		t.Fatalf("deleting unknown note returned %v, want clear not-found error", err)
	}
}

func TestStoreWritesJSONFieldsAndSurvivesConcurrentCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.json")
	store := reviewnotes.New(path)
	const count = 16
	var wait sync.WaitGroup
	errors := make(chan error, count)
	for index := 0; index < count; index++ {
		wait.Add(1)
		go func(line int) {
			defer wait.Done()
			_, err := store.Upsert(reviewnotes.Note{Scope: "committed", File: "file.go", Line: line + 1, Text: "note"})
			if err != nil {
				errors <- err
			}
		}(index)
	}
	wait.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var values []map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		t.Fatalf("stored JSON is invalid: %v", err)
	}
	if len(values) != count {
		t.Fatalf("stored %d notes, want %d", len(values), count)
	}
	for _, field := range []string{"id", "scope", "comparison_range", "base", "target", "merge_base", "file", "line", "context", "text", "updated_at"} {
		if _, ok := values[0][field]; !ok {
			t.Errorf("stored note is missing JSON field %q", field)
		}
	}
}
