# Kinoria

Self-hosted, "Netflix-like" streaming interface for the movies and series of an **Xtream Codes** account: banner,
rows by genre, search, TMDb details, versions (4K / HD), audio language, series by season, multiple accounts and
profiles. A single Go binary serves the API and the web interface; ffmpeg converts on the fly whatever the browser
cannot play.

The provider credentials stay on the server: they are never sent to browsers nor written to the logs. Kinoria
respects the account's number of simultaneous connections.

## Installation

Step-by-step guides: [Docker](docs/installation/docker.md), [Synology](docs/installation/synology.md),
[Unraid](docs/installation/unraid.md). In short:

### What you need

- A machine running Docker (NAS, server, PC, Raspberry Pi 4 or 5) on **amd64** or **arm64**: the image exists for
  both, Docker picks the one matching the machine.
- An **Xtream Codes** account: server address, username, password (provided by your subscription).
- Optional but recommended: a free **TMDb key** ([themoviedb.org](https://www.themoviedb.org/settings/api)) for
  summaries, posters, logos, trailers and the Top 10.

### 1. Start the container

Copy `compose.example.yaml` (and, if needed, `.env.example` to `.env`), then:

```sh
docker compose -f compose.example.yaml up -d
```

- `PUID` / `PGID`: owner of the data files on the host (`id -u` / `id -g`).
- `KINORIA_DATA`: host folder holding the database (`kinoria.db`). It is the only one to back up.
- The published port is 8085 (the container listens on 8080).

No other variable is needed: everything is configured in the interface.

### 2. First start

Open http://server-address:8085:

1. **Administrator account**: username and password (8 characters minimum).
2. **Provider**: Xtream address, username and password. Kinoria tests the account before continuing.
3. **TMDb**: paste the key, or "Skip" (it can be added later in Administration › Server).
4. **Categories**: the provider's categories, grouped by language or country. "Keep only" keeps a single group (for
   example FR); also untick what does not interest you (sports, adult…).
5. **Synchronisation**: Kinoria reads the catalogue (one to two minutes for a few tens of thousands of titles). TMDb
   details are then filled in in the background, starting with what is shown on the home page.

> **Security**: as long as no administrator exists, the first person to open Kinoria creates one (the wizard is open
> to anyone). Do this first start right after launching the container, on your own network, before exposing it to
> the outside.

**Several providers**: Administration › Server › "Sources" adds other Xtream accounts or M3U playlists (channels, and
movies if the playlist contains any; HLS channels are played through ffmpeg). The order is the preference: a title
offered by several sources plays from the first one with a free connection, otherwise playback falls back to the
next one.

Everything remains editable in **Administration › Server**: account, categories, version labels, simultaneous
streams, synchronisation frequency, TMDb language. Other household members are created in
**Administration › Users**.

### 3. Access from outside (optional)

Put Kinoria behind your usual reverse proxy (Traefik, Caddy, Nginx Proxy Manager, Pangolin…) with HTTPS, pointing to
port 8085. No special setting: no WebSocket, playback goes through plain HTTP requests (allow long read timeouts, as
playing a movie can last several hours).

### 4. Hardware transcoding (optional)

Browsers that cannot play HEVC receive an H.264 version transcoded by the Intel GPU (VAAPI, amd64 machines; elsewhere
the conversion stays in software). To enable it, give the container access to the GPU:

```yaml
    devices:
      - /dev/dri:/dev/dri
    group_add:
      - "video"   # or the GID owning /dev/dri/renderD128 on the host
```

### 5. On the TV: Kinoria TV app (Fire TV, Android TV)

An Android app shows Kinoria full screen and is driven with the remote: arrows to move, OK to open, Back to go back;
in the player, ←/→ skip back or forward 10 s, ↓ gives access to the buttons (audio, subtitles, next episode). The
remote's play/pause and fast-forward/rewind keys work too. Pressing Home during a movie saves the position and frees
the provider connection.

Installation on Fire TV with the **Downloader** app (Amazon Appstore):

1. Settings › My Fire TV › Developer options › Apps from unknown sources: allow Downloader.
2. In Downloader: `http://<server-address>:8085/kinoria-tv.apk`, then Install. The Kinoria server serves the app
   itself (no sign-in needed); the exact address is shown in Administration › Dashboard.
3. On first launch, enter the server address (for example `http://192.168.1.10:8085`); the Menu key ≡ (or the
   account menu › "Change server") lets you change it later.

Updates are installed over the top the same way. The code is in `tv/`, built by `.github/workflows/tv.yml`; each new
version triggers a rebuild of the Docker image, which embeds it.

### 6. On phones and tablets

**Installable web app** (Android, iPhone, iPad, computer): open Kinoria in the browser, then "Install app" (Chrome,
Edge) or, on iPhone and iPad, Share › "Add to Home Screen". Kinoria then opens full screen with its icon; on phones,
the sections become tabs at the bottom of the screen.

**iOS app** (iPhone, iPad): the code is in `ios/` (SwiftUI, full-screen web view), built by
`.github/workflows/ios.yml` on a GitHub Mac runner and published in the "ios" GitHub release (`kinoria-ios.ipa`).
Without an Apple Developer account the app is not signed: install it with [Sideloadly](https://sideloadly.io) or
AltStore and your Apple ID (signature valid for 7 days, to be renewed). On first launch, enter the server address; it
can be changed later in the account menu › "Change server".

Safari and the iOS app cannot play converted streams sent in one piece: for them, Kinoria cuts conversions and live TV
into **HLS** segments (without re-encoding), served for the duration of playback. They keep the original audio when
the device can play it (Dolby Digital, Dolby Digital Plus and Atmos) and receive other multichannel audio as Dolby
Digital Plus 5.1; other browsers receive AAC 5.1 (or stereo for stereo source audio).

### 7. API

The API is described in OpenAPI 3.1: `http://<server>:8085/api/openapi.yaml` (no sign-in needed). Every response
carries the `Kinoria-API-Version` header. Authentication uses a session cookie (`POST /api/login`).

### Updating

```sh
docker compose -f compose.example.yaml pull kinoria
docker compose -f compose.example.yaml up -d kinoria
```

Versions: `latest` follows the released versions (`1.0.0`, `1.1.0`…, see the GitHub releases and their notes);
`edge` follows the `main` branch between releases, for testing. Pin a version with `ghcr.io/payou6994/kinoria:1.0`.

Only the Kinoria container is recreated; the database is migrated automatically at startup.

### Backup

Administration → Server → "Backup": "Download a backup" gives a full copy of the server, taken without stopping it
(accounts, profiles, My list, resume points, favourites, history, settings; it contains the provider credentials and
the TMDb key: keep it somewhere safe). To restore it, on this server or a fresh installation (create a temporary
administrator first): "Restore", then sign in again with an account from the backup.

Without the interface: stop the container and copy the `KINORIA_DATA` folder (`kinoria.db*` files).

### Technical settings

Two variables remain available, rarely useful: `KINORIA_ADDR` (listen address, `:8080` by default) and `KINORIA_DB`
(SQLite database, `/data/kinoria.db` by default).

## Development

```sh
cd web && npm install && npm run build && cd ..
go run ./cmd/kinoria          # API + front end on :8080
cd web && npx vite            # hot-reloaded front end on :5173, /api proxied to :8080
```

Before committing: `gofmt -l .`, `go vet ./...`, `go test ./...`, `cd web && npx tsc --noEmit && npm run build`.

## Roadmap

1. Server foundation: category sorting, large-scale TMDb enrichment, first-start wizard.
2. Movies and series: resume playback, watched / unwatched, subtitles, pages and filters.
3. Live TV: channels, programme guide.
4. Plex-style multi-user: invitations, permissions, current activity, history, backup.
5. Clients: installable app (PWA), iOS app, hardware transcoding, Android TV, documented API.
6. Release: multi-architecture image (amd64, arm64) and installation guides, English interface.

## License

Kinoria is free software under the **GNU Affero General Public License v3.0** ([LICENSE](LICENSE)): you may use,
study, modify and redistribute it; a modified version offered to others, including as an online service, must be
offered with its source code under the same license.

Third-party components, each under its own license: ffmpeg (LGPL/GPL, in the Docker image), AndroidX Media3 (Apache
2.0) and its FFmpeg decoder (Jellyfin, GPL-3.0), AetherEngine (LGPL-3.0, iOS app), React (MIT), Archivo and Source
Serif 4 fonts (SIL Open Font License), Go and npm modules listed in `go.mod` and `web/package.json`.
