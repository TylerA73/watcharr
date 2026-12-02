// Command watcharr polls a Plex watchlist feed and requests new movies and
// shows in Seerr.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// minPollInterval keeps us from hammering plex.tv.
const minPollInterval = 30 * time.Second

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(); err != nil {
		slog.Error("watcharr stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.logLevel}))
	slog.SetDefault(log)

	store, err := openStateStore(cfg.dataDir)
	if err != nil {
		return err
	}

	var feeds []feed
	if cfg.watchlistRSSURL != "" {
		feeds = append(feeds, feed{name: "mine", watchlist: newPlexFeed(cfg.watchlistRSSURL)})
	}
	if cfg.friendsRSSURL != "" {
		feeds = append(feeds, feed{name: "friends", watchlist: newPlexFeed(cfg.friendsRSSURL), friendIDs: cfg.friendIDs})
	}

	s := &syncer{
		feeds:  feeds,
		seerr:  newSeerrClient(cfg.seerrURL, cfg.seerrAPIKey),
		store:  store,
		dryRun: cfg.dryRun,
		log:    log,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Info("watcharr started",
		"version", version,
		"seerr", cfg.seerrURL,
		"interval", cfg.pollInterval,
		"my_watchlist", cfg.watchlistRSSURL != "",
		"friends_watchlist", cfg.friendsRSSURL != "",
		"friend_filter", len(cfg.friendIDs),
		"dry_run", cfg.dryRun,
		"already_handled", store.len(),
	)

	ticker := time.NewTicker(cfg.pollInterval)
	defer ticker.Stop()
	for {
		if err := s.runOnce(ctx); err != nil && ctx.Err() == nil {
			log.Error("poll failed, will try again next interval", "err", err)
		}
		select {
		case <-ctx.Done():
			log.Info("shutting down")
			return nil
		case <-ticker.C:
		}
	}
}

// config holds settings read from environment variables.
type config struct {
	// At least one of the two feeds is required. Both URLs are secrets.
	watchlistRSSURL string          // PLEX_WATCHLIST_RSS_URL: your own watchlist feed; every item is requested
	friendsRSSURL   string          // PLEX_FRIENDS_RSS_URL: friends' watchlists feed, filtered by friendIDs
	friendIDs       map[string]bool // PLEX_FRIEND_IDS (optional): comma-separated friend IDs to keep from the friends' feed; empty keeps everyone
	seerrURL        string          // SEERR_URL (required): e.g. http://<nas-host>:5055
	seerrAPIKey     string          // SEERR_API_KEY (required): Seerr → Settings → General → API Key
	pollInterval    time.Duration   // POLL_INTERVAL (default 5m)
	dataDir         string          // DATA_DIR (default /data): where state.json is kept
	dryRun          bool            // DRY_RUN (default false): log what would be requested, change nothing
	logLevel        slog.Level      // LOG_LEVEL (default info): debug, info, warn, error
}

// loadConfig reads and validates the environment, reporting every problem at once.
func loadConfig() (config, error) {
	var errs []error

	cfg := config{
		watchlistRSSURL: strings.TrimSpace(os.Getenv("PLEX_WATCHLIST_RSS_URL")),
		friendsRSSURL:   strings.TrimSpace(os.Getenv("PLEX_FRIENDS_RSS_URL")),
		seerrURL:        strings.TrimRight(strings.TrimSpace(os.Getenv("SEERR_URL")), "/"),
		seerrAPIKey:     strings.TrimSpace(os.Getenv("SEERR_API_KEY")),
		dataDir:         envOr("DATA_DIR", "/data"),
		friendIDs:       parseList(os.Getenv("PLEX_FRIEND_IDS")),
	}

	if cfg.watchlistRSSURL == "" && cfg.friendsRSSURL == "" {
		errs = append(errs, errors.New("set PLEX_WATCHLIST_RSS_URL, PLEX_FRIENDS_RSS_URL, or both"))
	}
	for name, v := range map[string]string{
		"PLEX_WATCHLIST_RSS_URL": cfg.watchlistRSSURL,
		"PLEX_FRIENDS_RSS_URL":   cfg.friendsRSSURL,
	} {
		if v == "" {
			continue
		}
		if err := checkURL(v); err != nil {
			// Don't echo the value: feed URLs are secrets.
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	if len(cfg.friendIDs) > 0 && cfg.friendsRSSURL == "" {
		errs = append(errs, errors.New("PLEX_FRIEND_IDS is set but PLEX_FRIENDS_RSS_URL is not"))
	}
	if cfg.seerrURL == "" {
		errs = append(errs, errors.New("SEERR_URL is required"))
	} else if err := checkURL(cfg.seerrURL); err != nil {
		errs = append(errs, fmt.Errorf("SEERR_URL %q: %w", cfg.seerrURL, err))
	}
	if cfg.seerrAPIKey == "" {
		errs = append(errs, errors.New("SEERR_API_KEY is required"))
	}

	interval, err := time.ParseDuration(envOr("POLL_INTERVAL", "5m"))
	switch {
	case err != nil:
		errs = append(errs, fmt.Errorf("POLL_INTERVAL: %w (use values like 90s, 5m, 1h)", err))
	case interval < minPollInterval:
		errs = append(errs, fmt.Errorf("POLL_INTERVAL must be at least %s", minPollInterval))
	default:
		cfg.pollInterval = interval
	}

	if cfg.dryRun, err = strconv.ParseBool(envOr("DRY_RUN", "false")); err != nil {
		errs = append(errs, fmt.Errorf("DRY_RUN: %w", err))
	}

	if err := cfg.logLevel.UnmarshalText([]byte(envOr("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}

	return cfg, errors.Join(errs...)
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// parseList splits a comma-separated list into a set, ignoring blanks.
func parseList(s string) map[string]bool {
	set := map[string]bool{}
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			set[v] = true
		}
	}
	return set
}

func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be a full http(s):// URL")
	}
	return nil
}
