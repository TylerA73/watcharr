package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakeSeerrServer serves GET /api/v1/{movie,tv}/{id} with the given media
// status (0 means Seerr has no record of it) and answers POST /api/v1/request
// with postStatus. Request bodies are captured in posted.
type fakeSeerrServer struct {
	mediaStatus int
	postStatus  int
	posted      []map[string]any
}

func (f *fakeSeerrServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Api-Key") != "key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case r.Method == http.MethodGet:
		if f.mediaStatus == 0 {
			w.Write([]byte(`{"id":1}`))
			return
		}
		fmt.Fprintf(w, `{"id":1,"mediaInfo":{"status":%d}}`, f.mediaStatus)
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/request":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.posted = append(f.posted, body)
		w.WriteHeader(f.postStatus)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestRequestShow(t *testing.T) {
	fake := &fakeSeerrServer{postStatus: http.StatusCreated}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	if err := newSeerrClient(srv.URL, "key").request(context.Background(), mediaShow, 1396); err != nil {
		t.Fatal(err)
	}
	if len(fake.posted) != 1 {
		t.Fatalf("expected one request, got %v", fake.posted)
	}
	got := fake.posted[0]
	if got["mediaType"] != "tv" || got["mediaId"] != float64(1396) || got["seasons"] != "all" {
		t.Errorf("unexpected body: %v", got)
	}
}

func TestRequestOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mediaStatus int
		postStatus  int
		want        error
		wantErr     bool
		wantPost    bool
	}{
		{"new", 0, http.StatusCreated, nil, false, true},
		{"pending in seerr", 2, http.StatusConflict, errAlreadyRequested, true, true},
		{"partially available show", 4, http.StatusCreated, nil, false, true},
		{"no seasons left", 4, http.StatusAccepted, errAlreadyAvailable, true, true},
		{"available", 5, 0, errAlreadyAvailable, true, false},
		{"blocklisted", 6, 0, errBlocklisted, true, false},
		{"server error", 0, http.StatusInternalServerError, nil, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeSeerrServer{mediaStatus: tc.mediaStatus, postStatus: tc.postStatus}
			srv := httptest.NewServer(fake)
			defer srv.Close()

			c := newSeerrClient(srv.URL, "key")
			err := c.checkStatus(context.Background(), mediaMovie, 278)
			if err == nil {
				err = c.request(context.Background(), mediaMovie, 278)
			}
			if (err != nil) != tc.wantErr || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Errorf("got err %v, want %v", err, tc.want)
			}
			if posted := len(fake.posted) > 0; posted != tc.wantPost {
				t.Errorf("posted a request = %v, want %v", posted, tc.wantPost)
			}
		})
	}
}

func TestLookupTMDBID(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		q := r.URL.Query().Get("query")
		queries = append(queries, q)
		switch q {
		case "imdb:tt0111161":
			// An IMDb ID can match a person too; only the movie should be used.
			w.Write([]byte(`{"results":[{"id":9,"mediaType":"person"},{"id":278,"mediaType":"movie"}]}`))
		case "tvdb:81189":
			w.Write([]byte(`{"results":[{"id":1396,"mediaType":"tv"}]}`))
		default:
			w.Write([]byte(`{"results":[]}`))
		}
	}))
	defer srv.Close()
	c := newSeerrClient(srv.URL, "key")
	ctx := context.Background()

	for _, tc := range []struct {
		item    watchlistItem
		want    int
		wantErr error
	}{
		{watchlistItem{typ: mediaMovie, guids: map[string]string{"imdb": "tt0111161"}}, 278, nil},
		{watchlistItem{typ: mediaShow, guids: map[string]string{"tvdb": "81189"}}, 1396, nil},
		{watchlistItem{typ: mediaMovie, guids: map[string]string{"tmdb": "550"}}, 550, nil},            // no lookup needed
		{watchlistItem{typ: mediaShow, guids: map[string]string{"imdb": "tt0111161"}}, 0, errNotFound}, // only a movie matches
		{watchlistItem{typ: mediaMovie, guids: map[string]string{"plex": "x"}}, 0, errNotFound},
	} {
		got, err := c.lookupTMDBID(ctx, tc.item)
		if got != tc.want || !errors.Is(err, tc.wantErr) {
			t.Errorf("lookup(%v) = %d, %v; want %d, %v", tc.item.guids, got, err, tc.want, tc.wantErr)
		}
	}
	if len(queries) != 3 {
		t.Errorf("expected 3 search calls, got %v", queries)
	}
}

func TestLookupTMDBIDServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	_, err := newSeerrClient(srv.URL, "key").lookupTMDBID(context.Background(),
		watchlistItem{typ: mediaMovie, guids: map[string]string{"imdb": "tt1"}})
	if err == nil || errors.Is(err, errNotFound) {
		t.Fatalf("want a server error, got %v", err)
	}
}
