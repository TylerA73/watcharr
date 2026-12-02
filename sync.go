package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// watchlist and requester are satisfied by plexFeed and seerrClient; they
// exist so tests can substitute fakes.
type watchlist interface {
	fetch(ctx context.Context) ([]watchlistItem, error)
}

type requester interface {
	lookupTMDBID(ctx context.Context, item watchlistItem) (int, error)
	checkStatus(ctx context.Context, t mediaType, tmdbID int) error
	request(ctx context.Context, t mediaType, tmdbID int) error
}

// feed is one watchlist RSS feed to poll.
type feed struct {
	name      string // "mine" or "friends", for logs
	watchlist watchlist
	friendIDs map[string]bool // only keep items from these friends; empty keeps all
}

// syncer turns new watchlist items into Seerr requests.
type syncer struct {
	feeds  []feed
	seerr  requester
	store  *stateStore
	dryRun bool
	log    *slog.Logger
}

// runOnce does a single poll of every feed. A failing feed doesn't stop the
// others. An item on more than one feed is requested once.
func (s *syncer) runOnce(ctx context.Context) error {
	var errs []error
	for _, f := range s.feeds {
		if err := s.syncFeed(ctx, f); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			errs = append(errs, fmt.Errorf("%s feed: %w", f.name, err))
		}
	}
	return errors.Join(errs...)
}

// syncFeed fetches one feed and requests anything new. Items that fail are
// left unrecorded so the next poll retries them.
func (s *syncer) syncFeed(ctx context.Context, f feed) error {
	items, err := f.watchlist.fetch(ctx)
	if err != nil {
		return err
	}

	var requested, failed int
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		log := s.log.With("feed", f.name, "title", it.title, "type", it.typ, "author", it.author)

		if len(f.friendIDs) > 0 && !f.friendIDs[it.author] {
			log.Debug("skipping item from a friend not in PLEX_FRIEND_IDS")
			continue
		}
		key := it.key()
		if s.store.has(key) {
			continue
		}
		if it.typ == mediaUnknown {
			log.Warn("skipping item of unknown type")
			continue
		}

		id, err := s.seerr.lookupTMDBID(ctx, it)
		switch {
		case errors.Is(err, errNotFound):
			log.Warn("skipping item: no TMDB match", "guids", it.guids)
			continue
		case err != nil:
			log.Error("TMDB lookup failed, will retry next poll", "err", err)
			failed++
			continue
		}
		log = log.With("tmdb", id)

		err = s.seerr.checkStatus(ctx, it.typ, id)
		if err == nil && s.dryRun {
			log.Info("dry run: would request in Seerr")
			continue
		}
		if err == nil {
			err = s.seerr.request(ctx, it.typ, id)
		}
		switch {
		case errors.Is(err, errAlreadyRequested), errors.Is(err, errAlreadyAvailable), errors.Is(err, errBlocklisted):
			if s.dryRun {
				log.Info("dry run: nothing to request", "reason", err)
				continue
			}
			log.Info("nothing to request", "reason", err)
		case err != nil:
			log.Error("request failed, will retry next poll", "err", err)
			failed++
			continue
		default:
			log.Info("requested in Seerr")
			requested++
		}

		if err := s.store.add(key, stateRecord{Title: it.title, RequestedAt: time.Now().UTC()}); err != nil {
			return fmt.Errorf("saving state: %w", err)
		}
	}

	s.log.Info("feed polled", "feed", f.name, "items", len(items), "requested", requested, "failed", failed)
	return nil
}
