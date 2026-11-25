# Kinoria

Interface de streaming auto-hébergée, « façon Netflix », pour les films et séries d'un compte **Xtream Codes** :
bannière, rangées par genre, recherche, fiches TMDb, versions (4K / HD), langue audio, séries par saison, plusieurs
comptes et profils. Un seul binaire Go sert l'API et l'interface web ; ffmpeg convertit à la volée ce que le navigateur
ne lit pas.

Les identifiants du fournisseur restent sur le serveur : ils ne sont jamais envoyés aux navigateurs ni écrits dans les
journaux. Kinoria respecte le nombre de connexions simultanées du compte.

## Démarrage

```sh
docker compose -f compose.example.yaml up -d
```

Interface : http://localhost:8085. Au premier lancement, créez le compte administrateur, puis tout se règle dans
Administration › Serveur : compte Xtream (avec un bouton de test), clé TMDb, catégories importées, fréquence de
synchronisation, lectures simultanées. Aucune variable d'environnement n'est nécessaire.

Deux réglages techniques restent possibles, rarement utiles : `KINORIA_ADDR` (adresse d'écoute, `:8080` par défaut) et
`KINORIA_DB` (base SQLite, `/data/kinoria.db` par défaut).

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
