# Kinoria

Interface de streaming auto-hébergée, « façon Netflix », pour les films et séries d'un compte **Xtream Codes** :
bannière, rangées par genre, recherche, fiches TMDb, versions (4K / HD), langue audio, séries par saison, plusieurs
comptes et profils. Un seul binaire Go sert l'API et l'interface web ; ffmpeg convertit à la volée ce que le navigateur
ne lit pas.

Les identifiants du fournisseur restent sur le serveur : ils ne sont jamais envoyés aux navigateurs ni écrits dans les
journaux. Kinoria respecte le nombre de connexions simultanées du compte.

## Installation

Guides pas à pas : [Docker](docs/installation/docker.md), [Synology](docs/installation/synology.md),
[Unraid](docs/installation/unraid.md). En résumé :

### Ce qu'il faut

- Une machine qui fait tourner Docker (NAS, serveur, PC, Raspberry Pi 4 ou 5) en **amd64** ou **arm64** : l'image
  existe pour les deux, Docker prend celle de la machine.
- Un compte **Xtream Codes** : adresse du serveur, utilisateur, mot de passe (fournis par votre abonnement).
- Facultatif mais conseillé : une **clé TMDb** gratuite ([themoviedb.org](https://www.themoviedb.org/settings/api)) pour
  les résumés, affiches, logos, bandes-annonces et le Top 10.

### 1. Lancer le conteneur

Copiez `compose.example.yaml` (et, si besoin, `.env.example` en `.env`), puis :

```sh
docker compose -f compose.example.yaml up -d
```

- `PUID` / `PGID` : propriétaire des fichiers de données sur l'hôte (`id -u` / `id -g`).
- `KINORIA_DATA` : dossier de l'hôte où vit la base (`kinoria.db`). C'est le seul à sauvegarder.
- Le port publié est 8085 (le conteneur écoute sur 8080).

Aucune autre variable n'est nécessaire : tout se règle dans l'interface.

### 2. Premier démarrage

Ouvrez http://adresse-du-serveur:8085 :

1. **Compte administrateur** : identifiant et mot de passe (8 caractères minimum).
2. **Fournisseur** : adresse, utilisateur et mot de passe Xtream. Kinoria teste le compte avant de continuer.
3. **TMDb** : collez la clé, ou « Passer » (à ajouter plus tard dans Administration › Serveur).
4. **Catégories** : les catégories du fournisseur, groupées par langue ou pays. « Garder seulement » ne garde qu'un
   groupe (par exemple FR) ; décochez aussi ce qui ne vous intéresse pas (sports, adultes…).
5. **Synchronisation** : Kinoria lit le catalogue (une à deux minutes pour quelques dizaines de milliers de titres).
   Les fiches TMDb se complètent ensuite en arrière-plan, en commençant par ce qui s'affiche à l'accueil.

> **Sécurité** : tant qu'aucun administrateur n'existe, le premier qui ouvre Kinoria le crée (assistant ouvert à tous).
> Faites ce premier démarrage aussitôt le conteneur lancé, sur votre réseau, avant de l'exposer à l'extérieur.

**Plusieurs fournisseurs** : Administration › Serveur › « Sources » ajoute d'autres comptes Xtream ou des listes M3U
(chaînes, et films si la liste en contient ; chaînes HLS lues avec ffmpeg). L'ordre est la préférence : une œuvre
proposée par plusieurs sources se lit chez la première qui a une connexion libre, sinon la lecture bascule sur la
suivante.

Tout reste modifiable dans **Administration › Serveur** : compte, catégories, étiquettes de versions, lectures
simultanées, fréquence de synchronisation, langue TMDb. Les autres membres du foyer se créent dans
**Administration › Utilisateurs**.

### 3. Accès depuis l'extérieur (facultatif)

Placez Kinoria derrière votre proxy inverse habituel (Traefik, Caddy, Nginx Proxy Manager, Pangolin…) avec HTTPS,
vers le port 8085. Aucun réglage particulier : pas de WebSocket, les lectures passent par des requêtes HTTP classiques
(prévoir des délais de lecture longs, une lecture de film pouvant durer plusieurs heures).

### 4. Transcodage matériel (facultatif)

Les navigateurs qui ne lisent pas le HEVC reçoivent une version H.264 transcodée par le GPU Intel (VAAPI, machines
amd64 ; ailleurs la conversion reste logicielle). Pour l'activer, donnez au conteneur l'accès au GPU :

```yaml
    devices:
      - /dev/dri:/dev/dri
    group_add:
      - "video"   # ou le GID propriétaire de /dev/dri/renderD128 sur l'hôte
```

### 5. Sur la TV : application Kinoria TV (Fire TV, Android TV)

Une application Android affiche Kinoria en plein écran et se pilote à la télécommande : flèches pour se déplacer,
OK pour ouvrir, Retour pour revenir ; dans le lecteur, ←/→ reculent ou avancent de 10 s, ↓ donne accès aux boutons
(audio, sous-titres, épisode suivant). Lecture/pause et avance/retour rapides de la télécommande fonctionnent aussi.
Appuyer sur Accueil pendant un film enregistre la position et libère la connexion du fournisseur.

Installation sur Fire TV avec l'application **Downloader** (Appstore Amazon) :

1. Paramètres › Ma Fire TV › Options pour les développeurs › Applications de sources inconnues : autoriser Downloader.
2. Dans Downloader : `http://<adresse-du-serveur>:8085/kinoria-tv.apk`, puis Installer. Le serveur Kinoria sert
   lui-même l'application (sans connexion) ; l'adresse exacte est affichée dans Administration › Tableau de bord.
3. Au premier lancement, saisir l'adresse du serveur (par exemple `http://192.168.1.10:8085`) ; la touche Menu ≡
   (ou le menu du compte › « Changer de serveur ») permet de la changer plus tard.

Les mises à jour s'installent par-dessus de la même façon. Le code est dans `tv/`, construit par
`.github/workflows/tv.yml` ; chaque nouvelle version relance la construction de l'image Docker, qui l'embarque.

### 6. Sur téléphone et tablette

**Application web installable** (Android, iPhone, iPad, ordinateur) : ouvrez Kinoria dans le navigateur, puis
« Installer l'application » (Chrome, Edge) ou, sur iPhone et iPad, Partager › « Sur l'écran d'accueil ». Kinoria
s'ouvre alors en plein écran avec son icône ; sur téléphone, les rubriques passent en onglets en bas de l'écran.

**Application iOS** (iPhone, iPad) : le code est dans `ios/` (SwiftUI, vue web plein écran), construit par
`.github/workflows/ios.yml` sur un Mac de GitHub et publié dans la version GitHub « ios » (`kinoria-ios.ipa`). Sans
compte Apple Developer, l'application n'est pas signée : installez-la avec [Sideloadly](https://sideloadly.io) ou
AltStore et votre identifiant Apple (signature valable 7 jours, à renouveler). Au premier lancement, saisissez
l'adresse du serveur ; elle se change ensuite dans le menu du compte › « Changer de serveur ».

Safari et l'application iOS ne lisent pas les flux convertis envoyés d'un seul tenant : pour eux, Kinoria découpe les
conversions et la TV en direct en segments **HLS** (sans réencodage), servis le temps de la lecture. Ils gardent le son
d'origine quand l'appareil le lit (Dolby Digital, Dolby Digital Plus et Atmos) et reçoivent le reste du son multicanal
en Dolby Digital Plus 5.1 ; les autres navigateurs reçoivent de l'AAC 5.1 (ou stéréo pour un son d'origine stéréo).

### 7. API

L'API est décrite en OpenAPI 3.1 : `http://<serveur>:8085/api/openapi.yaml` (sans connexion). Chaque réponse porte
l'en-tête `Kinoria-API-Version`. Authentification par cookie de session (`POST /api/login`).

### Mise à jour

```sh
docker compose -f compose.example.yaml pull kinoria
docker compose -f compose.example.yaml up -d kinoria
```

Versions: `latest` follows the released versions (`1.0.0`, `1.1.0`…, see the GitHub releases and their notes);
`edge` follows the `main` branch between releases, for testing. Pin a version with `ghcr.io/payou6994/kinoria:1.0`.

Seul le conteneur Kinoria est recréé ; la base est migrée automatiquement au démarrage.

### Sauvegarde

Administration → Serveur → « Sauvegarde » : « Télécharger une sauvegarde » donne une copie complète du serveur, prise
sans l'arrêter (comptes, profils, Ma liste, reprises, favoris, historique, réglages ; elle contient les identifiants du
fournisseur et la clé TMDb : à garder en lieu sûr). Pour la restaurer, sur ce serveur ou une installation neuve (créez
d'abord un administrateur provisoire) : « Restaurer », puis reconnectez-vous avec un compte de la sauvegarde.

Sans passer par l'interface : arrêtez le conteneur et copiez le dossier `KINORIA_DATA` (fichiers `kinoria.db*`).

### Réglages techniques

Deux variables restent possibles, rarement utiles : `KINORIA_ADDR` (adresse d'écoute, `:8080` par défaut) et
`KINORIA_DB` (base SQLite, `/data/kinoria.db` par défaut).

## Développement

```sh
cd web && npm install && npm run build && cd ..
go run ./cmd/kinoria          # API + front sur :8080
cd web && npx vite            # front à chaud sur :5173, /api relayé vers :8080
```

Avant de committer : `gofmt -l .`, `go vet ./...`, `go test ./...`, `cd web && npx tsc --noEmit && npm run build`.

## Feuille de route

1. Base serveur : tri des catégories, enrichissement TMDb à grande échelle, assistant de premier démarrage.
2. Films et séries : reprise de lecture, vu / pas vu, sous-titres, pages et filtres.
3. TV en direct : chaînes, guide des programmes.
4. Multi-utilisateurs façon Plex : invitations, droits, activité en cours, historique, sauvegarde.
5. Clients : application installable (PWA), application iOS, transcodage matériel, Android TV, API documentée.
6. Publication : image multi-architecture (amd64, arm64) et guides d'installation, interface en anglais.

## Licence

Kinoria est un logiciel libre sous licence **GNU Affero General Public License v3.0** ([LICENSE](LICENSE)) : vous
pouvez l'utiliser, l'étudier, le modifier et le redistribuer ; une version modifiée proposée à d'autres, y compris
comme service en ligne, doit l'être avec son code source sous la même licence.

Composants tiers, chacun sous sa propre licence : ffmpeg (LGPL/GPL, dans l'image Docker), AndroidX Media3 (Apache
2.0) et son décodeur FFmpeg (Jellyfin, GPL-3.0), AetherEngine (LGPL-3.0, application iOS), React (MIT), polices Archivo et Source Serif 4
(SIL Open Font License), modules Go et npm listés dans `go.mod` et `web/package.json`.
