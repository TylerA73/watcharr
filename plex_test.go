package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Matches the real friends' watchlist feed format (values changed).
const sampleFeed = `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/">
  <channel>
    <title>Plex Watchlist</title>
    <link>https://rss.plex.tv/00000000-0000-0000-0000-000000000000</link>
    <description>Plex watchlist for Someone's Friends</description>
    <category>Someone</category>
    <atom:link href="https://rss.plex.tv/00000000-0000-0000-0000-000000000000" rel="self" type="application/rss+xml"></atom:link>
    <item>
      <author>friend1</author>
      <category>movie</category>
      <link>https://watch.plex.tv/movie/some-movie</link>
      <pubDate>Thu, 22 Oct 2026 14:36:40 GMT</pubDate>
      <title>Some Movie (2026)</title>
      <media:thumbnail url="https://images.plex.tv/photo?url=x&amp;size=large-720"></media:thumbnail>
      <media:keywords>horror, comedy</media:keywords>
      <media:rating scheme="urn:mpaa">r</media:rating>
      <guid isPermaLink="false">imdb://tt0111161</guid>
    </item>
    <item>
      <author>friend2</author>
      <category>show</category>
      <link>https://watch.plex.tv/show/some-show</link>
      <pubDate>Wed, 21 Oct 2026 18:03:10 GMT</pubDate>
      <title>Some Show</title>
      <guid isPermaLink="false">tvdb://81189</guid>
    </item>
  </channel>
</rss>`

func TestParseFeed(t *testing.T) {
	items, err := parseFeed(strings.NewReader(sampleFeed))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2", len(items))
	}

	m := items[0]
	if m.title != "Some Movie (2026)" || m.typ != mediaMovie || m.author != "friend1" || m.guids["imdb"] != "tt0111161" {
		t.Errorf("movie parsed wrong: %+v", m)
	}
	if _, ok := m.tmdbID(); ok {
		t.Errorf("movie should have no TMDB ID: %+v", m)
	}
	if m.key() != "movie:imdb:tt0111161" {
		t.Errorf("unexpected key %q", m.key())
	}

	s := items[1]
	if s.typ != mediaShow || s.author != "friend2" || s.guids["tvdb"] != "81189" {
		t.Errorf("show parsed wrong: %+v", s)
	}
}

func TestFetchHidesFeedURLOnError(t *testing.T) {
	_, err := newPlexFeed("http://127.0.0.1:1/secret-token").fetch(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("error should not leak the feed URL: %v", err)
	}
}

func TestFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sampleFeed))
	}))
	defer srv.Close()

	items, err := newPlexFeed(srv.URL).fetch(context.Background())
	if err != nil || len(items) != 2 {
		t.Fatalf("fetch = %d items, %v", len(items), err)
	}
}
