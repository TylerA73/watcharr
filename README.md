# watcharr

Watches Plex watchlists (yours and your friends') and requests new movies and shows in [Seerr](https://github.com/seerr-team/seerr),
so friends can request media just by watchlisting it in Plex. They don't need a Seerr account,
and Seerr doesn't have to be reachable from the internet.

## How it works

Every `POLL_INTERVAL`, watcharr:

1. fetches your watchlist RSS feed and/or your friends' watchlist RSS feed,
2. from the friends' feed, keeps only items from the friends in `PLEX_FRIEND_IDS` (or everyone, if unset),
3. skips items it has handled before (tracked in `/data/state.json`),
4. looks up the TMDB ID through Seerr's search (the feed only has IMDb/TVDB IDs),
5. skips it if Seerr says it's already available or blocklisted (Seerr would otherwise create a new request),
6. requests it in Seerr (shows request all seasons). A title on both feeds is requested once.

If a request fails, the item is retried on the next poll. If Seerr says something is already requested or
available, watcharr records it and moves on.

> **First run:** everything already on the watchlist counts as new. Run with `DRY_RUN=true` first to see what
> would be requested.

## Finding a friend's ID

The friends' feed doesn't name friends; each item carries an opaque `<author>` ID. These are not the IDs in the
feed URLs. Run with `DRY_RUN=true` and `LOG_LEVEL=debug`, and match the `author=` values in the log to titles you
know are on that person's watchlist.

## Setup (Synology Container Manager)

The image is published to `ghcr.io/tylera73/watcharr` for `linux/amd64` and `linux/arm64`.

The image is private while the repo is: log the NAS in to GHCR first (`docker login ghcr.io` with a classic personal
access token that has the `read:packages` scope).

Run it as a Container Manager project (or plain `docker compose`) with:

- image `ghcr.io/tylera73/watcharr:latest`,
- the environment variables under [Configuration](#configuration),
- a host folder mounted at `/data`, so `state.json` survives restarts and updates,
- a restart policy such as `unless-stopped`.

Start with `DRY_RUN=true`, check the container's logs, then switch it to `false`.

## Images and releases

GitHub Actions (`.github/workflows/release.yml`) runs the tests on every pull request. **Every merge to `main` is a
release**: the workflow picks the next version, publishes the image, tags the commit and creates a GitHub release.

| Event | Version | Image tags |
| --- | --- | --- |
| Merge to `main` | next patch (`0.1.0` → `0.1.1`) | `0.1.1`, `0.1`, `0`, `latest` |
| Actions → release → **Run workflow** on `main`, bump `minor` / `major` | `0.2.0` / `1.0.0` | same pattern |
| Pull request | none (tests only) | none |

The first release is `v0.1.0`. Merges that only change Markdown files don't release. Re-running a release reuses
that commit's version instead of making a new one. The running version is logged at startup (`version=0.1.1`).

### Automatic updates with Watchtower

With the `:latest` tag, Watchtower pulls each new release and restarts the container. If Watchtower runs with
`--label-enable`, give the container the label `com.centurylinklabs.watchtower.enable=true`. Watchtower needs the same
GHCR login as the NAS while the image is private. `/data` is a volume, so `state.json` survives updates.

## Configuration

All settings are environment variables.

| Variable | Required | Default | Description |
| --- | --- | --- | --- |
| `PLEX_WATCHLIST_RSS_URL` | one of these | | Your watchlist RSS feed URL (secret; needs Plex Pass). Everything is requested |
| `PLEX_FRIENDS_RSS_URL` | one of these | | Your friends' watchlist RSS feed URL (secret; needs Plex Pass) |
| `PLEX_FRIEND_IDS` | no | everyone | Comma-separated friend IDs to keep from the friends' feed (the feed's `<author>`, logged as `author=`) |
| `SEERR_URL` | yes | | Seerr base URL, e.g. `http://<nas-host>:5055` |
| `SEERR_API_KEY` | yes | | Seerr API key |
| `POLL_INTERVAL` | no | `5m` | Go duration, minimum `30s` |
| `DRY_RUN` | no | `false` | Log what would be requested without doing it |
| `LOG_LEVEL` | no | `info` | `debug`, `info`, `warn`, `error` |
| `DATA_DIR` | no | `/data` | Where `state.json` is stored |

## Development

```sh
go test ./...
go run .                          # needs the env vars above
docker build -t watcharr:dev .    # local image
```
