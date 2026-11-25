# Bingarr — notes pour Claude Code

Interface de streaming auto-hébergée « façon Netflix » pour un catalogue IPTV exposé par Dispatcharr.
Réponses, commentaires de code et documentation en français ; messages de commit en anglais.

## Architecture

- `cmd/bingarr` : point d'entrée (serveur HTTP + tâches de fond).
- `internal/app` : configuration serveur stockée en base (Dispatcharr, TMDb, synchro), clients recréés à chaud, boucles de synchro et de tendance.
- `internal/store` : SQLite (modernc, sans CGO). Migrations par ajout de colonnes dans `migrate()`. Comptes, sessions, profils, Ma liste, réglages.
- `internal/catalog` : synchronisation Dispatcharr → SQLite (`/api/vod/movies|series/`), nettoyage des titres, exclusion par genres.
- `internal/tmdb` : enrichissement (résumé, genres, logos, distribution, bandes-annonces, affiches) et tendance hebdomadaire (Top 10).
- `internal/dispatcharr` : client REST (JWT), proxy de lecture `/proxy/vod/{movie|episode}/{uuid}`, fiche technique `provider-info`.
- `internal/play` : lecture directe (MP4, Range relayé) ou remux ffmpeg à la volée (MKV/TS → MP4 fragmenté, son AAC).
- `internal/api` : routes HTTP, authentification par cookie de session (bcrypt), administration (`/api/admin/*`).
- `web/` : React 18 + TypeScript + Vite, embarqué dans le binaire (`web/dist`). Style « Ciné-club » dans `src/theme.css` (fond prune, ambre, titres Plus Jakarta Sans, texte Inter).

## Règles

- Aucun appel direct au fournisseur IPTV : tout passe par Dispatcharr. Les endpoints Dispatcharr qui déclenchent un appel fournisseur
  (`provider-info`, lecture) ne sont appelés qu'à la demande d'un utilisateur, et leur résultat est mis en cache.
- Ne jamais renvoyer de secret (mot de passe Dispatcharr, clé TMDb) à l'interface.
- Tester avant de committer : `gofmt -l .`, `go vet ./...`, `go test ./...`, `cd web && npx tsc --noEmit && npm run build`.

## Développement local

```sh
cd web && npm install && npm run build && cd ..
BINGARR_DB=./dev.db BINGARR_ADDR=127.0.0.1:8080 go run ./cmd/bingarr   # premier lancement : page de création de l'admin
cd web && npx vite                                                       # front à chaud sur :5173, /api relayé vers :8080
```

Sans Dispatcharr joignable, le catalogue est vide : la configuration se fait dans Administration › Serveur.

## Déploiement

Un push sur `main` déclenche `.github/workflows/image.yml` : tests, build du front, image `ghcr.io/<owner>/bingarr:latest` (amd64).
Côté serveur, recréer le conteneur avec pull de l'image.

## Feuille de route

1. Fait : catalogue, navigation façon Netflix, profils et comptes, administration, lecture des films (direct + remux), fiche technique.
2. À valider sur un vrai serveur : lecture MP4 / MKV, avance rapide, libération de la connexion (le fournisseur limite le nombre de flux simultanés).
3. Ensuite : transcodage HEVC → H.264 (Quick Sync / VAAPI) pour les navigateurs qui ne lisent pas le HEVC, épisodes des séries
   (`/api/vod/series/{id}/provider-info/`), reprise de lecture par profil, recommandations, client Android TV.
