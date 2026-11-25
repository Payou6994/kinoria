# Kinoria

Interface de streaming auto-hébergée, « façon Netflix », pour les films et séries d'un compte **Xtream Codes** :
bannière, rangées par genre, recherche, fiches TMDb, versions (4K / HD), langue audio, séries par saison, plusieurs
comptes et profils. Un seul binaire Go sert l'API et l'interface web ; ffmpeg convertit à la volée ce que le navigateur
ne lit pas.

Les identifiants du fournisseur restent sur le serveur : ils ne sont jamais envoyés aux navigateurs ni écrits dans les
journaux. Kinoria respecte le nombre de connexions simultanées du compte.

## Démarrage

```sh
cp .env.example .env        # PUID/PGID, et éventuellement le compte Xtream
docker compose -f compose.example.yaml up -d
```

Interface : http://localhost:8085. Au premier lancement, créez le compte administrateur, puis renseignez la source
(compte Xtream) et la clé TMDb dans Administration › Serveur.

## Configuration

Tout se règle dans l'administration. Les variables d'environnement ne servent qu'à démarrer avec une base vide.

| Variable | Défaut | Rôle |
|---|---|---|
| `KINORIA_ADDR` | `:8080` | Adresse d'écoute |
| `KINORIA_DB` | `/data/kinoria.db` | Base SQLite |
| `XTREAM_URL` | | Adresse du serveur Xtream (http://hôte:port) |
| `XTREAM_USER` / `XTREAM_PASSWORD` | | Compte Xtream |
| `KINORIA_SYNC_INTERVAL` | `6h` | Fréquence de synchronisation |
| `KINORIA_EXCLUDE_GENRES` | | Genres ignorés, séparés par des virgules |
| `TMDB_API_KEY` | | Clé API v3 ou jeton v4 TMDb : résumés, logos, distribution, bandes-annonces, Top 10 |
| `TMDB_LANGUAGE` | `fr-FR` | Langue des métadonnées TMDb |
| `KINORIA_VAAPI_DEVICE` | `/dev/dri/renderD128` | GPU Intel pour le transcodage HEVC → H.264 (facultatif) |

Dispatcharr reste utilisable comme source (variables `DISPATCHARR_URL`, `DISPATCHARR_USER`, `DISPATCHARR_PASSWORD`).

## Développement

```sh
cd web && npm install && npm run build && cd ..
go run ./cmd/kinoria          # API + front sur :8080
cd web && npx vite            # front à chaud sur :5173, /api relayé vers :8080
```

Avant de committer : `gofmt -l .`, `go vet ./...`, `go test ./...`, `cd web && npx tsc --noEmit && npm run build`.

## Feuille de route

TV en direct (chaînes, guide des programmes), reprise de lecture par profil, sous-titres, recommandations,
client Android TV.
