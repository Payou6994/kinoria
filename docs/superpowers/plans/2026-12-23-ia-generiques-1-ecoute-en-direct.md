# IA des génériques, étape 1 : écoute en direct — plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal :** pendant la lecture d'un épisode, Kinoria calcule un vecteur de mesures de son par seconde, le garde en base au fil de l'eau (y compris quand la lecture reprend au milieu d'un MKV), et la page Administration › Génériques montre de quoi décider la suite (épisodes à chapitres nommés, part des MKV).

**Architecture :** l'écoute existante (`internal/play/tap.go`) reste le point d'entrée : elle décode déjà le son relayé avec ffmpeg en 8 kHz mono. Un `measurer` reçoit les mêmes échantillons que le `fingerprinter` et rend un vecteur de 51 octets par seconde, remis par lots à un nouveau rappel `OnMeasures`. Le tap apprend à suivre un second tronçon d'octets (reprise) en rejouant l'en-tête MKV devant ffmpeg. L'API enregistre les lots dans une nouvelle table `episode_measures`. Aucun modèle ni aucun repère nouveau dans cette étape : rien ne change pour le spectateur.

**Tech Stack :** Go 1.27 (bibliothèque standard), ffmpeg (déjà dans l'image), SQLite, React + TypeScript pour la page d'administration.

**Spec :** `docs/superpowers/specs/2026-12-23-ia-generiques-design.md` (sections 1 et 9, étape 1 de l'ordre de travail). Les étapes 2 à 6 auront chacune leur plan, écrit après les chiffres de celle-ci.

## Global Constraints

- L'écoute ne retient jamais la lecture : si ffmpeg ne suit pas, le tap lâche (comportement actuel de `feed`, à conserver).
- Aucune connexion au fournisseur ouverte par la détection : seuls les octets déjà relayés sont lus.
- Go pur, aucune dépendance ajoutée à `go.mod`.
- Mesures identiques partout : le calcul est dans `internal/play`, déterministe, versionné par `MeasureSchema`.
- Reprise au milieu : MKV seulement. Un autre conteneur n'est écouté que depuis son premier octet.
- Le chemin actuel reste intact : `OnAudio`, `EpisodeAudio`, empreintes, chapitres et `episodeHeard` ne changent pas de comportement.
- Rien ne sort de l'instance.
- Code et commentaires en anglais ; textes d'interface en français dans le code, anglais dans `web/src/i18n/en/`. Commits sans signature Claude. Branche + PR, jamais de push sur `main`.

## Review Focus

1. **Lecture qui saute sans cesse** (avance rapide, chapitres) : le tap ne doit ni lancer un ffmpeg par saut ni garder des tampons qui grossissent. Test : tâche 3, `TestTapIgnoresShortExcursions`.
2. **Épisode relu** : les mesures d'une seconde déjà connue sont remplacées, celles des autres secondes sont gardées. Test : tâche 2, `TestSaveMeasuresMerges`.
3. **MP4 repris au milieu** : rien n'est enregistré, rien ne plante, la lecture n'est pas touchée. Test : tâche 3, `TestTapSkipsResumeOutsideMatroska`.
4. **Passage sans son ou piste muette** : un vecteur est quand même rendu chaque seconde, avec la part de silence à 255, sans division par zéro. Test : tâche 1, `TestMeasurerSilence`.
5. **En-tête MKV très gros** (polices jointes) : au-delà de `tapHeaderMax` l'en-tête n'est pas gardé et la reprise n'est pas suivie. Test : tâche 3, `TestTapDropsOversizedHeader`.

---

## Structure des fichiers

| Fichier | Rôle |
|---|---|
| `internal/play/measures.go` (créé) | `measurer` : échantillons 8 kHz → un vecteur de 51 octets par seconde. |
| `internal/play/measures_test.go` (créé) | Tests du calcul. |
| `internal/play/tap.go` (modifié) | Tronçons d'octets, en-tête MKV rejoué, position de départ, rappel `OnMeasures`. |
| `internal/play/tap_test.go` (modifié) | Tests de reprise et des cas limites. |
| `internal/store/measures.go` (créé) | Table `episode_measures`, `SaveMeasures`, `Measures`, `CreditsCensus`. |
| `internal/store/measures_test.go` (créé) | Tests de la table. |
| `internal/store/store.go` (modifié) | Étape de migration ajoutée en fin de `steps`. |
| `internal/api/measures.go` (créé) | `measuresHeard` : reçoit les lots et les enregistre. |
| `internal/api/api.go`, `internal/api/credits_admin.go` (modifiés) | Branchement de `OnMeasures`, recensement dans `GET /api/admin/credits`. |
| page Administration › Génériques dans `web/src` (modifiée) | Bloc « Recensement ». |

---

### Task 1: Mesures de son par seconde

**Files:**
- Create: `internal/play/measures.go`
- Test: `internal/play/measures_test.go`

**Interfaces:**
- Consumes: `fft(re, im []float64)`, `tapRate` (8000), `fpWindow` (1024), `fpStep` (512) de `internal/play/fingerprint.go`.
- Produces:
  - `const MeasureSchema = 1`, `const MeasureSize = 51`, `const measureBands = 24`
  - `func newMeasurer(start float64, emit func(second int, v []byte)) *measurer` ; `start` est la position en secondes du premier échantillon dans l'épisode.
  - `func (m *measurer) push(s []float64)` ; appelle `emit` une fois par seconde entière complète, avec un `v` de `MeasureSize` octets que l'appelé peut garder.

Contenu d'un vecteur, fixé ici (schéma 1) :

| Octets | Mesure | Échelle sur 0-255 |
|---|---|---|
| 0-23 | moyenne sur la seconde du log de l'énergie de chaque bande | -100 dB → 0, 0 dB → 255 (référence : pleine échelle 16 bits) |
| 24-47 | écart-type sur la seconde du log de l'énergie de chaque bande | 0 dB → 0, 25,5 dB → 255 |
| 48 | niveau efficace de la seconde | -100 dB → 0, 0 dB → 255 |
| 49 | flux spectral moyen (somme des hausses d'énergie en dB entre deux trames, divisée par 24) | 0 dB → 0, 25,5 dB → 255 |
| 50 | part des trames sous -50 dB | 0 → 0, toutes → 255 |

Bandes : 24 bandes à espacement logarithmique entre 100 et 3800 Hz. Trames : fenêtre de Hann de 1024 échantillons, pas de 512, comme le `fingerprinter`. Une trame appartient à la seconde où tombe son premier échantillon. La première seconde d'un tronçon qui ne commence pas sur une seconde entière n'est pas rendue (elle est incomplète).

- [ ] **Step 1: Écrire les tests qui échouent**

```go
// 3 s of a 440 Hz sine at half scale, starting at second 0.
func TestMeasurerEmitsOneVectorPerSecond(t *testing.T) {
	var secs []int
	var vecs [][]byte
	m := newMeasurer(0, func(s int, v []byte) { secs = append(secs, s); vecs = append(vecs, v) })
	m.push(sine(440, 0.5, 3*tapRate+fpWindow))
	if !slices.Equal(secs, []int{0, 1, 2}) {
		t.Fatalf("seconds %v", secs)
	}
	for _, v := range vecs {
		if len(v) != MeasureSize {
			t.Fatalf("size %d", len(v))
		}
	}
	// The band holding 440 Hz is the loudest, and a steady tone has almost no deviation or flux.
	loud := slices.Index(vecs[1][:measureBands], slices.Max(vecs[1][:measureBands]))
	if want := measureBandOf(440); loud != want {
		t.Fatalf("loudest band %d, want %d", loud, want)
	}
	if vecs[1][measureBands+loud] > 10 || vecs[1][49] > 10 || vecs[1][50] != 0 {
		t.Fatalf("steady tone: deviation %d flux %d silence %d", vecs[1][measureBands+loud], vecs[1][49], vecs[1][50])
	}
}

func TestMeasurerSilence(t *testing.T) {
	var last []byte
	m := newMeasurer(0, func(_ int, v []byte) { last = v })
	m.push(make([]float64, 2*tapRate+fpWindow))
	if last == nil || last[48] != 0 || last[50] != 255 {
		t.Fatalf("silence: %v", last)
	}
}

// A run that starts at 125.4 s: second 125 is incomplete and skipped, the first vector is second 126.
func TestMeasurerStartsMidSecond(t *testing.T) {
	var secs []int
	m := newMeasurer(125.4, func(s int, _ []byte) { secs = append(secs, s) })
	m.push(sine(440, 0.5, 3*tapRate))
	if len(secs) == 0 || secs[0] != 126 {
		t.Fatalf("seconds %v", secs)
	}
}

// The same samples pushed in pieces of any size give the same vectors.
func TestMeasurerIsChunkIndependent(t *testing.T)
```

Aides de test dans le même fichier : `sine(hz, amplitude float64, n int) []float64` (amplitude 1 = 32767) . La fonction `measureBandOf(hz float64) int` (bande qui contient une fréquence) est dans `measures.go` : les tests des tâches 1 et 3 s'en servent.

- [ ] **Step 2: Lancer les tests et vérifier qu'ils échouent**

Run: `go test ./internal/play -run TestMeasurer -v`
Expected: FAIL, `undefined: newMeasurer`

- [ ] **Step 3: Écrire `measurer` dans `internal/play/measures.go`**

Signatures de l'Interfaces ; contenu du vecteur selon le tableau ci-dessus. Les valeurs hors échelle sont bornées à 0 et 255. Un plancher d'énergie évite `log(0)`.

- [ ] **Step 4: Lancer les tests et vérifier qu'ils passent**

Run: `go test ./internal/play -run TestMeasurer -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/play/measures.go internal/play/measures_test.go
git commit -m "Credits: per-second audio measures (schema 1)"
```

---

### Task 2: Table des mesures et recensement

**Files:**
- Create: `internal/store/measures.go`
- Modify: `internal/store/store.go` (une étape à la fin de `steps` dans `migrate`)
- Test: `internal/store/measures_test.go`, `internal/store/migrate_test.go` (le nombre d'étapes attendu par `TestSchemaVersion`)

**Interfaces:**
- Produces:
  - `func (s *Store) SaveMeasures(ctx context.Context, uuid string, titleID int64, schema, size int, container string, from int, vectors []byte) error` ; `vectors` porte les secondes `from`, `from+1`… à raison de `size` octets chacune. `container` vaut `"mkv"` ou `"other"`.
  - `func (s *Store) Measures(ctx context.Context, uuid string, schema, size int) (vectors []byte, have []bool, err error)` ; piste dense de la seconde 0 à la dernière connue, `have[i]` dit si la seconde `i` a été mesurée.
  - `func (s *Store) PurgeMeasures(ctx context.Context, schema int) error` ; efface les lignes d'un autre schéma.
  - `type CreditsCensus struct { Markers map[string]int; SeasonsLearned, SeasonsChaptered int; Heard map[string]int; HeardSeconds int64 }` et `func (s *Store) CreditsCensus(ctx context.Context, schema int) (CreditsCensus, error)`. `Markers` : nombre d'épisodes de `episode_markers` par `source`. `SeasonsLearned` / `SeasonsChaptered` : lignes de `credits_seasons`, et celles dont `chaptered = 1`. `Heard` : nombre d'épisodes distincts de `episode_measures` par `container`. `HeardSeconds` : secondes mesurées au total.

Stockage, fixé ici : une ligne par minute d'épisode.

```sql
CREATE TABLE IF NOT EXISTS episode_measures (
	stream_uuid TEXT    NOT NULL,
	schema      INTEGER NOT NULL,
	minute      INTEGER NOT NULL,
	title_id    INTEGER NOT NULL,
	container   TEXT    NOT NULL,
	mask        INTEGER NOT NULL,   -- bit i set: second minute*60+i is measured
	data        BLOB    NOT NULL,   -- 60 vectors, zeros where not measured
	heard_at    INTEGER NOT NULL,
	PRIMARY KEY (stream_uuid, schema, minute)
)
```

`SaveMeasures` lit les minutes touchées, y pose les secondes reçues (une seconde déjà connue est remplacée), et réécrit, dans une transaction.

- [ ] **Step 1: Écrire les tests qui échouent**

```go
func TestSaveMeasuresRoundTrip(t *testing.T) {
	// seconds 58..62 of episode "e1" (size 3): two minute rows.
	st := newTestStore(t)
	in := []byte{1, 1, 1, 2, 2, 2, 3, 3, 3, 4, 4, 4, 5, 5, 5}
	if err := st.SaveMeasures(ctx, "e1", 7, 1, 3, "mkv", 58, in); err != nil { t.Fatal(err) }
	v, have, err := st.Measures(ctx, "e1", 1, 3)
	if err != nil || len(have) != 63 || len(v) != 63*3 { t.Fatalf("%d %d %v", len(have), len(v), err) }
	if have[57] || !have[58] || !have[62] || !bytes.Equal(v[58*3:], in) { t.Fatalf("have %v", have[55:]) }
}

func TestSaveMeasuresMerges(t *testing.T) {
	// seconds 10..11 saved, then 11..12: 10 kept, 11 replaced, 12 added.
	st := newTestStore(t)
	_ = st.SaveMeasures(ctx, "e1", 7, 1, 1, "mkv", 10, []byte{1, 2})
	_ = st.SaveMeasures(ctx, "e1", 7, 1, 1, "mkv", 11, []byte{9, 3})
	v, have, _ := st.Measures(ctx, "e1", 1, 1)
	if !bytes.Equal(v[10:13], []byte{1, 9, 3}) || have[9] || !have[12] { t.Fatalf("%v", v[9:]) }
}

func TestMeasuresRejectsWrongSize(t *testing.T)   // len(vectors) % size != 0 → error, nothing written
func TestPurgeMeasuresKeepsCurrentSchema(t *testing.T) // schema 1 and 2 saved, PurgeMeasures(2): only schema 2 left

func TestCreditsCensus(t *testing.T) {
	// two episodes heard in mkv, one in other, 3 markers: 2 "chapters", 1 "audio"; one season chaptered of two.
	// want Markers{"chapters":2,"audio":1}, SeasonsLearned 2, SeasonsChaptered 1, Heard{"mkv":2,"other":1}.
}
```

Reprendre l'aide de création de base de test déjà utilisée dans `internal/store/markers_test.go` à la place de `newTestStore` si elle porte un autre nom.

- [ ] **Step 2: Lancer les tests et vérifier qu'ils échouent**

Run: `go test ./internal/store -run "Measures|CreditsCensus" -v`
Expected: FAIL, `st.SaveMeasures undefined`

- [ ] **Step 3: Écrire `internal/store/measures.go` et ajouter l'étape de migration**

La constante `episodeMeasuresSchema` est ajoutée **à la fin** de `steps` dans `migrate`, avec le commentaire du ticket. Mettre à jour le nombre attendu dans `TestSchemaVersion`.

- [ ] **Step 4: Lancer les tests et vérifier qu'ils passent**

Run: `go test ./internal/store -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/store/measures.go internal/store/measures_test.go internal/store/store.go internal/store/migrate_test.go
git commit -m "Credits: per-second measures kept per episode, census of what is known"
```

---

### Task 3: Le tap rend les mesures en direct et suit une reprise

**Files:**
- Modify: `internal/play/tap.go`
- Test: `internal/play/tap_test.go`

**Interfaces:**
- Consumes: `newMeasurer`, `MeasureSize` (tâche 1).
- Produces:
  - `var OnMeasures func(t source.Ref, container string, from int, vectors []byte)` ; appelé depuis la goroutine d'écoute, par lots de `measureBatch = 10` secondes consécutives, et une dernière fois avec le reste quand le tronçon finit. `container` : `"mkv"` ou `"other"`.
  - constantes `tapRunCommit = 2 << 20` (octets), `tapHeaderMax = 8 << 20` (octets).
- `tapWriter(t, offset, w)` garde sa signature ; `tapWriter` s'active si `OnAudio != nil || OnMeasures != nil`.

Règles, fixées ici :

1. **Tronçon** : une suite d'octets sans trou, écoutée par un ffmpeg. Un tap a au plus un tronçon actif.
2. **Conteneur** : MKV si les quatre premiers octets du fichier sont `1A 45 DF A3`, sinon `"other"`.
3. **En-tête MKV** : les octets du début du fichier jusqu'au premier identifiant de Cluster (`1F 43 B6 75`), gardés en mémoire dans le tap. Au-delà de `tapHeaderMax` sans Cluster, l'en-tête est abandonné et la reprise n'est pas suivie pour cet épisode.
4. **Tronçon depuis l'octet 0** : comportement actuel (empreintes, chapitres, `OnAudio` à la fin), plus les mesures avec `start = 0`.
5. **Octets qui ne continuent pas le tronçon actif** (saut) : ils sont mis de côté par l'écrivain qui les porte, jusqu'à `tapRunCommit`. S'il n'atteint pas ce seuil, ils sont jetés (lecture de l'index en fin de fichier, saut bref). S'il l'atteint, que le fichier est un MKV et que l'en-tête est connu, le tronçon actif est fermé (son résultat est rendu comme aujourd'hui) et un nouveau tronçon démarre : ffmpeg reçoit l'en-tête, puis les octets mis de côté, puis la suite. Sinon ils sont jetés et rien n'est suivi.
6. **Tronçon de reprise** : mesures seulement (pas d'empreintes, pas d'`OnAudio`). Sa position de départ est le premier `pts_time` écrit par le filtre `ashowinfo` ; les échantillons qui arrivent avant que cette ligne soit lue attendent dans un tampon.
7. **Ligne de commande ffmpeg**, pour tous les tronçons : `-af ashowinfo,aresample=async=1` ajouté avant `-ac 1 -ar 8000`. La lecture de la sortie d'erreur garde l'en-tête de ffmpeg (chapitres) et le premier `pts_time`, puis jette le reste au lieu de l'accumuler.
8. Essayé le 23/12 (ffmpeg 9.1, MKV coupé sur un Cluster puis à un octet quelconque) : en-tête rejoué, le son se décode dans les deux cas. Sans `-copyts`, `pts_time` repart de 0 ; **un tronçon de reprise reçoit donc `-copyts` avant `-i`**, et `pts_time` donne alors la vraie position dans l'épisode (30,999 s dans l'essai). Un tronçon depuis l'octet 0 garde `start = 0` et n'a pas besoin de `-copyts`. `ashowinfo` écrit une ligne par trame : la sortie d'erreur doit être lue en continu.
9. La minuterie `tapIdle` et l'abandon quand la file est pleine s'appliquent à chaque tronçon. Un tap dont le tronçon s'arrête garde son en-tête tant qu'il reste dans `taps.m` ; il en est retiré après `tapIdle` sans octets.

- [ ] **Step 1: Écrire les tests qui échouent**

Fichier d'essai commun, fabriqué par ffmpeg comme dans `TestTapHearsContiguousPlayback` : MKV de 60 s, son `sine` de 440 Hz pendant les 30 premières secondes puis 1760 Hz (`-f lavfi -i "sine=frequency=440:duration=30"` et `sine=frequency=1760:duration=30` concaténés), image noire 320x180, une image-clé par seconde (`-g 25`), `-cluster_time_limit 1000`. Aide `makeEpisode(t, ext string) []byte` ; `t.Skip` si ffmpeg manque.

```go
// Played from the start: one vector per second, in order, in batches, and OnAudio still fires.
func TestTapMeasuresFromStart(t *testing.T) {
	// feed the whole file from offset 0; collect OnMeasures calls.
	// want: container "mkv"; seconds 0..58 at least, each exactly once, ascending;
	// second 10 loudest band == measureBandOf(440), second 45 loudest band == measureBandOf(1760);
	// OnAudio received with Heard within 1.5 s of 60.
}

// Header read from 0, then a jump to the middle: the measures land on the right seconds.
func TestTapFollowsResumeInMatroska(t *testing.T) {
	// write data[:200_000] at offset 0, then data[mid:] at offset mid, where mid is the offset of the first
	// Cluster ID found after len(data)/2.
	// want: some vectors with second >= 25; every vector with second >= 32 has loudest band measureBandOf(1760);
	// no vector between the end of the first run and the resume position.
}

func TestTapSkipsResumeOutsideMatroska(t *testing.T) {
	// makeEpisode(t, "mp4") with -movflags +faststart; write data[:200_000] at 0, then data[len/2:] at len/2.
	// want: no vector with second >= 20, the sink received every byte, no panic.
}

func TestTapIgnoresShortExcursions(t *testing.T) {
	// write data[:cut] at 0, then 1000 bytes at the end of the file, then data[cut-5000:] at cut-5000 (as today).
	// want: seconds 0..58 each exactly once: the excursion started no run.
}

func TestTapDropsOversizedHeader(t *testing.T) {
	// with tapHeaderMax lowered to 1000 for the test: same writes as TestTapFollowsResumeInMatroska.
	// want: no vector from the resumed part.
}
```

`tapHeaderMax` et `tapRunCommit` sont des `var` pour que les tests puissent les abaisser, comme `tapIdle`.

- [ ] **Step 2: Lancer les tests et vérifier qu'ils échouent**

Run: `go test ./internal/play -run TestTap -v`
Expected: FAIL, `undefined: OnMeasures`

- [ ] **Step 3: Modifier `internal/play/tap.go` selon les règles 1 à 8**

`TestTapHearsContiguousPlayback` doit rester vert sans être modifié.

- [ ] **Step 4: Lancer les tests et vérifier qu'ils passent**

Run: `go test ./internal/play -race -v`
Expected: PASS, aucune alerte de concurrence

- [ ] **Step 5: Commit**

```bash
git add internal/play/tap.go internal/play/tap_test.go
git commit -m "Audio tap: measures given while playing, playback resumed in a Matroska file followed"
```

---

### Task 4: Enregistrement des mesures et recensement dans l'administration

**Files:**
- Create: `internal/api/measures.go`
- Modify: `internal/api/api.go` (branchement, à côté de `play.OnAudio = s.episodeHeard`), `internal/api/credits_admin.go` (`creditsAdmin`)
- Modify: la page Administration › Génériques dans `web/src` et ses textes anglais dans `web/src/i18n/en/` (la trouver par la route `/api/admin/credits`)
- Modify: `docs/maquette-avant-premiere.html` (le bloc y est ajouté avant l'interface)
- Test: `internal/api/measures_test.go`, test existant de `creditsAdmin` s'il y en a un

**Interfaces:**
- Consumes: `play.OnMeasures`, `play.MeasureSchema`, `play.MeasureSize` (tâches 1 et 3) ; `Store.SaveMeasures`, `Store.PurgeMeasures`, `Store.CreditsCensus` (tâche 2) ; `s.episodeLists` (comme `episodeHeard` dans `internal/api/intro.go`) pour l'identifiant du titre.
- Produces:
  - `func (s *Server) measuresHeard(t source.Ref, container string, from int, vectors []byte)`
  - dans la réponse JSON de `GET /api/admin/credits`, un champ `census` : `{"markers": {"chapters": 12, …}, "seasonsLearned": 8, "seasonsChaptered": 3, "heard": {"mkv": 40, "other": 2}, "heardSeconds": 98000}`.

Comportement :
- `measuresHeard` ignore un épisode absent de `s.episodeLists` (comme `episodeHeard`), enregistre avec un délai de 10 s, et journalise un échec en `slog.Warn` sans rien arrêter.
- `PurgeMeasures(ctx, play.MeasureSchema)` est appelé une fois au démarrage.
- Bloc « Recensement » de la page, lecture seule, quatre lignes : épisodes à chapitres nommés (`markers.chapters`) ; saisons apprises dont les fichiers ont des chapitres (`seasonsChaptered` sur `seasonsLearned`) ; épisodes écoutés en MKV et dans un autre format (`heard`) ; heures de son mesurées (`heardSeconds / 3600`, une décimale). Style repris des blocs existants de la page, sans nouveau jeton de style.

- [ ] **Step 1: Écrire les tests qui échouent**

```go
// A batch for a known episode is saved under its title; one for an unknown episode is dropped.
func TestMeasuresHeardSaves(t *testing.T) {
	// server with episodeLists holding "ep-1" → titleID 7.
	// s.measuresHeard(ref("ep-1"), "mkv", 120, make([]byte, 10*play.MeasureSize))
	// s.measuresHeard(ref("ep-x"), "mkv", 0, make([]byte, play.MeasureSize))
	// want: st.Measures("ep-1") has seconds 120..129 and nothing else; st.Measures("ep-x") empty.
}

// GET /api/admin/credits carries the census.
func TestCreditsAdminCensus(t *testing.T) {
	// after the save above: response JSON has census.heard.mkv == 1 and census.heardSeconds == 10.
}
```

Construire le serveur de test comme le font les tests existants de `internal/api/credits_learn_test.go`.

- [ ] **Step 2: Lancer les tests et vérifier qu'ils échouent**

Run: `go test ./internal/api -run "MeasuresHeard|CreditsAdminCensus" -v`
Expected: FAIL, `s.measuresHeard undefined`

- [ ] **Step 3: Écrire `internal/api/measures.go`, brancher `play.OnMeasures` et la purge dans `internal/api/api.go`, ajouter `census` dans `creditsAdmin`**

- [ ] **Step 4: Lancer les tests et vérifier qu'ils passent**

Run: `go test ./internal/api -v`
Expected: PASS

- [ ] **Step 5: Ajouter le bloc « Recensement » à la maquette puis à la page**

Run: `npm --prefix web run build` puis `npm --prefix web run lint`
Expected: build et lint sans erreur

- [ ] **Step 6: Commit**

```bash
git add internal/api web/src docs/maquette-avant-premiere.html
git commit -m "Credits: measures heard while playing are kept, census shown in the administration"
```

---

### Task 5: Vérification réelle

**Files:** aucun fichier du dépôt.

- [ ] **Step 1: Suite complète**

Run: `go vet ./... && go test ./... -race`
Expected: PASS

- [ ] **Step 2: Lecture d'un épisode MKV sur le serveur de test du PC**

Lancer Kinoria en local (serveur de test, port 8090), lire deux minutes d'un épisode MKV depuis le début, puis sauter à la 15ᵉ minute et lire une minute.
Expected: dans les journaux, aucun message d'abandon du tap ; dans Administration › Génériques, « épisodes écoutés en MKV » passe à 1 et les heures mesurées augmentent ; en base, des secondes mesurées autour de 0-120 et de 900-960, rien entre les deux.

- [ ] **Step 3: Charge sur l'instance d'essai du NAS**

Déposer le binaire sur l'instance d'essai (`kinoria-essai`, port 8086) et lire cinq minutes d'un épisode 4K sur la TV.
Expected: lecture sans saccade ; charge du processeur du conteneur relevée pendant la lecture et notée dans la PR, à comparer avec la même lecture sur la version en production.

- [ ] **Step 4: Relever le recensement de production**

Après fusion et quelques jours d'usage, noter dans le ticket de l'étape 2 : nombre d'épisodes à chapitres nommés, part des MKV, heures mesurées. Ces chiffres décident de la taille du jeu d'entraînement et de la suite à donner aux MP4.
