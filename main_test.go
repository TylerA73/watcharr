package main

import (
	"strings"
	"testing"
	"time"
)

func setValidEnv(t *testing.T) {
	t.Setenv("PLEX_WATCHLIST_RSS_URL", "https://rss.plex.tv/mine")
	t.Setenv("PLEX_FRIENDS_RSS_URL", "https://rss.plex.tv/friends")
	t.Setenv("SEERR_URL", "http://seerr:5055/")
	t.Setenv("SEERR_API_KEY", "key")
	t.Setenv("POLL_INTERVAL", "")
	t.Setenv("DRY_RUN", "")
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("DATA_DIR", "")
	t.Setenv("PLEX_FRIEND_IDS", "")
}

func TestLoadConfigDefaults(t *testing.T) {
	setValidEnv(t)
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.seerrURL != "http://seerr:5055" {
		t.Errorf("trailing slash not trimmed: %q", cfg.seerrURL)
	}
	if cfg.pollInterval != 5*time.Minute || cfg.dataDir != "/data" || cfg.dryRun || len(cfg.friendIDs) != 0 {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadConfigReportsAllErrors(t *testing.T) {
	setValidEnv(t)
	t.Setenv("PLEX_WATCHLIST_RSS_URL", "")
	t.Setenv("PLEX_FRIENDS_RSS_URL", "")
	t.Setenv("SEERR_API_KEY", "")
	t.Setenv("POLL_INTERVAL", "5s")
	_, err := loadConfig()
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"PLEX_WATCHLIST_RSS_URL", "SEERR_API_KEY", "POLL_INTERVAL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestLoadConfigFriendIDs(t *testing.T) {
	setValidEnv(t)
	t.Setenv("PLEX_FRIEND_IDS", " abc, def ,,")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.friendIDs) != 2 || !cfg.friendIDs["abc"] || !cfg.friendIDs["def"] {
		t.Errorf("unexpected friend IDs: %v", cfg.friendIDs)
	}
}

func TestLoadConfigEitherFeed(t *testing.T) {
	for _, tc := range []struct {
		name, mine, friends, friendIDs string
		wantErr                        bool
	}{
		{"only mine", "https://rss.plex.tv/mine", "", "", false},
		{"only friends", "", "https://rss.plex.tv/friends", "abc", false},
		{"friend IDs without friends feed", "https://rss.plex.tv/mine", "", "abc", true},
		{"bad URL", "not-a-url", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setValidEnv(t)
			t.Setenv("PLEX_WATCHLIST_RSS_URL", tc.mine)
			t.Setenv("PLEX_FRIENDS_RSS_URL", tc.friends)
			t.Setenv("PLEX_FRIEND_IDS", tc.friendIDs)
			_, err := loadConfig()
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "not-a-url") {
				t.Errorf("error leaks the feed URL: %v", err)
			}
		})
	}
}
