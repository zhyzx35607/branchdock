// Package reviewnotes stores persistent notes attached to branch review files.
package reviewnotes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Note is a comment attached to a file location in a branch comparison.
type Note struct {
	ID              string    `json:"id"`
	Scope           string    `json:"scope"`
	ComparisonRange string    `json:"comparison_range"`
	Base            string    `json:"base"`
	Target          string    `json:"target"`
	MergeBase       string    `json:"merge_base"`
	File            string    `json:"file"`
	Line            int       `json:"line"`
	Context         string    `json:"context"`
	Text            string    `json:"text"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// ErrNotFound indicates that a note does not exist in the requested scope.
var ErrNotFound = errors.New("review note not found")

// Store persists review notes in a JSON file.
type Store struct {
	path string
	mu   sync.Mutex
}

// New creates a store backed by path. The file and its parent directory are
// created when the first note is written.
func New(path string) *Store {
	return &Store{path: path}
}

// List returns notes matching scope. An empty scope returns notes from every
// scope.
func (store *Store) List(scope string) ([]Note, error) {
	store.mu.Lock()
	defer store.mu.Unlock()

	notes, err := store.read()
	if err != nil {
		return nil, err
	}
	filtered := make([]Note, 0, len(notes))
	for _, note := range notes {
		if scope == "" || note.Scope == scope {
			filtered = append(filtered, note)
		}
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].File != filtered[j].File {
			return filtered[i].File < filtered[j].File
		}
		if filtered[i].Line != filtered[j].Line {
			return filtered[i].Line < filtered[j].Line
		}
		return filtered[i].ID < filtered[j].ID
	})
	return filtered, nil
}

// Upsert inserts a note or replaces the note already attached to its scope,
// file, and line. Its ID is derived from that location, so editing note text
// does not create a new note.
func (store *Store) Upsert(note Note) (Note, error) {
	store.mu.Lock()
	defer store.mu.Unlock()

	notes, err := store.read()
	if err != nil {
		return Note{}, err
	}
	note.ID = noteID(note.Scope, note.File, note.Line)
	note.UpdatedAt = time.Now().UTC()

	updated := false
	for index := range notes {
		if notes[index].ID == note.ID {
			notes[index] = note
			updated = true
			break
		}
	}
	if !updated {
		notes = append(notes, note)
	}
	if err := store.write(notes); err != nil {
		return Note{}, err
	}
	return note, nil
}

// Delete removes the note with id from scope. It returns an error when no
// matching note exists.
func (store *Store) Delete(scope, id string) error {
	store.mu.Lock()
	defer store.mu.Unlock()

	notes, err := store.read()
	if err != nil {
		return err
	}
	for index, note := range notes {
		if note.Scope == scope && note.ID == id {
			notes = append(notes[:index], notes[index+1:]...)
			return store.write(notes)
		}
	}
	return fmt.Errorf("%w: %q in scope %q", ErrNotFound, id, scope)
}

func (store *Store) read() ([]Note, error) {
	if store.path == "" {
		return nil, errors.New("review note store path is empty")
	}
	data, err := os.ReadFile(store.path)
	if errors.Is(err, os.ErrNotExist) {
		return []Note{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read review notes: %w", err)
	}
	var notes []Note
	if err := json.Unmarshal(data, &notes); err != nil {
		return nil, fmt.Errorf("decode review notes: %w", err)
	}
	if notes == nil {
		return []Note{}, nil
	}
	return notes, nil
}

func (store *Store) write(notes []Note) error {
	if store.path == "" {
		return errors.New("review note store path is empty")
	}
	directory := filepath.Dir(store.path)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return fmt.Errorf("create review note directory: %w", err)
	}

	data, err := json.MarshalIndent(notes, "", "  ")
	if err != nil {
		return fmt.Errorf("encode review notes: %w", err)
	}
	data = append(data, '\n')
	temporary, err := os.CreateTemp(directory, ".review-notes-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary review note file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return fmt.Errorf("write temporary review note file: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return fmt.Errorf("sync temporary review note file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close temporary review note file: %w", err)
	}
	if err := os.Rename(temporaryPath, store.path); err != nil {
		return fmt.Errorf("replace review note file: %w", err)
	}
	return nil
}

func noteID(scope, file string, line int) string {
	identity, _ := json.Marshal([3]string{scope, file, strconv.Itoa(line)})
	sum := sha256.Sum256(identity)
	return hex.EncodeToString(sum[:])
}
