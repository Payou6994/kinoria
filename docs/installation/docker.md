# Installing Kinoria with Docker

For any Linux machine running Docker: server, PC, mini server, Raspberry Pi 4 or 5 (64-bit).
The image `ghcr.io/payou6994/kinoria` exists for **amd64** (Intel, AMD) and **arm64** (64-bit ARM): Docker
automatically picks the one matching the machine.

## What you need

- Docker with the Compose plugin (`docker compose version`).
- An Xtream Codes account (address, username, password).
- Optional: a free TMDb key ([themoviedb.org](https://www.themoviedb.org/settings/api)) for summaries, posters, logos
  and trailers.

## 1. Prepare the folder

```sh
mkdir -p ~/kinoria && cd ~/kinoria
curl -fsSLO https://raw.githubusercontent.com/Payou6994/kinoria/main/compose.example.yaml
curl -fsSL https://raw.githubusercontent.com/Payou6994/kinoria/main/.env.example -o .env
mkdir -p data  # database folder, created by you: you own it
id -u; id -g   # to copy into .env (PUID, PGID)
```

In `.env`:

| Variable       | Purpose                                                               | Example  |
|----------------|-----------------------------------------------------------------------|----------|
| `PUID`, `PGID` | owner of the data files on the host                                   | `1000`   |
| `KINORIA_DATA` | database folder (`kinoria.db`), the only one to back up               | `./data` |

Nothing else: the Xtream account, TMDb and categories are set in the interface.

## 2. Start

```sh
docker compose -f compose.example.yaml up -d
docker compose -f compose.example.yaml logs -f kinoria   # Ctrl+C to quit
```

Kinoria runs as your user (`PUID:PGID`): the `data` folder must belong to it (created in step 1, or
`sudo chown 1000:1000 data`). Kinoria answers on port **8085**: open `http://<machine-address>:8085` and follow the
wizard (administrator, provider, TMDb, categories). Do it right away, before exposing Kinoria to the outside: as long
as no administrator exists, whoever comes first creates one.

Without Compose, the one-command equivalent (create the `./data` folder beforehand, owned by `PUID:PGID`):

```sh
docker run -d --name kinoria --restart unless-stopped --user 1000:1000 \
  -p 8085:8080 -v "$PWD/data:/data" -e TZ=Europe/Paris ghcr.io/payou6994/kinoria:latest
```

## 3. Hardware transcoding (Intel, optional)

On an **amd64 machine with an Intel processor** (Quick Sync), Kinoria converts HEVC to H.264 with the GPU for
browsers that cannot play HEVC. Add to the `kinoria` service:

```yaml
    devices:
      - /dev/dri:/dev/dri
    group_add:
      - "105"   # GID of /dev/dri/renderD128: ls -ln /dev/dri
```

`ls -ln /dev/dri` shows the GID (4th column) of `renderD128`. Administration › Dashboard then shows "Hardware
transcoding: available", or the reason for a failure.

Without an Intel GPU (AMD, ARM, Raspberry Pi), conversions stay in software: they work, but a 4K movie may exceed
what the processor can convert in real time. The Kinoria apps (TV, Android, iPhone) are not affected: they play the
original file, without conversion.

## 4. Updating

```sh
docker compose -f compose.example.yaml pull kinoria
docker compose -f compose.example.yaml up -d kinoria
```

The database is migrated automatically at startup.

## 5. Access from outside

Behind a reverse proxy with HTTPS (Caddy, Traefik, Nginx Proxy Manager…), pointing to port 8085. No WebSocket; allow
long read timeouts (a movie lasts several hours). The proxy must pass `X-Forwarded-Proto: https` (session cookie
marked "Secure") and `X-Forwarded-For` (sign-in attempt limit per device); the HSTS header is set on the proxy. Caddy
and Traefik do this by default. Caddy example:

```
kinoria.example.com {
	reverse_proxy 127.0.0.1:8085
}
```

## Backup

Administration › Server › "Backup", or, with the container stopped, a copy of the `KINORIA_DATA` folder.
