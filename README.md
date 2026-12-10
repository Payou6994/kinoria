# Kinoria

Self-hosted media server for the movies, series and live TV of an **Xtream Codes** account (or an M3U playlist),
built for picture and sound fidelity: 4K, HDR10, HLG, Dolby Vision, lossless original audio (TrueHD, DTS-HD MA,
Atmos).

| | |
|---|---|
| ![Home on the TV](docs/screenshots/home.jpg) | ![A film page with its versions and quality badges](docs/screenshots/film.jpg) |
| ![A movie saga](docs/screenshots/saga.jpg) | ![Episodes of a series](docs/screenshots/episodes.jpg) |

*Kinoria TV on a 4K television (interface in French; English is one setting away).*

- **Movies and series**: TMDb details, posters and trailers, several versions of a title grouped (4K / HD), rows by
  genre, recommendations, movie sagas, My list, resume on any device, « Skip intro » and the next episode card
  from a series' first episode (the credits are learned ahead, when the provider connection is free).
- **Picture and sound first**: the TV, Android and iPhone apps play the original file with the device's decoders
  (Dolby Vision, original audio to the amplifier); browsers get a conversion only when they need one.
- **Live TV**: channels by category, favourites, programme guide.
- **The household**: accounts, profiles, kids profiles, permissions, activity and history; French and English.
- **One connection, respected**: Kinoria never opens more provider connections than the subscription allows, shares
  one channel between viewers, and can fall back to another source when one is busy.
- **Third-party players**: Kinoria also answers as an Xtream Codes server (Infuse, TiviMate, TV players).
- **Private**: provider credentials stay on the server, never sent to devices nor written to the logs.

A single Go binary serves the API and the web interface; ffmpeg does the conversions. Images for **amd64** and
**arm64**.

## Quick start

```sh
docker compose -f compose.example.yaml up -d
```

Open `http://<server>:8085`, create the administrator account, enter your Xtream account (or M3U playlist) and,
optionally, a free TMDb key. The step-by-step installation (Docker, Synology, Unraid), access from outside, hardware
transcoding, the apps, updates and backups are in the [guide](docs/guide.md).

## Apps

The TV, Android and iPhone apps play the original file with the device's decoders. The APK and the IPA are attached
to each [release](https://github.com/Payou6994/kinoria/releases); the server also serves its own APK at
`http://<server>:8085/kinoria-tv.apk` and offers the apps its newer version. See the [guide](docs/guide.md#apps).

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

See [CONTRIBUTING.md](CONTRIBUTING.md) for the architecture, the rules and the checks to run. The roadmap and the work
in progress are tracked in the [issues and milestones](https://github.com/Payou6994/kinoria/milestones).

## License

Kinoria is free software under the **GNU Affero General Public License v3.0** ([LICENSE](LICENSE)): you may use,
study, modify and redistribute it; a modified version offered to others, including as an online service, must be
offered with its source code under the same license.

Third-party components, each under its own license: ffmpeg (LGPL/GPL, in the Docker image), AndroidX Media3 (Apache
2.0) and its FFmpeg decoder (Jellyfin, GPL-3.0), AetherEngine (LGPL-3.0, iOS app), React (MIT), Archivo and Source
Serif 4 fonts (SIL Open Font License), Go and npm modules listed in `go.mod` and `web/package.json`.
