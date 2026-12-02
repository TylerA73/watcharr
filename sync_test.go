package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type fakeWatchlist []watchlistItem

func (f fakeWatchlist) fetch(context.Context) ([]watchlistItem, error) { return f, nil }

type brokenWatchlist struct{}

func (brokenWatchlist) fetch(context.Context) ([]watchlistItem, error) {
	return nil, errors.New("feed down")
}

// fakeSeerr resolves "imdb" guids of the form "tt<N>" to TMDB ID N.
type fakeSeerr struct {
	calls []int
	errs  map[int]error
}

func (f *fakeSeerr) lookupTMDBID(_ context.Context, it watchlistItem) (int, error) {
	id, err := strconv.Atoi(it.guids["imdb"][min(2, len(it.guids["imdb"])):])
	if err != nil {
		return 0, errNotFound
	}
	return id, nil
}

// checkStatus reports errAlreadyAvailable/errBlocklisted from errs, like
// the real client's read-only status check.
func (f *fakeSeerr) checkStatus(_ context.Context, _ mediaType, id int) error {
	if err := f.errs[id]; errors.Is(err, errAlreadyAvailable) || errors.Is(err, errBlocklisted) {
		return err
	}
	return nil
}

func (f *fakeSeerr) request(_ context.Context, _ mediaType, id int) error {
	f.calls = append(f.calls, id)
	return f.errs[id]
}

func testItem(title string, t mediaType, imdb, author string) watchlistItem {
	g := map[string]string{}
	if imdb != "" {
		g["imdb"] = imdb
	}
	return watchlistItem{title: title, typ: t, author: author, guids: g}
}

func newTestSyncer(t *testing.T, sr *fakeSeerr, feeds ...feed) *syncer {
	store, err := openStateStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &syncer{
		feeds: feeds, seerr: sr, store: store,
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func TestRunOnce(t *testing.T) {
	wl := fakeWatchlist{
		testItem("ok", mediaMovie, "tt1", "friend1"),
		testItem("dup", mediaShow, "tt2", "friend1"),
		testItem("fails", mediaMovie, "tt3", "friend1"),
		testItem("no match", mediaMovie, "", "friend1"),
		testItem("have it", mediaMovie, "tt5", "friend1"),
		testItem("blocked", mediaMovie, "tt6", "friend1"),
	}
	sr := &fakeSeerr{errs: map[int]error{
		2: errAlreadyRequested, 3: errors.New("boom"), 5: errAlreadyAvailable, 6: errBlocklisted,
	}}
	s := newTestSyncer(t, sr, feed{name: "mine", watchlist: wl})

	if err := s.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Available (5) and blocklisted (6) items are caught by checkStatus and never requested.
	if !slices.Equal(sr.calls, []int{1, 2, 3}) {
		t.Fatalf("requests = %v, want [1 2 3]", sr.calls)
	}
	for _, k := range []string{"movie:imdb:tt1", "show:imdb:tt2", "movie:imdb:tt5", "movie:imdb:tt6"} {
		if !s.store.has(k) {
			t.Errorf("%s should be recorded", k)
		}
	}
	if s.store.has("movie:imdb:tt3") {
		t.Error("failed item should not be recorded")
	}

	// Second poll: only the failed item is retried.
	sr.calls = nil
	if err := s.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sr.calls) != 1 || sr.calls[0] != 3 {
		t.Fatalf("expected only a retry of 3, got %v", sr.calls)
	}
}

func TestFriendFilter(t *testing.T) {
	wl := fakeWatchlist{
		testItem("friend1's", mediaMovie, "tt1", "friend1"),
		testItem("friend2's", mediaMovie, "tt2", "friend2"),
	}
	sr := &fakeSeerr{}
	s := newTestSyncer(t, sr, feed{name: "friends", watchlist: wl, friendIDs: map[string]bool{"friend1": true}})

	if err := s.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sr.calls) != 1 || sr.calls[0] != 1 {
		t.Fatalf("expected only friend1's item requested, got %v", sr.calls)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	sr := &fakeSeerr{errs: map[int]error{2: errAlreadyAvailable}}
	s := newTestSyncer(t, sr, feed{name: "mine", watchlist: fakeWatchlist{
		testItem("new", mediaMovie, "tt1", "me"),
		testItem("have it", mediaMovie, "tt2", "me"),
	}})
	s.dryRun = true

	if err := s.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sr.calls) != 0 || s.store.len() != 0 {
		t.Fatal("dry run should not request or record state")
	}
}

func TestMultipleFeeds(t *testing.T) {
	mine := fakeWatchlist{
		testItem("mine", mediaMovie, "tt1", "me"),
		testItem("on both lists", mediaMovie, "tt2", "me"),
	}
	friends := fakeWatchlist{
		testItem("on both lists", mediaMovie, "tt2", "friend1"),
		testItem("friend1's", mediaMovie, "tt3", "friend1"),
		testItem("friend2's", mediaMovie, "tt4", "friend2"),
	}
	sr := &fakeSeerr{}
	s := newTestSyncer(t, sr,
		feed{name: "mine", watchlist: mine},
		feed{name: "friends", watchlist: friends, friendIDs: map[string]bool{"friend1": true}},
	)

	if err := s.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Everything of mine, friend1's item, the shared item only once, nothing of friend2's.
	if want := []int{1, 2, 3}; !slices.Equal(sr.calls, want) {
		t.Fatalf("requests = %v, want %v", sr.calls, want)
	}
}

func TestBrokenFeedDoesNotBlockOthers(t *testing.T) {
	sr := &fakeSeerr{}
	s := newTestSyncer(t, sr,
		feed{name: "mine", watchlist: brokenWatchlist{}},
		feed{name: "friends", watchlist: fakeWatchlist{testItem("friend1's", mediaMovie, "tt3", "friend1")}},
	)

	err := s.runOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "mine feed") {
		t.Fatalf("want an error naming the broken feed, got %v", err)
	}
	if !slices.Equal(sr.calls, []int{3}) {
		t.Fatalf("the working feed should still be processed, got %v", sr.calls)
	}
}
