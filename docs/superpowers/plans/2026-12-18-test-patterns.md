# Mires de test dans les réglages — plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal :** une section « Tester mon installation » dans « Mon compte » qui lit des mires fournies avec Kinoria (5.1 E-AC3 / AC3 / TrueHD, HDR10, Dolby Vision 8.1, fréquences 23,976 / 25 / 50 / 60) sur le web, la TV et l'iPhone, sans connexion au fournisseur.

**Architecture :** les fichiers des mires sont intégrés au binaire (`internal/patterns`, `go:embed`) avec un catalogue. Une `source.Source` minimale les sert (plages HTTP) pour réutiliser les briques de `play` (direct, remux, conversion) dans des gestionnaires dédiés `/api/patterns/…`. Le lecteur web (`Player.tsx`) reçoit un mode « mire » (base d'URL différente, sans progression ni événements) ; TV et iPhone passent par le pont natif existant.

**Tech Stack :** Go (net/http, embed), ffmpeg/ffprobe (fabrication), PowerShell (script), React + TypeScript.

**Spec :** `docs/superpowers/specs/2026-12-18-test-patterns-design.md`

## Global Constraints

- Aucune connexion au fournisseur ni bail de connexion pour une mire ; elle peut tourner pendant qu'un autre regarde.
- Mires : 5.1 en **E-AC3**, **AC3**, **TrueHD** (≤ 20 s, voix française, nom du canal écrit à l'écran en français et en anglais) ; **HDR10** (4K HEVC 10 bits PQ, mastering 1000 nits, 10 s) ; **Dolby Vision profil 8.1** (MP4, 10 s) ; fluidité **23,976 / 25 / 50 / 60 i/s** (10 s chacune).
- Conteneurs : MKV pour TrueHD / AC3 / E-AC3 ; MP4 pour Dolby Vision.
- Poids total visé : 15 Mo (cible, pas limite stricte).
- Pas de progression, pas de « Reprendre », pas d'événements de générique pour une mire ; le serveur les refuse.
- Mires de fluidité non proposées sur l'iPhone (`iosApp`).
- Sur navigateur : avertissement en tête de section « Sur navigateur, l'image et le son peuvent être convertis : ce test est fiable sur la TV et l'iPhone. »
- Tout profil y a accès (enfants compris) ; aucun réglage d'administration.
- Contenu fabriqué par Kinoria uniquement (synthèse) ; aucun contenu tiers sous droits.
- Code et commentaires en anglais ; textes d'interface en français dans le code, anglais dans `web/src/i18n/en/`. Commits sans signature Claude. Maquette mise à jour avant l'interface.

## Review Focus

1. Lecture d'une mire pendant qu'un film est lu par un autre profil sur un compte à une connexion : la mire démarre, le film continue (test Task 3).
2. Requêtes à plage (`Range`) des lecteurs natifs, y compris au-delà de la fin et plages ouvertes : réponses 206/416 correctes (test Task 2).
3. Profil enfant : la section et les mires sont accessibles (test Task 3).
4. iPhone : pas de mires de fluidité (Task 5, vérifié en Task 6).
5. Navigateur sans HEVC matériel : la mire HDR affiche l'erreur habituelle, pas une page cassée (Task 5).

---

### Task 1 : maquette

**Files :** Modify `docs/maquette-avant-premiere.html` (+ artifact « Kinoria Avant-première », publié par le contrôleur).

- [ ] **Step 1 :** dans la section du compte (ou une nouvelle section « Tester mon installation » si le compte n'y figure pas), dessiner l'avertissement navigateur et trois groupes **Son / Image / Fluidité**, chaque mire en bouton carré du style existant avec : titre (« Son 5.1 · Dolby Digital Plus »), ligne technique (« E-AC3 5.1 · 640 kb/s »), phrase « Ce que vous devez voir/entendre ». Une note sous la section : lecture native sur TV et iPhone, pas de fluidité sur iPhone, pas de connexion au fournisseur.
- [ ] **Step 2 :** vérifier le rendu (analyse HTML) ; commit « Mockup: test patterns section (#288) ».

### Task 2 : fichiers des mires et paquet `patterns`

**Files :**
- Create : `internal/patterns/make.ps1`, `internal/patterns/files/*` (mires), `internal/patterns/patterns.go`, `internal/patterns/patterns_test.go`

**Interfaces :**
- Produces :
  - `type Pattern struct { ID, Group, Title, Detail, Look, Container string; Duration int; Width, Height int; HDR string; FrameRate string; Audio string; Channels int; NotOnPhone bool }` — `Group` ∈ `"sound"`, `"picture"`, `"motion"` ; `Title`, `Detail`, `Look` en français.
  - `func All() []Pattern` (ordre d'affichage) ; `func Get(id string) (Pattern, bool)`
  - `func Tech(p Pattern) source.Tech` (fiche pour la réponse `play`)
  - `type Source struct{}` implémentant `source.Source` : `Kind()` = `"patterns"`, `Stream(ref)` sert le fichier intégré `ref.ID` avec plages HTTP (`http.ServeContent` sur un `httptest.ResponseRecorder` ou équivalent produisant un `*http.Response` avec `StatusPartialContent`, `Content-Range`, `Content-Length`) ; les autres méthodes renvoient `errors.ErrUnsupported`.
  - IDs : `sound-eac3`, `sound-ac3`, `sound-truehd`, `picture-hdr10`, `picture-dv`, `motion-23976`, `motion-25`, `motion-50`, `motion-60`.

- [ ] **Step 1 : fabrication.** `make.ps1` produit chaque fichier à partir de rien :
  - son : six segments (voix française de synthèse locale Windows, `System.Speech`, une phrase par canal), chacun placé sur son seul canal 5.1 ; vidéo 1080p fixe indiquant le canal actif (« Avant gauche / Front left »…) ; encodages `eac3` 640 kb/s, `ac3` 640 kb/s, `truehd` (`-strict -2`) ; MKV ;
  - HDR10 : 3840×2160, `libx265` `main10`, `colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc`, `master-display` 1000 nits, `max-cll=1000,400` ; dégradé de luminance gradué et texte ;
  - Dolby Vision 8.1 : même image, RPU profil 8.1 (outillage RPU), MP4 avec la boîte DOVI ;
  - fluidité : 1920×1080 H.264, barre défilant à vitesse constante, fréquence écrite, aux quatre fréquences exactes (`24000/1001`, `25`, `50`, `60`).
  Le script vérifie chaque sortie avec ffprobe (codec, `color_transfer`, profil DV, `channel_layout` 5.1, `r_frame_rate`) et échoue sinon. **Si l'outillage RPU Dolby Vision n'est pas installé, s'arrêter et signaler NEEDS_CONTEXT** (ne rien télécharger soi-même).
- [ ] **Step 2 : tests** dans `patterns_test.go` :
  - `TestCatalogFilesExist` : chaque `Pattern` a son fichier intégré, non vide.
  - `TestCatalogTotalSize` : somme des fichiers ≤ 20 Mo (garde-fou ; cible 15).
  - `TestStreamRange` : `bytes=0-99` → 206, 100 octets, `Content-Range: bytes 0-99/<taille>` ; `bytes=100-` → 206 jusqu'à la fin ; plage au-delà de la fin → 416 ; sans plage → 200 complet.
  - `TestUnknownPattern` : `Stream` d'un ID inconnu → erreur à l'ouverture.
  - `TestMotionNotOnPhone` : les quatre mires de fluidité ont `NotOnPhone`.
- [ ] **Step 3 :** RED (`go test ./internal/patterns/`), implémenter, GREEN ; `go test ./...`.
- [ ] **Step 4 :** commit « Test patterns bundled with Kinoria (#288) ».

### Task 3 : API des mires

**Files :** Create `internal/api/patterns.go`, `internal/api/patterns_test.go` ; Modify `internal/api/api.go` (routes), `internal/api/openapi.yaml`.

**Interfaces :**
- Consumes : Task 2 (`patterns.All/Get/Tech/Source`).
- Produces :
  - `GET /api/patterns` → `[{id, group, title, detail, look, duration, resolution, hdr, frameRate, audio, notOnPhone}]`
  - `GET /api/patterns/{id}/play` → même forme que `playInfo` d'un film (`mode`, `container`, `duration`, `title` = `{id:0, name:<titre>}`, `tracks`, `resolution`, `hdr`, `frameRate`), mode choisi comme pour un film (direct / remux / conversion selon `?hevc=0`, `?ac3=0`, conteneur).
  - `GET /api/patterns/{id}/stream` → `direct=1` : `play.ServeDirect` ; sinon remux / conversion via `s.play` avec `patterns.Source{}` et `source.Ref{Kind: "pattern", ID: id, Container: …}`. **Aucun `tryLease`, aucune activité de visionnage, aucun `fileSeen` / correction de fiche.** Les jetons de lecture iOS (`play-token`) acceptent ces chemins.
- [ ] **Step 1 : tests**
  - `TestPatternsList` : 9 mires, groupes et `notOnPhone` corrects.
  - `TestPatternPlayInfo` : `sound-truehd` → `container` `mkv`, `hdr` vide ; `picture-dv` → `hdr` `Dolby Vision`.
  - `TestPatternStreamDirectRange` : `GET …/stream?direct=1` avec `Range: bytes=0-1023` → 206, 1024 octets.
  - `TestPatternIgnoresConnectionLimit` : une lecture de film tient l'unique connexion (bail acquis, limite 1) → la mire est servie (200/206), le bail du film reste tenu.
  - `TestPatternKidProfile` : profil enfant connecté → liste et lecture accessibles.
  - `TestPatternUnknown` : ID inconnu → 404.
  - `TestPatternPlayToken` : un jeton de lecture pour `/api/patterns/{id}/stream` est accepté.
- [ ] **Step 2 :** RED, implémenter, GREEN ; OpenAPI à jour (son test passe) ; `go test ./...`.
- [ ] **Step 3 :** commit « Test patterns served without the provider (#288) ».

### Task 4 : lecteur web en mode mire

**Files :** Modify `web/src/components/Player.tsx`, `web/src/App.tsx` (route `/mire/{id}`), `web/src/api.ts`.

**Interfaces :**
- Consumes : Task 3.
- Produces : `Player` accepte `pattern?: string` : base `/api/patterns/{id}` ; pas de `progressUrl`, `eventsUrl`, `startMs` (0), pas de reprise, pas de bouton « épisode suivant » ; appel natif `{url (…/stream?direct=1 + jeton iOS), title, subtitle: "Mire de test", quality, durationMs, lang, frameRate}` ; `api.patterns()` → liste typée `PatternInfo`.
- [ ] **Step 1 :** implémenter ; `npm run build` et `npm run i18n` passent.
- [ ] **Step 2 :** commit « Web and native players play test patterns (#288) ».

### Task 5 : section « Tester mon installation »

**Files :** Modify `web/src/components/Auth.tsx` (`AccountPage`), styles, `web/src/i18n/en/*`.

- [ ] **Step 1 :** section conforme à la maquette : avertissement navigateur (affiché seulement hors `nativePlayer()`), groupes Son / Image / Fluidité, boutons `data-nav-item` vers `/mire/{id}` ; mires `notOnPhone` masquées si `iosApp` ; textes traduits.
- [ ] **Step 2 :** `npm run build`, `npm run i18n` ; commit « Account page: test your setup (#288) ».

### Task 6 : vérification

- [ ] **Step 1 :** `go test ./...`, `go vet ./...`, `npm run build`, `npm run i18n`.
- [ ] **Step 2 :** serveur d'essai local (base neuve, faux fournisseur, aucune base réelle) : la section s'affiche, chaque mire se lance dans le navigateur ou affiche l'erreur habituelle ; capture d'écran.
- [ ] **Step 3 :** TV Fire OS (adb) et iPhone (serveur d'essai du PC), avec l'utilisateur : la TV passe en HDR / DV et à la bonne fréquence, l'ampli annonce Dolby Digital / Dolby Digital Plus / TrueHD, chaque canal sort au bon haut-parleur.
