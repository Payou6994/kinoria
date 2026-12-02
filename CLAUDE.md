# Kinoria — notes pour Claude Code

Interface de streaming auto-hébergée « façon Netflix » pour les films et séries d'un compte Xtream Codes.

**But global : un serveur multimédia IPTV de haute fidélité, image et son.** 4K, HDR10, HLG, Dolby Vision ; son
d'origine sans perte (TrueHD, DTS-HD MA, Atmos) ; et une interface à la hauteur, soignée et cohérente avec le style
« Avant-première » sur chaque support (web, TV, iPhone, lecteurs natifs compris). Chaque choix (catalogue, serveur, clients, interface) se juge
d'abord là-dessus : préférer recopier que réencoder ; les applications natives (Kinoria TV, iOS) lisent le fichier
d'origine, la conversion est réservée au navigateur.

Réponses, commentaires de code et documentation en français ; messages de commit en anglais.

## Architecture

- `cmd/kinoria` : point d'entrée (serveur HTTP + tâches de fond).
- `internal/app` : configuration serveur stockée en base (compte Xtream, TMDb, catégories, synchro), clients recréés à chaud, boucles de synchro, d'enrichissement et de tendance.
- `internal/store` : SQLite (modernc, sans CGO). Migrations par ajout de colonnes dans `migrate()`. Comptes, sessions, profils, Ma liste, réglages.
- `internal/catalog` : synchronisation source → SQLite, regroupement des publications d'un même titre, nettoyage des noms, exclusion par catégories et genres.
- `internal/tmdb` : enrichissement (résumé, genres, logos, distribution, bandes-annonces, affiches) et tendance hebdomadaire (Top 10).
- `internal/source` : interface commune des sources (catalogue, fiches, épisodes, flux) et types partagés.
  Conception : `docs/conception-sources.md`.
- Plusieurs sources (`internal/app/sources.go`, `router.go`) : la n° 1 est le compte des réglages, les suivantes
  (Xtream ou liste M3U, `internal/m3u`) sont dans `sources_extra`. Les clés de flux portent leur source
  (`store.EncodeKey` : (n° − 1) × 2⁴⁰ + identifiant ; inchangées pour la n° 1) ; l'aiguilleur `router` envoie chaque
  demande à la bonne source ; connexions comptées par source ; lecture qui bascule sur une autre source si la
  sienne est occupée (`api/failover.go`).
- `internal/xtream` : client `player_api.php` (JSON tolérant, identifiants masqués dans les erreurs) et adaptateur
  `source.Source` ; les flux suivent la redirection vers le serveur de diffusion, réutilisée entre les sauts.
- `internal/play` : lecture directe (MP4, Range relayé) ou remux ffmpeg à la volée (MKV/TS → MP4 fragmenté, son AAC).
- `internal/api` : routes HTTP, authentification par cookie de session (bcrypt), administration (`/api/admin/*`).
- `tv/` : application Android (Kotlin, une activité WebView plein écran) : interface TV sur Fire TV / Android TV,
  interface tactile sur téléphone et tablette (`isTelevision()`, identifiant « KinoriaAndroid », pont « KinoriaApp »). Touches de la
  télécommande traduites pour l'interface (lecture/pause = k, avance = l, retour = j ; Retour passe d'abord par
  `window.kinoriaBack`), évènements `kinoria-hide` / `kinoria-show` à la mise en arrière-plan. APK signé construit par
  `.github/workflows/tv.yml` (secrets KINORIA_TV_KEYSTORE / KINORIA_TV_PASSWORD), publié dans la version GitHub « tv ».
  Navigation à la télécommande côté web : `web/src/nav.ts` (rangées `data-nav-row` / `data-nav-item`, sinon repli géométrique).
- `ios/` : application Kinoria pour iPhone et iPad (SwiftUI, une vue web plein écran, identifiant « KinoriaiOS »),
  projet généré par XcodeGen (`ios/project.yml`), IPA non signée construite par `.github/workflows/ios.yml` (macOS)
  et publiée dans la version GitHub « ios ».
- Lecture HLS (`internal/api/hls.go`, `internal/play/hls.go`, `web/src/hls.ts`) : Safari et l'application iOS
  reçoivent les conversions et la TV en direct en segments HLS (?hls=1 ouvre une session qui rejoue la lecture
  habituelle et la découpe sans réencodage ; DELETE /api/hls/{sid} la ferme).
- API documentée : `internal/api/openapi.yaml` (servie à /api/openapi.yaml) ; `TestOpenAPICoversRoutes` exige une
  entrée par route déclarée dans `api.go`.
- `web/` : React 18 + TypeScript + Vite, embarqué dans le binaire (`web/dist`). Style « Avant-première » dans `src/theme.css` (noir neutre, ivoire, vermillon en aplats seulement, Archivo, résumés en Source Serif 4, angles vifs, focus blanc « projecteur ») ; mêmes couleurs dans `tv/` et `ios/`.

## Règles

- Tout passe par la source configurée (`internal/source`). Les appels qui touchent le fournisseur
  (fiches `get_vod_info`, épisodes, lecture) ne partent qu'à la demande d'un utilisateur et sont mis en cache.
  Les adresses de flux et identifiants de la source ne vont jamais au navigateur ni dans les journaux.
- Ne jamais renvoyer de secret (mot de passe Xtream, clé TMDb) à l'interface.
- Aucune configuration par variable d'environnement (hors `KINORIA_ADDR` et `KINORIA_DB`) : tout se règle dans l'interface.
- Interface en français et en anglais (langue choisie par profil) : tout texte affiché passe par `t("texte français")`
  (`web/src/i18n.ts`), sa traduction dans `web/src/i18n/en/` ; messages du serveur traduits par
  `internal/api/messages_en.go` (en-tête Accept-Language). `npm run i18n` refuse un texte en dur ou non traduit.
- Tester avant de committer : `gofmt -l .`, `go vet ./...`, `go test ./...`, `cd web && npx tsc --noEmit && npm run i18n && npm run build`.

## Interface

- La maquette du style « Avant-première » est la référence de tout choix visuel (web, TV, iOS) :
  `docs/maquette-avant-premiere.html`, publiée sur https://claude.ai/artifact/JEbBmrVcus3SUVwmxu9SoT.
- Un élément absent de la maquette (écran, icône, couleur, état) y est d'abord ajouté, la maquette republiée et la
  copie de `docs/` mise à jour, puis seulement codé.
- Icônes : `scripts/make_icons.py` (PNG du web et d'iOS) ; vecteurs TV dans `tv/app/src/main/res/drawable`.

## Pull requests

- Toute modification passe par une branche (`type/sujet`, ex. `fix/recherche-tv`) et une pull request vers `main` ;
  jamais de push direct sur `main` (le dépôt est privé : GitHub ne peut pas l'imposer, c'est une règle de travail).
- Titre de PR et commits en anglais, corps de PR en français (modèle `.github/pull_request_template.md`), `Fixes #n`.
- Vérifications automatiques sur chaque PR : `image` (tests Go et front seulement), `securite` (govulncheck, gosec,
  npm audit, gitleaks) et `tv` si `tv/` change. L'image (amd64 + arm64) et Trivy ne tournent qu'après la fusion sur
  `main` (et Trivy chaque lundi) ; l'application iOS (Mac, minutes comptées dix fois) seulement à la demande. Minutes
  GitHub Actions limitées (dépôt privé gratuit) : tout vérifier en local et sur l'instance d'essai, pousser peu.
- La fusion (squash) se fait seulement sur accord explicite de l'utilisateur, vérifications vertes ; la fusion sur
  `main` construit et publie l'image à déployer.
- Dependabot ouvre chaque lundi des PR de mise à jour (Go, npm, Gradle, Docker, actions GitHub).

## Développement local

```sh
cd web && npm install && npm run build && cd ..
KINORIA_DB=./dev.db KINORIA_ADDR=127.0.0.1:8080 go run ./cmd/kinoria   # premier lancement : admin puis assistant
cd web && npx vite                                                       # front à chaud sur :5173, /api relayé vers :8080
```

Tester l'interface TV sur le PC : instance de test `kinoria-vierge` (:8081) + front à chaud `kinoria-web` (:5173, Vite,
`KINORIA_API` = serveur visé), fenêtre 960 × 540 et `?tv=1` (mode TV retenu dans le navigateur, `?tv=0` pour le
couper) ; flèches du clavier = télécommande. La vraie TV (adb) ne sert qu'aux décodeurs et au lecteur natif.

Sans compte Xtream configuré, l'administrateur arrive sur l'assistant de premier démarrage (fournisseur, TMDb, catégories).

## Versioning and deployment

- Semantic versions `MAJOR.MINOR.PATCH`, first public release 1.0.0. A release is a `vX.Y.Z` tag on `main`, created
  only when the user asks to publish a version.
- `image.yml`: a merge on `main` publishes `ghcr.io/<owner>/kinoria:edge` (and `sha-…`); a `vX.Y.Z` tag publishes
  `X.Y.Z`, `X.Y` and `latest` (amd64 + arm64). The NAS uses `latest`: it only changes with a release.
- `release.yml`: the tag creates the GitHub release, notes generated in English from merged pull request titles
  (`.github/release.yml`), with the current Kinoria TV / Android APK attached.
- Version shown in About: `1.0.0` for a release, `edge-<commit>` for main, `dev` locally (`api.Version`,
  `api.Commit`). APK and iOS app: last release tag plus build number (`1.0.0-57`).
- Server side: recreate the container with an image pull.

## Feuille de route

La référence est l'onglet « Feuille de route » de l'étude dans Claude Docs :
https://claude.ai/artifact/AmN8ptwjdHsrTLkJ5MKf3B#064216fb-a904 (le lire avant de choisir quoi faire).
On suit les phases dans l'ordre, une à la fois ; une idée hors de la phase en cours va dans « Idées en attente ».
Le détail se suit dans les tickets GitHub (Payou6994/kinoria) : un jalon par phase, un ticket par étape, étiquette
`idée` pour les idées en attente, étiquettes de zone (`serveur`, `interface`, `lecture`, `catalogue`, `admin`, `tv`).
Tout ce qui est reporté devient un ticket ; les commits qui en traitent un le citent (`Fixes #n`).

1. Base serveur : tri des catégories, enrichissement TMDb à grande échelle, assistant de premier démarrage, nettoyage.
2. Films et séries : reprise de lecture, vu / pas vu, sous-titres, pages et filtres.
3. TV en direct : chaînes, lecture, guide des programmes, partage d'une connexion, arbitrage commun.
4. Multi-utilisateurs façon Plex : invitations, droits, activité en cours, historique, sauvegarde.
5. Clients : PWA, transcodage matériel, Android TV, API documentée.
6. Publication : identité, image multi-architecture, anglais, sécurité et licence.
