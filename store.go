package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/technician-visit-payout-incentive-engine/internal/payout"
)

// Store keeps the book in memory and on disk in one plain JSON file.
//
// Writes go to a temporary file in the same directory and are then renamed
// over the old one, so a crash or a full disk leaves the previous good file
// intact. Memory changes only after the file is saved.
type Store struct {
	mu   sync.RWMutex
	path string
	book *payout.Book
}

// OpenStore loads the data file, or starts an empty book if there is none
// yet. An empty or unreadable file is refused, never opened as a new book:
// that would hide the loss of a month's pay records.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, book: payout.New()}
	s.book.Normalise()

	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("the data file %s is empty: put your backup copy in its place, or delete the file to start a new book", absolute)
	}
	loaded := &payout.Book{}
	if err := json.Unmarshal(raw, loaded); err != nil {
		return nil, fmt.Errorf("the data file %s is cut off or damaged (%v): put your backup copy in its place; nothing has been changed", absolute, err)
	}
	// Every book this tool saves has a currency. Without one the file is some
	// other JSON ("{}", "null", another tool's data) and the first save would overwrite it.
	if loaded.Settings.Currency == "" {
		return nil, fmt.Errorf("the data file %s is not this tool's pay book (it has no settings): check the -data path or put your backup copy in its place; nothing has been changed", absolute)
	}
	loaded.Normalise()
	s.book = loaded
	return s, nil
}

// Path is where the data file lives.
func (s *Store) Path() string { return s.path }

// Read runs fn against the book under a read lock. fn must not change it.
func (s *Store) Read(fn func(b *payout.Book)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.book)
}

// Write runs fn against a copy of the book, saves the copy, and only then
// makes it the book. If fn or the save fails, memory and disk are unchanged.
func (s *Store) Write(fn func(b *payout.Book) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(s.book)
	if err != nil {
		return fmt.Errorf("could not copy the book: %w", err)
	}
	next := payout.New()
	if err := json.Unmarshal(raw, next); err != nil {
		return fmt.Errorf("could not copy the book: %w", err)
	}
	next.Normalise()
	if err := fn(next); err != nil {
		return err
	}
	if err := s.save(next); err != nil {
		return err
	}
	s.book = next
	return nil
}

func (s *Store) save(book *payout.Book) error {
	raw, err := json.MarshalIndent(book, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the book: %w", err)
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", s.path, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless once the rename has happened

	// Pay records are personal financial data: readable by the file's owner only.
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("could not replace %s: %w", s.path, err)
	}
	return nil
}
