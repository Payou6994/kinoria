# Qualité réelle vérifiée avant la lecture — plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal :** sonder l'en-tête des versions de films et d'épisodes, en déduire la qualité réelle (fausse 4K, HDR absent, débit faible), et s'en servir pour le classement, le filtre Qualité et l'affichage.

**Architecture :** ffprobe lit l'en-tête via le relais existant (`play`). Le résultat passe par `mergeFileTech`, qui pose `Checked` et le débit mesuré dans `source.Tech`. `describe` (versions) et `catalog.StreamQuality` (filtre, badges) font confiance à la fiche seule quand `Checked` est posé. Le sondage tourne dans la boucle de l'apprentissage des génériques (même connexion libre, même `yield`) et, en secours, au lancement natif avec 3 s maximum.

**Tech Stack :** Go (net/http, SQLite via `database/sql`), ffprobe, React + TypeScript (web).

**Spec :** `docs/superpowers/specs/2026-12-18-real-quality-check-design.md`

## Global Constraints

- Une seule connexion chez le fournisseur : aucun sondage de fond pendant une lecture ; le sondage de fond passe par `withLearnLease` et cède à `learning.yield`.
- Sondage au lancement : 3 s maximum, puis lecture quand même ; pas de sondage au lancement pour le web.
- Seuils de débit faible (kb/s) : 2160p HEVC/AV1 8000, 2160p autres 12000 ; 1080p HEVC/AV1 2500, 1080p autres 4000. Pas de seuil sous 1080p.
- Fausse 4K = 2160p sous son seuil → rang de résolution 1080p (`res = 30`).
- Sans sondage, ou sans taille/durée : aucun verdict, comportement actuel.
- Le sondage de fond suit `creditsSettings` (marche/arrêt, plage horaire) ; pas de budget propre.
- Code et commentaires en anglais ; textes d'interface en français dans le code, anglais dans `web/src/i18n/en/`.
- Commits sans signature Claude. Maquette mise à jour avant l'interface.

## Review Focus

1. Lecture qui démarre pendant un sondage de fond : le sondage doit céder (test : `yield` annule le contexte du sondage, Task 7).
2. Dolby Vision profil 5 : pas de `color_transfer` PQ mais un enregistrement DOVI → c'est du DV, pas « HDR absent » (test Task 3).
3. HDR10+ annoncé, ffprobe ne voit que HDR10 : rester HDR10+, pas « HDR absent » (test Task 2, via `mergeFileTech` existant).
4. Liste d'épisodes rechargée chez le fournisseur : les sondages ne sont pas perdus (test Task 5).
5. Fournisseur qui ne donne pas la taille (`format.size` absent) : `Checked` posé, pas de débit mesuré, pas de verdict « débit faible » / « fausse 4K » (test Task 1 et 3).

---

### Task 1 : fiche « vérifiée » et verdicts (pur, sans E/S)

**Files :**
- Modify : `internal/source/source.go` (struct `Tech`)
- Create : `internal/catalog/verdict.go`, `internal/catalog/verdict_test.go`

**Interfaces :**
- Produces :
  - `source.Tech` gagne `Checked int64 \`json:"checked,omitempty"\`` (unix, date du sondage), `MeasuredBitrate int \`json:"measuredBitrate,omitempty"\`` (kb/s), `ClaimedHDR string \`json:"claimedHdr,omitempty"\`` (HDR annoncé par le fournisseur quand le fichier le contredit).
  - `catalog.LowBitrate(height int, codec string, kbps int) bool`
  - `catalog.Verdict` : `type Verdict struct { Fake4K, NoHDR, LowBitrate, Real4K, RealHDR bool }`
  - `catalog.Judge(tc source.Tech, named string) Verdict` — `named` : nom + catégorie en majuscules ; verdict vide si `tc.Checked == 0`.
  - `catalog.NamedHDR(named string) bool` (« HDR », « DOLBY VISION », « DV », « DOVI » dans le texte) — reprend les mots de `describe` et `StreamQuality`.

- [ ] **Step 1 : tests** dans `verdict_test.go`
  - `TestLowBitrate` (table) : `(2160,"hevc",7999)→true`, `(2160,"hevc",8000)→false`, `(2160,"h264",11999)→true`, `(2160,"av1",9000)→false`, `(1080,"hevc",2499)→true`, `(1080,"h264",3999)→true`, `(1080,"h264",4000)→false`, `(720,"h264",500)→false`, `(2160,"hevc",0)→false` (débit inconnu).
  - `TestJudgeUnchecked` : `Judge(Tech{Height:2160, MeasuredBitrate:3000}, " 4K ")` → `Verdict{}`.
  - `TestJudgeFake4K` : Checked, 3840×2160 hevc, 5000 kb/s → `Fake4K && LowBitrate && !Real4K`.
  - `TestJudgeReal4K` : Checked, 3840×2160 hevc, 20000 kb/s, HDR « HDR10 » → `Real4K && RealHDR`.
  - `TestJudgeNoHDR` : Checked, HDR "", `named=" FILM 4K HDR "` → `NoHDR`; même chose avec `ClaimedHDR:"Dolby Vision"` et `named=""` → `NoHDR`.
  - `TestJudgeNoSize` : Checked, 2160p, `MeasuredBitrate:0` → `!Fake4K && !LowBitrate && Real4K`.
- [ ] **Step 2 :** `go test ./internal/catalog/ -run 'LowBitrate|Judge'` → FAIL (non défini).
- [ ] **Step 3 :** implémenter dans `verdict.go`. 2160p = `Height >= 1800 || Width >= 3200` (comme `StreamQuality`) ; 1080p = `Height >= 1000 || Width >= 1800`. HEVC/AV1 : codec `hevc`, `h265`, `av1`.
- [ ] **Step 4 :** relancer → PASS ; `go test ./...` → PASS.
- [ ] **Step 5 :** commit « Quality verdicts from a checked technical sheet (#287) ».

### Task 2 : correction de la fiche avec date et débit mesuré

**Files :**
- Modify : `internal/api/filetech.go`, `internal/api/filetech_test.go`

**Interfaces :**
- Consumes : Task 1 (`Tech.Checked`, `MeasuredBitrate`, `ClaimedHDR`).
- Produces : `mergeFileTech(tc source.Tech, f play.FileInfo, container string, size int64, now time.Time) source.Tech` ; `s.fileChecked(t source.Ref, f play.FileInfo, size int64)` (= `fileSeen` avec taille ; `fileSeen` l'appelle avec 0).

- [ ] **Step 1 : tests** dans `filetech_test.go`
  - `TestMergeFileTechChecked` : `size = 4_500_000_000`, `f.Duration = 7200` → `Checked == now.Unix()`, `MeasuredBitrate == 5000`, `Bitrate` déclaré inchangé.
  - `TestMergeFileTechClaimedHDR` : `tc.HDR = "HDR10"`, `f.HDR = ""` → `HDR == ""`, `ClaimedHDR == "HDR10"`.
  - `TestMergeFileTechHDR10PlusKept` : `tc.HDR = "HDR10+"`, `f.HDR = "HDR10"` → `HDR == "HDR10+"`, `ClaimedHDR == ""`.
  - `TestMergeFileTechNoSize` : `size = 0` → `Checked` posé, `MeasuredBitrate == 0`.
  - Adapter les appels existants à la nouvelle signature.
- [ ] **Step 2 :** `go test ./internal/api/ -run MergeFileTech` → FAIL.
- [ ] **Step 3 :** implémenter. Débit mesuré = `size*8/duration/1000` si `size > 0 && duration > 0` (durée : celle du fichier, sinon la déclarée). Le `reflect.DeepEqual` de `fileSeen` doit ignorer un simple changement de `Checked` pour ne pas réécrire en boucle : comparer avec `Checked` remis à l'ancienne valeur, puis écrire si autre chose a changé **ou** si l'ancienne fiche n'était pas `Checked`.
- [ ] **Step 4 :** PASS ; `go test ./...` → PASS.
- [ ] **Step 5 :** commit « Technical sheet marked checked with its measured bitrate (#287) ».

### Task 3 : sondage d'un en-tête par ffprobe

**Files :**
- Create : `internal/play/qualityprobe.go`, `internal/play/qualityprobe_test.go`, `internal/play/testdata/probe_*.json`

**Interfaces :**
- Produces :
  - `func (p *Player) ProbeQuality(ctx context.Context, src source.Source, t source.Ref) (FileInfo, int64, error)` — via `p.relay.register` comme `ProbeFile` ; `ffprobe -v error -print_format json -show_format -show_streams` ; renvoie la description et la taille (0 si inconnue).
  - `func parseProbeJSON(b []byte) (FileInfo, int64, error)`

- [ ] **Step 1 : tests** avec trois fichiers `testdata` (sorties ffprobe réelles, réduites à l'utile) :
  - `probe_hdr10.json` (hevc 3840×2160, `color_transfer: smpte2084`, `format.size`, `format.duration`, une piste truehd 8 canaux) → `HDR == "HDR10"`, `Width == 3840`, taille lue, `Duration` arrondie, `Tracks` audio avec `Channels` « 7.1 ».
  - `probe_dv5.json` (hevc, pas de `color_transfer` PQ, `side_data_list` avec `"side_data_type": "DOVI configuration record"`, `dv_profile: 5`) → `HDR == "Dolby Vision"`, `DVProfile == 5`.
  - `probe_nosize.json` (h264 1920×1080, sans `format.size`) → taille 0, `HDR == ""`.
  - Couverture d'affiche (`disposition.attached_pic: 1`) ignorée comme vidéo.
- [ ] **Step 2 :** `go test ./internal/play/ -run ProbeJSON` → FAIL.
- [ ] **Step 3 :** implémenter avec `encoding/json`. HLG : `arib-std-b67`. Pistes : remplir `Track` comme `parseTracks` (kind, codec, profile, channels via `channel_layout`, lang, title).
- [ ] **Step 4 :** PASS.
- [ ] **Step 5 :** commit « Header probe of a version through the relay (#287) ».

### Task 4 : classement et filtre Qualité d'après la fiche vérifiée

**Files :**
- Modify : `internal/api/sources.go`, `internal/api/sources_test.go`, `internal/catalog/quality.go`, `internal/catalog/quality_test.go` (créer s'il manque), `internal/api/openapi.yaml`

**Interfaces :**
- Consumes : Task 1 (`catalog.Judge`, `catalog.LowBitrate`).
- Produces : `sourceView` gagne `Verdict []string \`json:"verdict,omitempty"\`` (valeurs `"4k-ok"`, `"hdr-ok"`, `"fake-4k"`, `"no-hdr"`, `"low-bitrate"`) et `MeasuredBitrate int \`json:"measuredBitrate,omitempty"\``.

- [ ] **Step 1 : tests**
  - `TestDescribeCheckedIgnoresName` : nom « FILM 4K HDR », fiche Checked 1920×1080 SDR → `Resolution == "1080p"`, `HDR == ""`, `Verdict` contient `"no-hdr"`.
  - `TestDescribeFake4K` : Checked 3840×2160 hevc 5000 kb/s → `Resolution == "4K"`, `res == 30`, `Verdict` contient `"fake-4k"` et `"low-bitrate"`.
  - `TestBetterRealOverFake4K` : vraie 1080p hevc 9000 kb/s Checked vs fausse 4K ci-dessus → la 1080p gagne.
  - `TestBetterMeasuredBitrate` : deux 1080p Checked, déclarés 10000/5000 mais mesurés 4000/8000 → la seconde gagne.
  - `TestDescribeUncheckedUnchanged` : fiche non vérifiée, nom « 4K HDR » → comportement actuel (4K, HDR).
  - `TestStreamQualityChecked` (catalog) : nom « 4K HDR », fiche Checked 1080p SDR → aucune qualité ; fiche Checked 2160p hevc 5000 kb/s → pas de `4k` ; nom « ATMOS » garde `atmos`.
- [ ] **Step 2 :** `go test ./internal/api/ ./internal/catalog/ -run 'Describe|Better|StreamQuality'` → FAIL.
- [ ] **Step 3 :** dans `describe` : si `tc.Checked != 0`, sauter les replis sur le nom pour la résolution et le HDR ; `v.Verdict` d'après `catalog.Judge` ; `Fake4K` → `v.res = 30` ; `NoHDR` → `v.hdr = 0`. `MeasuredBitrate` copié. Dans `better` (et `closeBitrate`/`same`) : comparer `MeasuredBitrate` quand les deux en ont un, sinon `Bitrate`. Dans `StreamQuality` : si la fiche est `Checked`, ignorer les mots 4K / HDR / DV du nom (Atmos reste), et ne pas compter 4K si `catalog.Judge(...).Fake4K`. Documenter les deux champs dans `openapi.yaml` (le test d'OpenAPI doit passer).
- [ ] **Step 4 :** PASS ; `go test ./...` → PASS.
- [ ] **Step 5 :** commit « Versions and quality filter follow the checked file (#287) ».

### Task 5 : sondages d'épisodes conservés, versions de série

**Files :**
- Create : `internal/store/episodechecks.go`, `internal/store/episodechecks_test.go`
- Modify : `internal/store/store.go` (schéma), `internal/api/series.go`, `internal/api/filetech.go`, `internal/api/episodes_test.go`

**Interfaces :**
- Produces :
  - Table `episode_checks (episode_uuid TEXT PRIMARY KEY, tech TEXT NOT NULL, checked_at INTEGER NOT NULL)`.
  - `func (s *Store) SetEpisodeCheck(ctx context.Context, uuid, tech string, at time.Time) error`
  - `func (s *Store) EpisodeChecks(ctx context.Context, uuids []string) (map[string]string, error)`
  - `func (s *Server) applyEpisodeChecks(ctx context.Context, eps []source.Episode) bool` (remplace `Tech` des épisodes sondés ; vrai si changé).

- [ ] **Step 1 : tests**
  - Store : `TestEpisodeChecksRoundTrip` (écriture, relecture, écrasement par une date plus récente).
  - API : `TestEpisodeCheckSurvivesRefetch` : un épisode sondé (via `episodeFileSeen` avec taille), puis liste refaite par un faux fournisseur sans fiche → l'épisode a toujours `Checked` et `MeasuredBitrate`.
  - API : `TestSeriesVersionUsesCheckedEpisode` : liste où le 1er épisode a une fiche non vérifiée « 4K » et le 3e une fiche Checked 1080p → `cachedEpisodeTech` renvoie celle du 3e.
- [ ] **Step 2 :** `go test ./internal/store/ ./internal/api/ -run 'EpisodeCheck|SeriesVersionUsesChecked'` → FAIL.
- [ ] **Step 3 :** implémenter. `episodeFileSeen` écrit aussi `SetEpisodeCheck` quand la fiche est `Checked`. `applyEpisodeChecks` est appelé dans `versionEpisodes` et `fetchEpisodes` juste après la réponse du fournisseur, avant l'enregistrement. `cachedEpisodeTech` préfère un épisode `Checked` (le plus récent `Checked`), sinon le premier décrit comme aujourd'hui. Après un sondage d'épisode, écrire la fiche de l'épisode comme fiche de la publication (`SetStreamTech(ctx, "series", key, …)`) puis `RefreshQuality` : le filtre Qualité des séries suit ainsi le fichier. Vérifier que `streams.kind` vaut bien `"series"` pour les séries.
- [ ] **Step 4 :** PASS ; `go test ./...` → PASS.
- [ ] **Step 5 :** commit « Episode checks kept across list refreshes (#287) ».

### Task 6 : sondage au lancement (lecteurs natifs)

**Files :**
- Create : `internal/api/qualitycheck.go`, `internal/api/qualitycheck_test.go`
- Modify : `internal/api/playback.go` (`plan`, branche `direct=1`), `internal/api/series.go` (gestionnaires qui appellent `episodePlan`, lignes ~394 et ~458)

**Interfaces :**
- Consumes : Task 2 (`fileChecked`), Task 3 (`ProbeQuality`).
- Produces :
  - `const launchCheckTimeout = 3 * time.Second`
  - `func (s *Server) checkAtLaunch(ctx context.Context, src source.Source, t source.Ref, checked bool)` — ne fait rien si `checked` ; sinon sonde avec `launchCheckTimeout`, enregistre via `fileChecked` en cas de succès, n'attend jamais plus que le délai.
  - Champ d'injection pour les tests : `s.probeQuality func(ctx context.Context, src source.Source, t source.Ref) (play.FileInfo, int64, error)` (par défaut `s.play.ProbeQuality`).

- [ ] **Step 1 : tests**
  - `TestCheckAtLaunchSaves` : sondeur factice qui répond tout de suite → la fiche du film est `Checked`.
  - `TestCheckAtLaunchTimeout` : sondeur factice bloqué jusqu'à annulation → `checkAtLaunch` rend la main en moins de 3,5 s, rien n'est enregistré.
  - `TestCheckAtLaunchSkipsChecked` : `checked = true` → sondeur jamais appelé.
  - `TestWebPlayDoesNotCheck` : lecture sans `direct=1` → sondeur jamais appelé.
- [ ] **Step 2 :** `go test ./internal/api/ -run CheckAtLaunch|WebPlayDoesNotCheck` → FAIL.
- [ ] **Step 3 :** appeler `checkAtLaunch` dans `plan` (branche `direct=1`, avec `ver.Tech.Checked != 0`) et dans les deux gestionnaires d'épisode quand `direct=1` (avec `ep.Tech != nil && ep.Tech.Checked != 0`). Le choix de version n'est pas refait.
- [ ] **Step 4 :** PASS ; `go test ./...` → PASS.
- [ ] **Step 5 :** commit « Unchecked version probed at native playback start (#287) ».

### Task 7 : sondage de fond

**Files :**
- Create : `internal/api/qualitylearn.go`, `internal/api/qualitylearn_test.go`, `internal/store/qualitycandidates.go`, `internal/store/qualitycandidates_test.go`
- Modify : `internal/api/credits_learn.go` (`learnLoop`)

**Interfaces :**
- Consumes : Tasks 2, 3, 5, 6 (`s.probeQuality`, `fileChecked`, `applyEpisodeChecks`), `withLearnLease`, `creditsSettings.allows`.
- Produces :
  - `type QualityCandidate struct { TitleID int64; Kind string; Episode int64 }`
  - `func (s *Store) QualityCandidates(ctx context.Context, recent, limit int) ([]QualityCandidate, error)` — films et séries avec ≥ 2 publications **ou** une publication dont nom/catégorie contient 4K, UHD, 2160, HDR, DOLBY VISION, DV, DOVI ; ordre : en cours (`progress`), Ma liste, `recent` derniers ajouts. Modèle : `CreditsCandidates`.
  - `func (s *Server) probeNext(ctx context.Context) bool` — un sondage (une version) par appel ; vrai si quelque chose a été sondé.
  - Constantes : `probeRecent = 50`, `probeBatch = 100`, `probeRetry = 24 * time.Hour` (échecs gardés en mémoire).

- [ ] **Step 1 : tests**
  - Store : `TestQualityCandidatesOrder` (en cours avant Ma liste avant nouveautés ; un film à une seule version sans mot de qualité est exclu).
  - API : `TestProbeNextMovie` : film à deux versions, faux sondeur → la première version non vérifiée devient `Checked`, l'appel suivant sonde la seconde, le troisième renvoie faux.
  - API : `TestProbeNextSeries` : série suivie → l'épisode en cours puis un épisode par saison et par publication.
  - API : `TestProbeNextYields` : sondeur factice bloquant, `s.learning.yield()` depuis une autre goroutine → le sondeur reçoit l'annulation, rien n'est enregistré.
  - API : `TestProbeNextRespectsSettings` : `creditsSettings` désactivé → faux, sondeur jamais appelé.
  - API : `TestProbeNextRetryAfterFailure` : échec → pas retenté avant `probeRetry`.
- [ ] **Step 2 :** `go test ./internal/store/ ./internal/api/ -run 'QualityCandidates|ProbeNext'` → FAIL.
- [ ] **Step 3 :** implémenter. Dans `learnLoop`, appeler `s.probeNext(ctx)` avant `s.learnNext(ctx)` : même goroutine, donc jamais deux usages de fond en même temps. Si `probeNext` a sondé, attendre 5 s comme après un apprentissage. Le sondage passe par `withLearnLease` (libellé du tableau de bord : « la vérification de la qualité de « %s » »).
- [ ] **Step 4 :** PASS ; `go test ./...` → PASS.
- [ ] **Step 5 :** commit « Versions checked in the background while the connection is free (#287) ».

### Task 8 : maquette

**Files :**
- Modify : `docs/maquette-avant-premiere.html` + artifact « Avant-première » (même contenu)

- [ ] **Step 1 :** dans la section « Fiche d'un titre » : sur une puce de version, badge « 4K vérifiée » ; sur une autre, mention discrète « 4K douteuse » ; panneau ⋯ : lignes « Débit » (annoncé), « Débit mesuré », « Vérifiée le 18/12/2026 ». Ajouter une version « HDR absent ». Mettre à jour la note sous la section.
- [ ] **Step 2 :** publier l'artifact (même slug) et vérifier qu'il s'affiche sans erreur dans le navigateur.
- [ ] **Step 3 :** commit « Mockup: checked quality on versions and technical sheet (#287) ».

### Task 9 : interface web

**Files :**
- Modify : `web/src/api.ts`, `web/src/components/Sources.tsx`, `web/src/components/TechInfo.tsx`, `web/src/i18n/en/*.ts` (fichier des fiches), styles associés

**Interfaces :**
- Consumes : Task 4 (`verdict`, `measuredBitrate` des versions), Task 1 (`checked`, `measuredBitrate`, `claimedHdr` de la fiche).

- [ ] **Step 1 :** `Source` gagne `verdict?: ("4k-ok"|"hdr-ok"|"fake-4k"|"no-hdr"|"low-bitrate")[]` et `measuredBitrate?: number` ; `Tech` gagne `checked?`, `measuredBitrate?`, `claimedHdr?`.
- [ ] **Step 2 :** puces : badge « 4K vérifiée » / « HDR vérifié » ; mentions « 4K douteuse », « HDR absent », « débit faible », conformes à la maquette. Infobulle : « Débit mesuré : … Mb/s ».
- [ ] **Step 3 :** panneau ⋯ : « Débit mesuré », « Vérifiée le {date} » ou « Non vérifiée », « HDR annoncé : {claimedHdr} (absent du fichier) » si présent.
- [ ] **Step 4 :** traductions anglaises ; `npm run build` (dans `web/`) → sans erreur ; `go test ./internal/api/ -run I18n` → PASS (textes traduits).
- [ ] **Step 5 :** commit « Checked quality shown on versions and technical sheet (#287) ».

### Task 10 : vérification locale

- [ ] **Step 1 :** `go test ./...`, `go vet ./...`, `npm run build` → tout passe.
- [ ] **Step 2 :** serveur d'essai local avec le faux fournisseur ; un film à deux versions : « 4K HDR » (fichier 1080p SDR) et 1080p honnête. Vérifier : après le sondage de fond, la 1080p est choisie par défaut, la puce de l'autre dit « 4K douteuse » / « HDR absent », le titre sort du filtre 4K ; une lecture lancée pendant un sondage le coupe (journal).
- [ ] **Step 3 :** captures de la fiche pour la PR.
