package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStateStorePersists(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")

	s, err := openStateStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.has("movie:tmdb:278") {
		t.Fatal("new store should be empty")
	}
	if err := s.add("movie:tmdb:278", stateRecord{Title: "Some Movie", RequestedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	reopened, err := openStateStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reopened.has("movie:tmdb:278") || reopened.len() != 1 {
		t.Fatal("state was not persisted")
	}
}
