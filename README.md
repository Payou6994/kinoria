# Bingarr

Interface de streaming auto-hébergée pour un catalogue IPTV (films, séries) : bannière, rangées par genre, recherche, et à venir suivi de lecture par profil et recommandations.

Bingarr lit le catalogue VOD exposé par [Dispatcharr](https://github.com/Dispatcharr/Dispatcharr), l'indexe dans SQLite et sert l'interface web depuis un binaire Go unique.

## Démarrage

```sh
cp .env.example .env        # renseigner l'accès Dispatcharr et PUID/PGID
docker compose -f compose.example.yaml up -d
```

Interface : http://localhost:8085.

## Configuration

| Variable | Défaut | Rôle |
|---|---|---|
| `BINGARR_ADDR` | `:8080` | Adresse d'écoute |
| `BINGARR_DB` | `/data/bingarr.db` | Base SQLite |
| `DISPATCHARR_URL` | | URL de Dispatcharr |
| `DISPATCHARR_USER` / `DISPATCHARR_PASSWORD` | | Compte Dispatcharr (lecture) |
| `BINGARR_SYNC_INTERVAL` | `6h` | Fréquence de synchronisation |
| `BINGARR_EXCLUDE_GENRES` | | Genres ignorés, séparés par des virgules |
| `TMDB_API_KEY` | | Clé API v3 ou jeton v4 TMDb : genres, résumés et fonds d'écran manquants |
| `TMDB_LANGUAGE` | `fr-FR` | Langue des métadonnées TMDb |

## Développement

```sh
cd web && npm install && npm run build && cd ..
go run ./cmd/bingarr          # API + front sur :8080
cd web && npm run dev         # front à chaud sur :5173, /api relayé vers :8080
```

## API

| Méthode | Chemin | |
|---|---|---|
| GET | `/api/health` | État et nombre de titres |
| GET | `/api/home?kind=movie\|series` | Titre mis en avant et rangées |
| GET | `/api/titles/{id}` | Fiche |
| GET | `/api/search?q=` | Recherche par titre |
| GET / POST | `/api/sync` | État / lancement d'une synchronisation |

## Feuille de route

1. Prototype : catalogue, accueil, recherche.
2. MVP : lecture via le proxy Dispatcharr, profils, « Reprendre », épisodes, fiches TMDb, PWA.
3. Client Android TV.
4. Version 2 : connexion directe Xtream, sans Dispatcharr.
