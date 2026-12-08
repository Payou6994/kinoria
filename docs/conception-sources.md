# Sources: generic Xtream and Dispatcharr

> Update: the Dispatcharr adapter was removed (phase 1.4 of the roadmap). Kinoria reads an Xtream account directly;
> this document remains as a record of the design of the `source.Source` interface.

Goal: make Kinoria usable by people other than its author. The main source is an **Xtream Codes** account (direct
provider, or any compatible server). **Dispatcharr** remains an optional adapter, recommended when live TV shares the
same subscription (it counts the connections of both uses).

Design drawn up on 25/11/2026 from the current code, the Dispatcharr API and existing projects: Jellyfin.Xtream,
Jellyfin-Xtream-Library (JXL), IPTVnator (IPN) and Dispatcharr's VOD sync (DSP).

## 1. What changes, what stays

- Stays as is: local relay (`internal/play/relay.go`) and Range requests, ffmpeg remux and transcoding, audio tracks,
  player, series on the interface side, profiles, My list, TMDb.
- Changes: catalogue sync, episode list, technical details and stream opening go through a `source.Source`
  interface instead of calling `dispatcharr.Client` directly.
- Rule from `CONTRIBUTING.md`: "everything goes through the configured source". No stream URL and no source credential is
  sent to the browser or written to the logs.

## 2. `internal/source` interface

```go
type Source interface {
    Kind() string                                     // "xtream" | "dispatcharr"
    Account(ctx) (Account, error)                     // account status: expiry, active / max connections
    Movies(ctx, fn func([]Item) error) error          // full catalogue, in batches
    Series(ctx, fn func([]Item) error) error
    MovieDetails(ctx, StreamRef) (Tech, error)        // provider call: on demand, cached
    Episodes(ctx, seriesRef string) ([]Episode, error)// provider call: on demand, cached
    Open(ctx, StreamRef, rangeHeader string) (*http.Response, error) // server side only
    Capabilities() Caps                               // SharedConnections (Dispatcharr), Versions…
}
```

- `Item`: stream key at the source, raw name, year, declared tmdb/imdb, category, container, date added, poster,
  rating, summary, genres.
- `StreamRef`: everything needed to reopen a stream (Xtream: `stream_id` + extension; Dispatcharr: uuid +
  `stream_id`).
- The two adapters: `source/xtream` (new) and `source/dispatcharr` (the current code moved, without changing its
  behaviour).

## 3. Data model

- `titles` keeps a **stable Kinoria id**. My list, progress and preferences only reference this id, never a
  `stream_id` or a Dispatcharr uuid (these can change from one sync to the next, cf. DSP #961/#973).
- New `streams` table: one row per (source, stream key) → `title_id`, category, container, labels, cached technical
  details, `last_seen`. A movie's "versions" are its `streams` rows.
- Identity key of a title (DSP, IPN): `tmdb_id` declared by the source, otherwise `imdb_id`, otherwise normalised
  name + year, always in the same language. **No grouping on a tmdb id guessed** by a TMDb search (a movie and its
  remake can land on the same id; a wrong grouping cannot be undone, JXL).
- Source change: the catalogue is rebuilt, then My list and progress are reattached to the new titles by tmdb/imdb.

## 4. Sync (Xtream)

- A single `get_vod_streams` without `category_id` (then `get_series`), processed in batches;
  `last_seen = start of the sync`, then deletion of streams not seen again (DSP).
- Safeguards: abort if the category list is empty; no deletion if more than about 20% of the catalogue would
  disappear (DSP, JXL).
- No per-title call during the sync. `get_vod_info` (technical details) and `get_series_info` (episodes) only when a
  title is opened or playback starts, then cached; a series is only re-read if `last_modified` has changed (JXL).
- Tolerant JSON responses: numbers as text, object instead of list, "0" or "" for "no tmdb", `added` field as a
  timestamp or a date (JX, JXL).
- One request gateway per host: minimum delay between calls, pause and gradual resumption on HTTP 429 (60 s max),
  configurable User-Agent (JXL). Xtream panels ban IPs that are too eager.

## 5. Names, languages and versions

- Name cleaning: provider prefixes including the Unicode bars `│┃｜`; removed pieces are kept as labels; if what
  remains is no longer a real title ("65", "AKA", "IF"), the whole name is kept (JX, IPN).
- Language and version derived from **editable rules** `pattern=LABEL` on the category name ("4K", "VOSTFR",
  "MULTI"…), set in administration (JXL, DSP).
- Quality: technical details first (width in pixels, not height: widescreen movies have a reduced height), categories
  and names only as hints; a quality guessed from the name is never used for ranking (IPN). "Video" tracks that are
  only cover art (png, mjpeg) are ignored (already done).
- Default version: the best HD one without Dolby Vision; 4K remains a choice (already done for Dispatcharr).

## 6. Simultaneous connections

- Administration screen: active / maximum connections and expiry date (Xtream `user_info`).
- Kinoria counts its own playbacks (one relay = one connection; Range requests from the same relay do not count as
  new connections, a known DSP pitfall). "Maximum simultaneous streams" setting (default: the account maximum).
  Beyond that, playback is refused with a clear message.
- With the Dispatcharr adapter, counting remains Dispatcharr's (TV + movies).

## 7. Administration

- Choice of source (Xtream or Dispatcharr), address, credentials (stored, never returned), "Test" button.
- Choice of categories / languages to import (JX, DSP, JXL); the current exclusion by genres remains.
- Version label rules.

## 8. Steps

1. `source` interface and Dispatcharr code moved behind it, without behaviour change. Existing tests green.
2. Xtream client: `player_api.php`, tolerant JSON, request gateway, tests on recorded responses.
3. `streams` table, Xtream sync (movies then series), grouping, safeguards, name cleaning.
4. Technical details (`get_vod_info`), episodes (`get_series_info`), playback through the relay with version choice.
5. Administration: source, test, categories, label rules, account status, connection limit.
6. Validation: Dispatcharr unchanged for the author; Xtream tested on a copy of the database, first through
   Dispatcharr's Xtream API (connection counting preserved), then, with approval, directly at the provider with TV
   switched off.

## Sources

- Jellyfin.Xtream: https://github.com/Kevinjil/Jellyfin.Xtream
- Jellyfin-Xtream-Library: https://github.com/firestaerter3/Jellyfin-Xtream-Library
- IPTVnator: https://github.com/4gray/iptvnator
- Dispatcharr: https://github.com/Dispatcharr/Dispatcharr (apps/vod/tasks.py, apps/output/views.py, apps/proxy/vod_proxy)
