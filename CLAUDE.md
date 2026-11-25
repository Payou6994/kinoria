# Kinoria — notes pour Claude Code

Interface de streaming auto-hébergée « façon Netflix » pour les films et séries d'un compte Xtream Codes.
Réponses, commentaires de code et documentation en français ; messages de commit en anglais.

## Architecture

- `cmd/kinoria` : point d'entrée (serveur HTTP + tâches de fond).
- `internal/app` : configuration serveur stockée en base (Dispatcharr, TMDb, synchro), clients recréés à chaud, boucles de synchro et de tendance.
- `internal/store` : SQLite (modernc, sans CGO). Migrations par ajout de colonnes dans `migrate()`. Comptes, sessions, profils, Ma liste, réglages.
- `internal/catalog` : synchronisation source → SQLite, nettoyage des titres, exclusion par genres.
- `internal/tmdb` : enrichissement (résumé, genres, logos, distribution, bandes-annonces, affiches) et tendance hebdomadaire (Top 10).
- `internal/source` : interface commune des sources (catalogue, versions, fiches, épisodes, flux) et types partagés.
  Conception : `docs/conception-sources.md` (Xtream générique à venir, Dispatcharr en adaptateur optionnel).
- `internal/dispatcharr` : adaptateur Dispatcharr de `source.Source` : client REST (JWT), proxy de lecture
  `/proxy/vod/{movie|episode}/{uuid}[?stream_id=]`, fiches `provider-info`, sessions réutilisées entre les sauts.
- `internal/play` : lecture directe (MP4, Range relayé) ou remux ffmpeg à la volée (MKV/TS → MP4 fragmenté, son AAC).
- `internal/api` : routes HTTP, authentification par cookie de session (bcrypt), administration (`/api/admin/*`).
- `web/` : React 18 + TypeScript + Vite, embarqué dans le binaire (`web/dist`). Style « Ciné-club » dans `src/theme.css` (fond prune, ambre, titres Plus Jakarta Sans, texte Inter).

## Règles

- Tout passe par la source configurée (Xtream ou Dispatcharr, `internal/source`). Les appels qui touchent le fournisseur
  (fiches `get_vod_info` / `provider-info`, épisodes, lecture) ne partent qu'à la demande d'un utilisateur et sont mis en cache.
  Les adresses de flux et identifiants de la source ne vont jamais au navigateur ni dans les journaux.
- Ne jamais renvoyer de secret (mots de passe Dispatcharr / Xtream, clé TMDb) à l'interface.
- Tester avant de committer : `gofmt -l .`, `go vet ./...`, `go test ./...`, `cd web && npx tsc --noEmit && npm run build`.

## Développement local

```sh
cd web && npm install && npm run build && cd ..
KINORIA_DB=./dev.db KINORIA_ADDR=127.0.0.1:8080 go run ./cmd/kinoria   # premier lancement : page de création de l'admin
cd web && npx vite                                                       # front à chaud sur :5173, /api relayé vers :8080
```

Sans Dispatcharr joignable, le catalogue est vide : la configuration se fait dans Administration › Serveur.

## Déploiement

Un push sur `main` déclenche `.github/workflows/image.yml` : tests, build du front, image `ghcr.io/<owner>/kinoria:latest` (amd64).
Côté serveur, recréer le conteneur avec pull de l'image.

## Feuille de route

La référence est l'onglet « Feuille de route » de l'étude dans Claude Docs :
https://claude.ai/artifact/AmN8ptwjdHsrTLkJ5MKf3B#064216fb-a904 (le lire avant de choisir quoi faire).
On suit les phases dans l'ordre, une à la fois ; une idée hors de la phase en cours va dans « Idées en attente ».

1. Base serveur (en cours) : tri des catégories, enrichissement TMDb à grande échelle, assistant de premier démarrage, nettoyage.
2. Films et séries : reprise de lecture, vu / pas vu, sous-titres, pages et filtres, profils enfants.
3. TV en direct : chaînes, lecture, guide des programmes, partage d'une connexion, arbitrage commun.
4. Multi-utilisateurs façon Plex : invitations, droits, activité en cours, historique, sauvegarde.
5. Clients : PWA, transcodage matériel, Android TV, API documentée.
6. Publication : identité, image multi-architecture, anglais, sécurité et licence.
