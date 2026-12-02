package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// stateStore remembers which watchlist items have been handled, so each is
// requested only once, even across restarts.
type stateStore struct {
	path string

	mu    sync.Mutex
	items map[string]stateRecord
}

type stateRecord struct {
	Title       string    `json:"title"`
	RequestedAt time.Time `json:"requestedAt"`
}

type stateFile struct {
	Requested map[string]stateRecord `json:"requested"`
}

// openStateStore loads state.json from dir, creating dir if needed.
func openStateStore(dir string) (*stateStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("creating data dir: %w", err)
	}
	s := &stateStore{path: filepath.Join(dir, "state.json"), items: map[string]stateRecord{}}

	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading state: %w", err)
	}
	var f stateFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", s.path, err)
	}
	if f.Requested != nil {
		s.items = f.Requested
	}
	return s, nil
}

func (s *stateStore) has(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.items[key]
	return ok
}

func (s *stateStore) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items)
}

// add records key and writes the state file.
func (s *stateStore) add(key string, r stateRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[key] = r
	return s.save()
}

// save writes to a temp file and renames it, so a crash never leaves a
// half-written state file.
func (s *stateStore) save() error {
	data, err := json.MarshalIndent(stateFile{Requested: s.items}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("writing state: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("writing state: %w", err)
	}
	return nil
}
