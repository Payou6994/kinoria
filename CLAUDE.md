# Bingarr — notes pour Claude Code

Interface de streaming auto-hébergée « façon Netflix » pour un catalogue IPTV exposé par Dispatcharr.
Réponses, commentaires de code et documentation en français ; messages de commit en anglais.

## Architecture

- `cmd/bingarr` : point d'entrée (serveur HTTP + tâches de fond).
- `internal/app` : configuration serveur stockée en base (Dispatcharr, TMDb, synchro), clients recréés à chaud, boucles de synchro et de tendance.
- `internal/store` : SQLite (modernc, sans CGO). Migrations par ajout de colonnes dans `migrate()`. Comptes, sessions, profils, Ma liste, réglages.
- `internal/catalog` : synchronisation source → SQLite, nettoyage des titres, exclusion par genres.
- `internal/tmdb` : enrichissement (résumé, genres, logos, distribution, bandes-annonces, affiches) et tendance hebdomadaire (Top 10).
- `internal/source` : interface commune des sources IPTV (catalogue, versions, fiches, épisodes, flux) et types partagés.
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
BINGARR_DB=./dev.db BINGARR_ADDR=127.0.0.1:8080 go run ./cmd/bingarr   # premier lancement : page de création de l'admin
cd web && npx vite                                                       # front à chaud sur :5173, /api relayé vers :8080
```

Sans Dispatcharr joignable, le catalogue est vide : la configuration se fait dans Administration › Serveur.

## Déploiement

Un push sur `main` déclenche `.github/workflows/image.yml` : tests, build du front, image `ghcr.io/<owner>/bingarr:latest` (amd64).
Côté serveur, recréer le conteneur avec pull de l'image.

## Feuille de route

1. Fait : catalogue, navigation façon Netflix, profils et comptes, administration, fiche technique, lecture des films
   (direct + remux via le relais local `internal/play/relay.go`, avance rapide par requêtes Range ; validé sur le NAS pour le MKV).
2. Code prêt, mise en service plus tard : transcodage HEVC → H.264 par VAAPI (`internal/play/hw.go`, mode `transcode`,
   déclenché par `?hevc=0` quand le navigateur ne lit pas le HEVC). Reste : monter `/dev/dri` + `group_add` dans le compose,
   vérifier les performances du J3455 et le tone mapping HDR, tester avec un navigateur sans HEVC (`/lecture/{id}?transcode=1`).
3. Ensuite : épisodes des séries (`/api/vod/series/{id}/provider-info/`), reprise de lecture par profil, recommandations,
   client Android TV. Non testé : lecture directe d'un MP4, saut pendant que la TV tourne.
