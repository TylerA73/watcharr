package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

var (
	// errAlreadyRequested means Seerr already has an open request for it.
	errAlreadyRequested = errors.New("already requested")
	// errAlreadyAvailable means it's already in the library (for a show:
	// every season is available or requested).
	errAlreadyAvailable = errors.New("already available")
	// errBlocklisted means it's on Seerr's blocklist.
	errBlocklisted = errors.New("blocklisted in Seerr")
	// errNotFound means no TMDB ID could be found for an item.
	errNotFound = errors.New("no TMDB match")
)

// Seerr's MediaStatus values (server/constants/media.ts).
const (
	seerrStatusAvailable   = 5
	seerrStatusBlocklisted = 6
)

type seerrClient struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

func newSeerrClient(baseURL, apiKey string) *seerrClient {
	return &seerrClient{baseURL: baseURL, apiKey: apiKey, http: &http.Client{Timeout: 30 * time.Second}}
}

// lookupTMDBID finds an item's TMDB ID. The feed usually only has IMDb or
// TVDB IDs, so it asks Seerr's search, which accepts "imdb:tt123" and
// "tvdb:123" queries and resolves them through TMDB.
func (c *seerrClient) lookupTMDBID(ctx context.Context, item watchlistItem) (int, error) {
	if id, ok := item.tmdbID(); ok {
		return id, nil
	}
	want := "movie"
	if item.typ == mediaShow {
		want = "tv"
	}

	for _, provider := range []string{"imdb", "tvdb"} {
		extID := item.guids[provider]
		if extID == "" {
			continue
		}
		var res struct {
			Results []struct {
				ID        int    `json:"id"`
				MediaType string `json:"mediaType"`
			} `json:"results"`
		}
		path := "/api/v1/search?query=" + url.QueryEscape(provider+":"+extID)
		if _, err := c.do(ctx, http.MethodGet, path, nil, &res); err != nil {
			return 0, err
		}
		for _, r := range res.Results {
			if r.MediaType == want && r.ID > 0 {
				return r.ID, nil
			}
		}
	}
	return 0, errNotFound
}

type seerrRequest struct {
	MediaType string `json:"mediaType"`
	MediaID   int    `json:"mediaId"`
	Seasons   any    `json:"seasons,omitempty"`
}

// checkStatus returns errAlreadyAvailable or errBlocklisted if there's no
// point requesting the media. It only reads from Seerr.
//
// This matters because Seerr only rejects a request when an earlier one is
// still open, so it would otherwise create a new request for something
// already in the library.
func (c *seerrClient) checkStatus(ctx context.Context, t mediaType, tmdbID int) error {
	var info struct {
		MediaInfo *struct {
			Status int `json:"status"`
		} `json:"mediaInfo"`
	}
	if _, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/%s/%d", seerrKind(t), tmdbID), nil, &info); err != nil {
		return err
	}
	if info.MediaInfo != nil {
		switch info.MediaInfo.Status {
		case seerrStatusAvailable:
			return errAlreadyAvailable
		case seerrStatusBlocklisted:
			return errBlocklisted
		}
	}
	return nil
}

// request asks Seerr for a movie, or every season of a show. Call
// checkStatus first.
func (c *seerrClient) request(ctx context.Context, t mediaType, tmdbID int) error {
	body := seerrRequest{MediaType: seerrKind(t), MediaID: tmdbID}
	if t == mediaShow {
		body.Seasons = "all"
	}
	status, err := c.do(ctx, http.MethodPost, "/api/v1/request", body, nil)
	switch status {
	case http.StatusConflict:
		return errAlreadyRequested
	case http.StatusAccepted:
		// Seerr's "no seasons available to request".
		return errAlreadyAvailable
	}
	return err
}

// seerrKind is Seerr's name for a media type.
func seerrKind(t mediaType) string {
	if t == mediaShow {
		return "tv"
	}
	return "movie"
}

// do sends a request to the Seerr API, encoding body and decoding the
// response into out when they are non-nil. It returns the HTTP status and
// an error for any non-2xx response.
func (c *seerrClient) do(ctx context.Context, method, path string, body, out any) (int, error) {
	var reqBody io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reqBody = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reqBody)
	if err != nil {
		return 0, err
	}
	req.Header.Set("X-Api-Key", c.apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("calling seerr: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return resp.StatusCode, fmt.Errorf("seerr %s %s returned %s: %s", method, req.URL.Path, resp.Status, bytes.TrimSpace(msg))
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, fmt.Errorf("decoding seerr response: %w", err)
		}
	}
	return resp.StatusCode, nil
}
