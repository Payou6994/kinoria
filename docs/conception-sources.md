# Sources : Xtream générique et Dispatcharr

> Mise à jour : l'adaptateur Dispatcharr a été retiré (phase 1.4 de la feuille de route). Kinoria lit un compte Xtream
> directement ; ce document reste comme trace de la conception de l'interface `source.Source`.

Objectif : Kinoria devient utilisable par d'autres que son auteur. La source principale est un compte **Xtream Codes**
(fournisseur direct, ou n'importe quel serveur compatible). **Dispatcharr** reste un adaptateur optionnel, recommandé quand
la TV en direct partage le même abonnement (il compte les connexions des deux usages).

Conception établie le 25/11/2026 à partir du code actuel, de l'API de Dispatcharr et de projets existants :
Jellyfin.Xtream, Jellyfin-Xtream-Library (JXL), IPTVnator (IPN) et la synchro VOD de Dispatcharr (DSP).

## 1. Ce qui change, ce qui reste

- Reste tel quel : relais local (`internal/play/relay.go`) et requêtes Range, remux et transcodage ffmpeg, pistes audio,
  lecteur, séries côté interface, profils, Ma liste, TMDb.
- Change : la synchro du catalogue, la liste des épisodes, la fiche technique et l'ouverture des flux passent par une
  interface `source.Source` au lieu d'appeler `dispatcharr.Client` directement.
- Règle de `CLAUDE.md` : « tout passe par la source configurée ». Aucune adresse de flux ni aucun identifiant de la source
  n'est envoyé au navigateur ni écrit dans les journaux.

## 2. Interface `internal/source`

```go
type Source interface {
    Kind() string                                     // "xtream" | "dispatcharr"
    Account(ctx) (Account, error)                     // état du compte : expiration, connexions actives / max
    Movies(ctx, fn func([]Item) error) error          // catalogue complet, par lots
    Series(ctx, fn func([]Item) error) error
    MovieDetails(ctx, StreamRef) (Tech, error)        // appel au fournisseur : à la demande, mis en cache
    Episodes(ctx, seriesRef string) ([]Episode, error)// appel au fournisseur : à la demande, mis en cache
    Open(ctx, StreamRef, rangeHeader string) (*http.Response, error) // côté serveur uniquement
    Capabilities() Caps                               // SharedConnections (Dispatcharr), Versions…
}
```

- `Item` : clé du flux chez la source, nom brut, année, tmdb/imdb déclarés, catégorie, conteneur, date d'ajout, affiche,
  note, résumé, genres.
- `StreamRef` : tout ce qu'il faut pour rouvrir un flux (Xtream : `stream_id` + extension ; Dispatcharr : uuid + `stream_id`).
- Les deux adaptateurs : `source/xtream` (nouveau) et `source/dispatcharr` (le code actuel déplacé, sans changer son comportement).

## 3. Modèle de données

- `titles` garde un **id Kinoria stable**. Ma liste, la progression et les préférences ne référencent que cet id, jamais un
  `stream_id` ni un uuid Dispatcharr (ceux-ci peuvent changer d'une synchro à l'autre, cf. DSP #961/#973).
- Nouvelle table `streams` : une ligne par (source, clé du flux) → `title_id`, catégorie, conteneur, étiquettes, fiche
  technique en cache, `last_seen`. Les « versions » d'un film sont ses lignes `streams`.
- Clé d'identité d'un titre (DSP, IPN) : `tmdb_id` déclaré par la source, sinon `imdb_id`, sinon nom normalisé + année,
  toujours dans la même langue. **Pas de regroupement sur un tmdb deviné** par une recherche TMDb (un film et son remake
  peuvent tomber sur le même id ; un mauvais regroupement ne se défait pas, JXL).
- Changement de source : le catalogue est reconstruit, puis Ma liste et la progression sont rattachées aux nouveaux titres
  par tmdb/imdb.

## 4. Synchro (Xtream)

- Un seul `get_vod_streams` sans `category_id` (puis `get_series`), traité par lots ; `last_seen = début de la synchro`,
  puis suppression des flux non revus (DSP).
- Garde-fous : abandon si la liste des catégories est vide ; pas de suppression si plus d'environ 20 % du catalogue
  disparaîtrait (DSP, JXL).
- Pas d'appel par titre pendant la synchro. `get_vod_info` (fiche technique) et `get_series_info` (épisodes) seulement à
  l'ouverture d'un titre ou au lancement de la lecture, puis en cache ; une série n'est relue que si `last_modified` a changé
  (JXL).
- Réponses JSON tolérantes : nombres en texte, objet au lieu de liste, « 0 » ou « » pour « pas de tmdb », champ `added`
  en timestamp ou en date (JX, JXL).
- Une passerelle de requêtes par hôte : délai minimal entre appels, pause et reprise progressive sur HTTP 429 (60 s max),
  User-Agent configurable (JXL). Les panneaux Xtream bannissent les IP trop pressées.

## 5. Noms, langues et versions

- Nettoyage des noms : préfixes fournisseur y compris les barres Unicode `│┃｜` ; les morceaux retirés sont gardés comme
  étiquettes ; si le reste n'est plus un vrai titre (« 65 », « AKA », « IF »), on garde le nom entier (JX, IPN).
- Langue et version déduites de **règles éditables** `motif=ÉTIQUETTE` sur le nom de catégorie (« 4K », « VOSTFR »,
  « MULTI »…), réglées en administration (JXL, DSP).
- Qualité : la fiche technique d'abord (largeur en pixels, pas la hauteur : les films au format large ont une hauteur
  réduite), les catégories et noms seulement en indice ; une qualité devinée d'après le nom ne sert jamais à classer (IPN).
  Pistes « vidéo » qui ne sont que la jaquette (png, mjpeg) ignorées (déjà fait).
- Version par défaut : la meilleure en HD sans Dolby Vision ; la 4K reste au choix (déjà fait pour Dispatcharr).

## 6. Connexions simultanées

- Écran d'administration : connexions actives / maximum et date d'expiration (`user_info` de Xtream).
- Kinoria compte ses propres lectures (un relais = une connexion ; les requêtes Range d'un même relais ne comptent pas
  comme de nouvelles connexions, piège connu de DSP). Réglage « flux simultanés maximum » (par défaut : le maximum du compte).
  Au-delà, la lecture est refusée avec un message clair.
- Avec l'adaptateur Dispatcharr, le comptage reste celui de Dispatcharr (TV + films).

## 7. Administration

- Choix de la source (Xtream ou Dispatcharr), adresse, identifiants (enregistrés, jamais renvoyés), bouton « Tester ».
- Choix des catégories / langues à importer (JX, DSP, JXL) ; l'exclusion par genres actuelle reste.
- Règles d'étiquettes de version.

## 8. Étapes

1. Interface `source` et déplacement du code Dispatcharr derrière elle, sans changement de comportement. Tests existants verts.
2. Client Xtream : `player_api.php`, JSON tolérant, passerelle de requêtes, tests sur réponses enregistrées.
3. Table `streams`, synchro Xtream (films puis séries), regroupement, garde-fous, nettoyage des noms.
4. Fiche technique (`get_vod_info`), épisodes (`get_series_info`), lecture via le relais avec choix de version.
5. Administration : source, test, catégories, règles d'étiquettes, état du compte, limite de connexions.
6. Validation : Dispatcharr inchangé chez l'auteur ; Xtream testé sur une copie de base, d'abord via l'API Xtream de
   Dispatcharr (comptage des connexions préservé), puis, avec accord, directement chez le fournisseur TV coupée.

## Sources

- Jellyfin.Xtream : https://github.com/Kevinjil/Jellyfin.Xtream
- Jellyfin-Xtream-Library : https://github.com/firestaerter3/Jellyfin-Xtream-Library
- IPTVnator : https://github.com/4gray/iptvnator
- Dispatcharr : https://github.com/Dispatcharr/Dispatcharr (apps/vod/tasks.py, apps/output/views.py, apps/proxy/vod_proxy)
