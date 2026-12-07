# Kinoria

Self-hosted media server for the movies, series and live TV of an **Xtream Codes** account (or an M3U playlist),
built for picture and sound fidelity: 4K, HDR10, HLG, Dolby Vision, lossless original audio (TrueHD, DTS-HD MA,
Atmos).

| | |
|---|---|
| ![Home on the TV](docs/screenshots/home.jpg) | ![A film page with its versions and quality badges](docs/screenshots/film.jpg) |
| ![A movie saga](docs/screenshots/saga.jpg) | ![Episodes of a series](docs/screenshots/episodes.jpg) |

*Kinoria TV on a 4K television (interface in French; English is one setting away).*

- **Catalogue**: movies and series enriched by TMDb (summaries, posters, logos, cast, trailers, Top 10), several
  versions of a title (4K / HD) grouped together, rows by genre, recommendations « because you watched… », movie sagas
  (TMDb collections, in order), search, My list, resume playback across devices.
- **Live TV**: channels by category, favourites, programme guide, channel banner with the current and next programme.
- **Players**: one Kinoria player on every device. The TV, Android and iOS apps play the **original file** with the
  device's own decoders (Dolby Vision, original audio to the amplifier, frame rate matched on TV); the browser gets a
  conversion only when it cannot play the file (audio converted, video copied, or GPU transcoding as a last resort).
  Audio, subtitles and speed in one panel, « Skip intro » and a next episode card at the end credits (credits found
  by comparing the episodes' audio while they play, no extra provider connection), picture in picture and AirPlay
  on iPhone.
- **Multi-user**: accounts and profiles, kids profiles (age rating), permissions, current activity, history, backup.
  Interface in French and English, per profile.
- **One connection, shared**: Kinoria respects the subscription's number of simultaneous connections. Several
  viewers of the same channel share one connection; several providers or playlists can be added, and playback falls
  back to another source when one is busy.
- **Private**: the provider credentials stay on the server; they are never sent to browsers or apps, nor written to
  the logs.

A single Go binary serves the API and the web interface; ffmpeg does the conversions. Images for **amd64** and
**arm64**.

## Installation

Step-by-step guides: [Docker](docs/installation/docker.md), [Synology](docs/installation/synology.md),
[Unraid](docs/installation/unraid.md). In short:

### What you need

- A machine running Docker (NAS, server, PC, Raspberry Pi 4 or 5) on amd64 or arm64.
- An **Xtream Codes** account (server address, username, password), or an M3U playlist.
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
movies if the playlist contains any). The order is the preference: a title offered by several sources plays from the
first one with a free connection, otherwise playback falls back to the next one.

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

## Apps

The apps play the original file with the device's decoders; the server only relays it. Each version's APK and IPA
are attached to its [GitHub release](https://github.com/Payou6994/kinoria/releases). On first launch, enter the server
address (for example `http://192.168.1.10:8085`); it can be changed later in the account menu › "Change server".

### TV: Fire TV, Android TV

Driven with the remote: arrows to move, OK to open, Back to go back. In the player, OK pauses, ← / → skip 10 s, the
arrows reach the buttons (audio, subtitles and speed, next episode); in live TV, CH+ / CH− change channel. Pressing
Home during a movie saves the position and frees the provider connection.

Installation on Fire TV with the **Downloader** app (Amazon Appstore):

1. Settings › My Fire TV › Developer options › Apps from unknown sources: allow Downloader.
2. In Downloader: `http://<server-address>:8085/kinoria-tv.apk`, then Install. The Kinoria server serves the app of
   its version itself (no sign-in needed); the exact address is shown in Administration › Dashboard.

Updates install over the previous version the same way.

### Android phones and tablets

The same APK: on a phone or a tablet it shows the touch interface. Open `http://<server-address>:8085/kinoria-tv.apk`
in the phone's browser and allow it to install apps. In the player, a tap shows the controls, a double tap on the
left or right skips 10 s; in live TV, swipe up or down to change channel. Picture in picture is available.

### iPhone and iPad

`kinoria-ios.ipa` from the release. It is not signed by an Apple Developer account: install it with
[Sideloadly](https://sideloadly.io) or AltStore and your Apple ID (signature valid for 7 days, to be renewed). After
installing, allow Settings › Privacy & Security › Local Network › Kinoria, or the app cannot reach a server on the
home network. The player offers picture in picture and AirPlay.

### Browser

Any recent browser, on a computer, a phone or a tablet. It can be installed as an app: "Install app" (Chrome, Edge)
or, on iPhone and iPad, Share › "Add to Home Screen". Safari receives conversions and live TV as HLS segments
(without re-encoding the video); other browsers receive a fragmented MP4 stream.

## API

The API is described in OpenAPI 3.1: `http://<server>:8085/api/openapi.yaml` (no sign-in needed). Every response
carries the `Kinoria-API-Version` header. Authentication uses a session cookie (`POST /api/login`).

## Updating

```sh
docker compose -f compose.example.yaml pull kinoria
docker compose -f compose.example.yaml up -d kinoria
```

Versions: `latest` follows the released versions (`1.0.0`, `1.1.0`…, see the GitHub releases and their notes);
`edge` follows the `main` branch between releases, for testing. Pin a version with `ghcr.io/payou6994/kinoria:1.0`.

Only the Kinoria container is recreated; the database is migrated automatically at startup. Update the TV, Android and
iOS apps with the files of the same version.

## Backup

Administration › Server › "Backup": "Download a backup" gives a full copy of the server, taken without stopping it
(accounts, profiles, My list, resume points, favourites, history, settings; it contains the provider credentials and
the TMDb key: keep it somewhere safe). To restore it, on this server or a fresh installation (create a temporary
administrator first): "Restore", then sign in again with an account from the backup.

Without the interface: stop the container and copy the `KINORIA_DATA` folder (`kinoria.db*` files).

## Technical settings

Two variables remain available, rarely useful: `KINORIA_ADDR` (listen address, `:8080` by default) and `KINORIA_DB`
(SQLite database, `/data/kinoria.db` by default).

## Development

```sh
cd web && npm install && npm run build && cd ..
go run ./cmd/kinoria          # API + front end on :8080
cd web && npx vite            # hot-reloaded front end on :5173, /api proxied to :8080
```

- `cmd/kinoria`, `internal/`: Go server (API, catalogue, sources, playback, SQLite store).
- `web/`: React + TypeScript interface, embedded in the binary.
- `tv/`: Android app (Fire TV, Android TV, phones), `ios/`: iPhone and iPad app.
- `docs/maquette-avant-premiere.html`: the reference mockup of the interface.

Before committing: `gofmt -l .`, `go vet ./...`, `go test ./...`,
`cd web && npx tsc --noEmit && npm run i18n && npm run build`. Every change goes through a pull request; the roadmap
and the work in progress are tracked in the [issues and milestones](https://github.com/Payou6994/kinoria/milestones).

## License

Kinoria is free software under the **GNU Affero General Public License v3.0** ([LICENSE](LICENSE)): you may use,
study, modify and redistribute it; a modified version offered to others, including as an online service, must be
offered with its source code under the same license.

Third-party components, each under its own license: ffmpeg (LGPL/GPL, in the Docker image), AndroidX Media3 (Apache
2.0) and its FFmpeg decoder (Jellyfin, GPL-3.0), AetherEngine (LGPL-3.0, iOS app), React (MIT), Archivo and Source
Serif 4 fonts (SIL Open Font License), Go and npm modules listed in `go.mod` and `web/package.json`.
