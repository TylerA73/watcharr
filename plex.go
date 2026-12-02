package main

// Plex watchlist RSS items look like:
//
//	<item>
//	  <author>0123456789abcdef</author>   opaque ID of the friend who added it
//	  <category>movie</category>          movie or show
//	  <title>Some Movie (2026)</title>
//	  <guid isPermaLink="false">imdb://tt1234567</guid>
//	</item>
//
// The guid is usually an IMDb or TVDB ID, not TMDB, so items are resolved
// to TMDB IDs through Seerr before requesting.

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type mediaType string

const (
	mediaUnknown mediaType = ""
	mediaMovie   mediaType = "movie"
	mediaShow    mediaType = "show"
)

type watchlistItem struct {
	title  string
	typ    mediaType
	author string // friend ID from <author>
	// guids maps an ID provider ("tmdb", "tvdb", "imdb", "plex") to its ID.
	guids map[string]string
}

// tmdbID returns the item's TMDB ID if the feed included one.
func (i watchlistItem) tmdbID() (int, bool) {
	id, err := strconv.Atoi(i.guids["tmdb"])
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// key identifies an item across polls, so it's only requested once.
func (i watchlistItem) key() string {
	for _, p := range []string{"tmdb", "tvdb", "imdb", "plex"} {
		if v := i.guids[p]; v != "" {
			return fmt.Sprintf("%s:%s:%s", i.typ, p, v)
		}
	}
	return fmt.Sprintf("%s:title:%s", i.typ, strings.ToLower(i.title))
}

type plexFeed struct {
	url  string
	http *http.Client
}

func newPlexFeed(feedURL string) *plexFeed {
	return &plexFeed{url: feedURL, http: &http.Client{Timeout: 30 * time.Second}}
}

// fetch downloads and parses the watchlist feed.
func (f *plexFeed) fetch(ctx context.Context) ([]watchlistItem, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, nil)
	if err != nil {
		return nil, errors.New("building feed request failed")
	}
	req.Header.Set("User-Agent", "watcharr")

	resp, err := f.http.Do(req)
	if err != nil {
		// *url.Error includes the feed URL, which is a secret: drop it.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("fetching feed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching feed: plex returned %s", resp.Status)
	}
	return parseFeed(io.LimitReader(resp.Body, 10<<20))
}

func parseFeed(r io.Reader) ([]watchlistItem, error) {
	var doc struct {
		Items []struct {
			Title      string   `xml:"title"`
			Author     string   `xml:"author"`
			GUIDs      []string `xml:"guid"`
			Categories []string `xml:"category"`
		} `xml:"channel>item"`
	}
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("parsing feed: %w", err)
	}

	items := make([]watchlistItem, 0, len(doc.Items))
	for _, ri := range doc.Items {
		it := watchlistItem{
			title:  strings.TrimSpace(ri.Title),
			author: strings.TrimSpace(ri.Author),
			guids:  map[string]string{},
		}
		for _, g := range ri.GUIDs {
			if provider, id, ok := strings.Cut(strings.TrimSpace(g), "://"); ok && id != "" {
				it.guids[strings.ToLower(provider)] = id
			}
		}
		for _, c := range ri.Categories {
			if t := parseMediaType(c); t != mediaUnknown {
				it.typ = t
				break
			}
		}
		items = append(items, it)
	}
	return items, nil
}

func parseMediaType(category string) mediaType {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "movie", "movies":
		return mediaMovie
	case "show", "shows", "tv", "series":
		return mediaShow
	}
	return mediaUnknown
}
