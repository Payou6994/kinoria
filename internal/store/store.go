package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Title struct {
	ID          int64    `json:"id"`
	Kind        string   `json:"kind"`
	SourceID    int64    `json:"-"`
	UUID        string   `json:"uuid"`
	Name        string   `json:"name"`
	Year        int      `json:"year,omitempty"`
	Description string   `json:"description,omitempty"`
	Genres      string   `json:"genres,omitempty"`
	Rating      float64  `json:"rating,omitempty"`
	Poster      string   `json:"poster,omitempty"`
	Backdrop    string   `json:"backdrop,omitempty"`
	Logo        string   `json:"logo,omitempty"`
	Cast        []string `json:"cast,omitempty"`
	Directors   []string `json:"directors,omitempty"`
	Trailer     string   `json:"trailer,omitempty"`
	Duration    int      `json:"duration,omitempty"`
	TMDBID      string   `json:"tmdbId,omitempty"`
	AddedAt     int64    `json:"-"`
	Ident       string   `json:"-"` // clé d'identité (tmdb:…, imdb:…, name:…) des sources regroupées par Kinoria
	New         bool     `json:"new,omitempty"`
	Quality     []string `json:"quality,omitempty"` // « 4k », « dv », « hdr », « atmos » (voir catalog.StreamQuality)
	CertAge     int      `json:"-"`                 // âge minimal de la classification TMDb (-1 : inconnu)
	// ProviderPoster : affiche du fournisseur, quand TMDb n'en donne pas. Son adresse ne va jamais au navigateur :
	// Poster vaut alors le relais de Kinoria (/api/titles/{id}/poster).
	ProviderPoster string `json:"-"`
}

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS titles (
	id          INTEGER PRIMARY KEY,
	kind        TEXT    NOT NULL CHECK (kind IN ('movie','series')),
	source_id   INTEGER NOT NULL,
	uuid        TEXT    NOT NULL DEFAULT '',
	name        TEXT    NOT NULL,
	year        INTEGER NOT NULL DEFAULT 0,
	description TEXT    NOT NULL DEFAULT '',
	genres      TEXT    NOT NULL DEFAULT '',
	rating      REAL    NOT NULL DEFAULT 0,
	poster      TEXT    NOT NULL DEFAULT '',
	tmdb_id     TEXT    NOT NULL DEFAULT '',
	added_at    INTEGER NOT NULL,
	seen_at     INTEGER NOT NULL,
	UNIQUE (kind, source_id)
);
-- Index des derniers ajouts : créé dans migrate() (titles_added).

CREATE TABLE IF NOT EXISTS profiles (
	id         INTEGER PRIMARY KEY,
	name       TEXT    NOT NULL UNIQUE,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS progress (
	profile_id  INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	title_id    INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
	episode_key TEXT    NOT NULL DEFAULT '',
	position_s  INTEGER NOT NULL,
	duration_s  INTEGER NOT NULL,
	updated_at  INTEGER NOT NULL,
	PRIMARY KEY (profile_id, title_id, episode_key)
);

CREATE TABLE IF NOT EXISTS trending (
	tr_kind TEXT    NOT NULL,
	tr_tmdb TEXT    NOT NULL,
	tr_rank INTEGER NOT NULL,
	PRIMARY KEY (tr_kind, tr_tmdb)
);

CREATE TABLE IF NOT EXISTS mylist (
	profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	title_id   INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
	added_at   INTEGER NOT NULL,
	PRIMARY KEY (profile_id, title_id)
);
`

func Open(path string) (*Store, error) {
	q := url.Values{}
	for _, p := range []string{"journal_mode(WAL)", "busy_timeout(5000)", "foreign_keys(1)", "synchronous(NORMAL)"} {
		q.Add("_pragma", p)
	}
	// Transactions taken for writing from the start (BEGIN IMMEDIATE): a transaction that reads then writes would
	// otherwise fail at once with SQLITE_BUSY if another connection wrote in between (busy_timeout does not apply to
	// that upgrade), e.g. the background index statistics at startup.
	q.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	for _, sc := range []string{schema, usersSchema} {
		if _, err := db.Exec(sc); err != nil {
			db.Close()
			return nil, fmt.Errorf("schema: %w", err)
		}
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migration: %w", err)
	}
	st := &Store{db: db}
	// Statistiques des index au démarrage (en fond : quelques secondes sur un gros catalogue).
	go func() { _ = st.Optimize(context.Background()) }()
	return st, nil
}

// Optimize met à jour les statistiques qui guident SQLite dans le choix des index. Sans elles, il croit sélectif
// l'index sur kind (deux valeurs) et parcourt des dizaines de milliers de lignes au hasard au lieu de lire la table :
// les requêtes du catalogue sont alors trois à quatre fois plus lentes. Appelée au démarrage et après chaque synchro.
func (s *Store) Optimize(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `PRAGMA analysis_limit = 1000`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `PRAGMA optimize = 0x10002`)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func migrate(db *sql.DB) error {
	// Noms latins (ticket #23) : à la création de leur table, les fiches aux noms non latins repassent une fois par
	// l'enrichissement TMDb.
	var latinTable int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'person_latin'`).Scan(&latinTable); err != nil {
		return err
	}
	if latinTable == 0 {
		if _, err := db.Exec(latinSchema); err != nil {
			return err
		}
		var titlesTable int
		if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'titles'`).Scan(&titlesTable); err != nil {
			return err
		}
		if titlesTable > 0 {
			defer func() { _ = reenrichNonLatin(db) }()
		}
	}
	have := map[string]bool{}
	rows, err := db.Query(`SELECT name FROM pragma_table_info('titles')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		have[n] = true
	}
	rows.Close()
	cols := []struct{ name, def string }{
		{"backdrop", "TEXT NOT NULL DEFAULT ''"},
		{"enriched_at", "INTEGER NOT NULL DEFAULT 0"},
		{"logo", "TEXT NOT NULL DEFAULT ''"},
		{"cast_names", "TEXT NOT NULL DEFAULT ''"},
		{"directors", "TEXT NOT NULL DEFAULT ''"},
		{"trailer", "TEXT NOT NULL DEFAULT ''"},
		{"popularity", "REAL NOT NULL DEFAULT 0"},
		{"tmdb_poster", "TEXT NOT NULL DEFAULT ''"},
		{"duration", "INTEGER NOT NULL DEFAULT 0"},
		{"tech", "TEXT NOT NULL DEFAULT ''"},
		{"episodes", "TEXT NOT NULL DEFAULT ''"},
		{"episodes_at", "INTEGER NOT NULL DEFAULT 0"},
		{"sources", "TEXT NOT NULL DEFAULT ''"},
		{"sources_at", "INTEGER NOT NULL DEFAULT 0"},
		{"ident", "TEXT NOT NULL DEFAULT ''"},
		{"votes", "INTEGER NOT NULL DEFAULT 0"},
		{"tmdb_rating", "REAL NOT NULL DEFAULT 0"},
		{"orig_lang", "TEXT NOT NULL DEFAULT ''"},
		{"runtime", "INTEGER NOT NULL DEFAULT 0"},   // durée du film chez TMDb, en minutes
		{"quality", "TEXT NOT NULL DEFAULT ''"},     // qualités repérées (4k,dv,hdr,atmos), voir RefreshQuality
		{"search_name", "TEXT NOT NULL DEFAULT ''"}, // nom sans casse ni accents pour la recherche (searchFold)
		{"cert_age", "INTEGER NOT NULL DEFAULT -1"}, // âge minimal de la classification TMDb (-1 : inconnu), profils enfants
		{"cert_at", "INTEGER NOT NULL DEFAULT 0"},   // date de lecture de la classification (0 : jamais)
	}
	for _, c := range cols {
		if have[c.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE titles ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
			return err
		}
		// Nouvelles métadonnées TMDb : tout le catalogue repasse une fois par l'enrichissement.
		if (c.name == "logo" || c.name == "tmdb_poster" || c.name == "votes" || c.name == "orig_lang" || c.name == "runtime") && have["enriched_at"] {
			if _, err := db.Exec(`UPDATE titles SET enriched_at = 0`); err != nil {
				return err
			}
		}
	}
	// Recherche sans accents : nom normalisé des titres qui ne l'ont pas encore (colonne neuve).
	if err := fillSearchNames(db); err != nil {
		return err
	}
	// Profils rattachés à un compte (les profils créés avant les comptes reviennent au premier administrateur).
	var hasUser int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('profiles') WHERE name = 'user_id'`).Scan(&hasUser); err != nil {
		return err
	}
	if hasUser == 0 {
		if _, err := db.Exec(`ALTER TABLE profiles ADD COLUMN user_id INTEGER REFERENCES users(id) ON DELETE CASCADE`); err != nil {
			return err
		}
	}
	// Droits par compte (phase 4.2) : JSON, vide = tout autorisé.
	var hasRights int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('users') WHERE name = 'rights'`).Scan(&hasRights); err != nil {
		return err
	}
	if hasRights == 0 {
		if _, err := db.Exec(`ALTER TABLE users ADD COLUMN rights TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	for _, q := range []string{
		`CREATE INDEX IF NOT EXISTS titles_enrich ON titles (enriched_at) WHERE tmdb_id <> ''`,
		`CREATE INDEX IF NOT EXISTS titles_popular ON titles (kind, popularity DESC)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS titles_ident ON titles (kind, ident) WHERE ident <> ''`,
		// Derniers ajouts : parcouru à l'envers, l'index donne directement l'ordre « added_at DESC, id DESC »
		// (l'ancien index en DESC laissait trier tous les titres sur id).
		`CREATE INDEX IF NOT EXISTS titles_added ON titles (kind, added_at)`,
		`DROP INDEX IF EXISTS titles_kind_added`,
		// Rangées de l'accueil : le tri par note (listQuery) parcourt cet index dans l'ordre et s'arrête aux 40
		// premiers titres retenus, au lieu de lire et trier toute la table (lignes lourdes : épisodes, sources).
		`CREATE INDEX IF NOT EXISTS titles_rating ON titles (kind, (backdrop <> ''), ` + weightedRating + `, year)`,
		// Tendance (une version par titre TMDb) et genres les plus fournis : lus dans l'index seul.
		`CREATE INDEX IF NOT EXISTS titles_tmdb ON titles (kind, tmdb_id) WHERE tmdb_id <> ''`,
		`CREATE INDEX IF NOT EXISTS titles_genres ON titles (kind, genres)`,
		// Bannière : seulement les titres éligibles (mêmes conditions que FeaturedIDs, à garder identiques).
		`CREATE INDEX IF NOT EXISTS titles_featured ON titles (kind, logo <> '') WHERE ` + featuredWhere,
		streamsSchema,
		`CREATE INDEX IF NOT EXISTS streams_title ON streams (title_id)`,
		// Séries : épisodes de chaque publication en cache (choix de version, voir api/series.go).
		`ALTER TABLE streams ADD COLUMN episodes TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE streams ADD COLUMN episodes_at INTEGER NOT NULL DEFAULT 0`,
		// Langue de l'interface du profil (fr, en ; vide : celle de l'appareil).
		`ALTER TABLE profiles ADD COLUMN lang TEXT NOT NULL DEFAULT ''`,
		// Profil enfant : âge maximal des contenus (0 : profil adulte), ticket #22.
		`ALTER TABLE profiles ADD COLUMN max_age INTEGER NOT NULL DEFAULT 0`,
		pendingSchema,
		sourcesSchema,
		progressPendingSchema,
		channelsSchema,
		"CREATE INDEX IF NOT EXISTS channels_category ON channels (category)",
		favoritesSchema,
		guideSchema,
		invitesSchema,
		historySchema,
		recsSchema,
		"CREATE INDEX IF NOT EXISTS history_started ON history (started_at)",
		"CREATE INDEX IF NOT EXISTS history_key ON history (play_key, ended_at)",
		"CREATE INDEX IF NOT EXISTS programmes_channel ON programmes (epg_id, start)",
	} {
		if _, err := db.Exec(q); err != nil {
			if strings.HasPrefix(q, "ALTER TABLE") && strings.Contains(err.Error(), "duplicate column") {
				continue // colonne déjà ajoutée
			}
			return err
		}
	}
	return nil
}

// Upsert enregistre un lot de titres et marque leur présence (seen_at) pour la purge de fin de sync.
func (s *Store) Upsert(ctx context.Context, titles []Title, seen time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, `
INSERT INTO titles (kind, source_id, uuid, name, year, description, genres, rating, poster, tmdb_id, duration, added_at, seen_at, search_name)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (kind, source_id) DO UPDATE SET
	uuid = excluded.uuid, name = excluded.name, year = excluded.year, search_name = excluded.search_name,
	description = CASE WHEN excluded.description <> '' THEN excluded.description ELSE titles.description END,
	genres      = CASE WHEN excluded.genres <> '' THEN excluded.genres ELSE titles.genres END,
	rating      = CASE WHEN excluded.rating > 0 THEN excluded.rating ELSE titles.rating END,
	poster      = CASE WHEN excluded.poster <> '' THEN excluded.poster ELSE titles.poster END,
	enriched_at = CASE WHEN excluded.tmdb_id <> titles.tmdb_id THEN 0 ELSE titles.enriched_at END,
	duration    = CASE WHEN excluded.duration > 0 THEN excluded.duration ELSE titles.duration END,
	tmdb_id = excluded.tmdb_id, seen_at = excluded.seen_at`)
	if err != nil {
		return err
	}
	defer st.Close()
	ts := seen.Unix()
	for _, t := range titles {
		if _, err := st.ExecContext(ctx, t.Kind, t.SourceID, t.UUID, t.Name, t.Year, t.Description, t.Genres, t.Rating, t.Poster, t.TMDBID, t.Duration, ts, ts, searchFold(t.Name)); err != nil {
			return fmt.Errorf("upsert %s %d: %w", t.Kind, t.SourceID, err)
		}
	}
	return tx.Commit()
}

// Purge supprime les titres d'un type absents de la dernière sync complète.
func (s *Store) Purge(ctx context.Context, kind string, before time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `DELETE FROM titles WHERE kind = ? AND seen_at < ?`, kind, before.Unix())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

const cols = `id, kind, source_id, uuid, name, year, description, genres, rating, poster, backdrop, logo, cast_names, directors, trailer, tmdb_id, added_at, tmdb_poster, duration, quality, cert_age`

func (s *Store) query(ctx context.Context, q string, args ...any) ([]Title, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Title{}
	for rows.Next() {
		var t Title
		var cast, dirs, tmdbPoster, quality string
		if err := rows.Scan(&t.ID, &t.Kind, &t.SourceID, &t.UUID, &t.Name, &t.Year, &t.Description, &t.Genres, &t.Rating,
			&t.Poster, &t.Backdrop, &t.Logo, &cast, &dirs, &t.Trailer, &t.TMDBID, &t.AddedAt, &tmdbPoster, &t.Duration, &quality, &t.CertAge); err != nil {
			return nil, err
		}
		if quality != "" {
			t.Quality = strings.Split(quality, ",")
		}
		// Affiche TMDb (sans bandeau fournisseur) en priorité, celle du fournisseur en secours, relayée par Kinoria.
		switch {
		case tmdbPoster != "":
			t.Poster = tmdbPoster
		case t.Poster != "" && !strings.HasPrefix(t.Poster, "https://image.tmdb.org/"):
			t.ProviderPoster, t.Poster = t.Poster, fmt.Sprintf("/api/titles/%d/poster", t.ID)
		}
		t.Cast, t.Directors = splitNames(cast), splitNames(dirs)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) Get(ctx context.Context, id int64) (*Title, error) {
	ts, err := s.query(ctx, `SELECT `+cols+` FROM titles WHERE id = ?`, id)
	if err != nil || len(ts) == 0 {
		return nil, err
	}
	return &ts[0], nil
}

// Filter restreint une requête de catalogue ; les champs vides sont ignorés.
type Filter struct {
	Kind    string
	Genre   string
	Lang    string // langue d'origine (ISO 639-1)
	MinYear int
	MaxYear int
	Quality string // « 4k », « dv », « hdr » ou « atmos »
	MaxAge  int    // profil enfant : âge maximal (0 : pas de limite), voir KidsAllowed
}

func (f Filter) where() (string, []any) {
	w := []string{"(poster <> '' OR backdrop <> '')"}
	var args []any
	if f.Kind != "" {
		w = append(w, "kind = ?")
		args = append(args, f.Kind)
	}
	if f.Genre != "" {
		w = append(w, "(',' || genres || ',') LIKE ?")
		args = append(args, "%,"+f.Genre+",%")
	}
	if f.Lang != "" {
		w = append(w, "orig_lang = ?")
		args = append(args, f.Lang)
	}
	if f.Quality != "" {
		w = append(w, "(',' || quality || ',') LIKE ?")
		args = append(args, "%,"+f.Quality+",%")
	}
	if f.MinYear > 0 {
		w = append(w, "year >= ?")
		args = append(args, f.MinYear)
	}
	if f.MaxYear > 0 {
		w = append(w, "year > 0 AND year <= ?")
		args = append(args, f.MaxYear)
	}
	if f.MaxAge > 0 {
		kw, ka := kidsWhere(f.MaxAge)
		w = append(w, kw)
		args = append(args, ka...)
	}
	return strings.Join(w, " AND "), args
}

// weightedRating classe par note TMDb pondérée (moyenne bayésienne : 300 votes fictifs à 6,0).
const weightedRating = "((votes * tmdb_rating + 300 * 6.0) / (votes + 300))"

// List renvoie des titres filtrés ; order vaut "added", "rating" ou "year".
func (s *Store) List(ctx context.Context, f Filter, order string, limit int) ([]Title, error) {
	w, ob, args := listQuery(f, order)
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE `+w+` ORDER BY `+ob+` LIMIT ?`, append(args, limit)...)
}

func listQuery(f Filter, order string) (where, orderBy string, args []any) {
	w, args := f.where()
	ob := "added_at DESC, id DESC"
	switch order {
	case "rating":
		// Note TMDb pondérée par le nombre de votes : un 10/10 sur trois votes ne passe pas devant un classique.
		w += " AND votes >= 50"
		ob = "(backdrop <> '') DESC, " + weightedRating + " DESC, year DESC"
	case "year":
		ob = "year DESC, rating DESC"
	case "name":
		ob = "name COLLATE NOCASE, year"
	case "popular":
		ob = "popularity DESC, id DESC"
	}
	return w, ob, args
}

// Page renvoie une page de titres filtrés et leur nombre total (pages « Parcourir »). order : voir List, plus
// "name" (ordre alphabétique) et "popular" (popularité TMDb). Le tri par note ne garde que les titres assez notés.
func (s *Store) Page(ctx context.Context, f Filter, order string, limit, offset int) ([]Title, int, error) {
	w, ob, args := listQuery(f, order)
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM titles WHERE `+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	ts, err := s.query(ctx, `SELECT `+cols+` FROM titles WHERE `+w+` ORDER BY `+ob+` LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	return ts, total, err
}

// Count est une valeur de filtre et le nombre de titres concernés.
type Count struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Facets renvoie les langues d'origine (les plus fournies d'abord), les décennies (les plus récentes d'abord) et les
// qualités (dans l'ordre de qualities, celles qui existent) présentes parmi les titres affichables d'un type,
// éventuellement d'un genre.
func (s *Store) Facets(ctx context.Context, kind, genre string, qualities []string) (langs, decades, quality []Count, err error) {
	w, args := Filter{Kind: kind, Genre: genre}.where()
	langs, err = s.counts(ctx, `SELECT orig_lang, count(*) FROM titles WHERE `+w+` AND orig_lang <> '' GROUP BY orig_lang ORDER BY count(*) DESC LIMIT 40`, args...)
	if err != nil {
		return nil, nil, nil, err
	}
	decades, err = s.counts(ctx, `SELECT (year / 10) * 10 AS d, count(*) FROM titles WHERE `+w+` AND year >= 1900 GROUP BY d ORDER BY d DESC`, args...)
	if err != nil {
		return nil, nil, nil, err
	}
	quality = []Count{}
	for _, q := range qualities {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM titles WHERE `+w+` AND (',' || quality || ',') LIKE ?`, append(args, "%,"+q+",%")...).Scan(&n); err != nil { // #nosec G202 -- clause construite par Filter.where
			return nil, nil, nil, err
		}
		if n > 0 {
			quality = append(quality, Count{Value: q, Count: n})
		}
	}
	return langs, decades, quality, nil
}

func (s *Store) counts(ctx context.Context, q string, args ...any) ([]Count, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Count{}
	for rows.Next() {
		var c Count
		var v any
		if err := rows.Scan(&v, &c.Count); err != nil {
			return nil, err
		}
		c.Value = fmt.Sprint(v)
		out = append(out, c)
	}
	return out, rows.Err()
}

// featuredWhere : titres dignes de la bannière (condition de l'index partiel titles_featured).
const featuredWhere = "backdrop <> '' AND description <> '' AND tmdb_rating >= 7 AND votes >= 200"

// FeaturedIDs renvoie les titres dignes de la bannière (image, résumé, bien notés), ceux qui ont un logo d'abord :
// la bannière en tire un au hasard sans retrier la table à chaque affichage de l'accueil.
func (s *Store) FeaturedIDs(ctx context.Context, f Filter) (withLogo, others []int64, err error) {
	w, args := f.where()
	rows, err := s.db.QueryContext(ctx, `SELECT id, logo <> '' FROM titles WHERE `+w+` AND `+featuredWhere, args...) // #nosec G202 -- clause construite par Filter.where (valeurs en paramètres)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var logo bool
		if err := rows.Scan(&id, &logo); err != nil {
			return nil, nil, err
		}
		if logo {
			withLogo = append(withLogo, id)
		} else {
			others = append(others, id)
		}
	}
	return withLogo, others, rows.Err()
}

func (s *Store) GetMany(ctx context.Context, ids []int64) ([]Title, error) {
	if len(ids) == 0 {
		return []Title{}, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	ts, err := s.query(ctx, `SELECT `+cols+` FROM titles WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	pos := make(map[int64]int, len(ids))
	for i, id := range ids {
		pos[id] = i
	}
	sort.Slice(ts, func(i, j int) bool { return pos[ts[i].ID] < pos[ts[j].ID] })
	return ts, nil
}

// Similar classe les titres du même type par nombre de genres communs, puis par note.
func (s *Store) Similar(ctx context.Context, t *Title, limit int) ([]Title, error) {
	genres := splitGenres(t.Genres)
	if len(genres) == 0 {
		return []Title{}, nil
	}
	cands, err := s.List(ctx, Filter{Kind: t.Kind, Genre: genres[0]}, "rating", 300)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, g := range genres {
		want[g] = true
	}
	score := func(c Title) int {
		n := 0
		for _, g := range splitGenres(c.Genres) {
			if want[g] {
				n++
			}
		}
		return n
	}
	out := cands[:0]
	for _, c := range cands {
		if c.ID != t.ID {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return score(out[i]) > score(out[j]) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Person renvoie les titres où une personne joue ou qu'elle réalise.
func (s *Store) Person(ctx context.Context, name string, limit int) ([]Title, error) {
	p := "%|" + name + "|%"
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE ('|' || cast_names || '|') LIKE ? OR ('|' || directors || '|') LIKE ?
ORDER BY year DESC, rating DESC LIMIT ?`, p, p, limit)
}

func (s *Store) Search(ctx context.Context, q string, limit int) ([]Title, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return []Title{}, nil
	}
	// Sans casse ni accents : « evades » et « ÉVADÉS » trouvent « Les Évadés » (colonne search_name).
	f := searchFold(q)
	if f == "" {
		return []Title{}, nil
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f)
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE search_name LIKE ? ESCAPE '\'
ORDER BY (search_name LIKE ? ESCAPE '\') DESC, (' ' || search_name LIKE ? ESCAPE '\') DESC, rating DESC LIMIT ?`,
		"%"+esc+"%", esc+"%", "% "+esc+"%", limit)
}

// CatalogStart renvoie la date du premier import : les titres de ce lot ne sont pas « nouveaux ».
func (s *Store) CatalogStart(ctx context.Context) (int64, error) {
	var v sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MIN(added_at) FROM titles`).Scan(&v)
	return v.Int64, err
}

type GenreCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (s *Store) TopGenres(ctx context.Context, kind string, n int) ([]GenreCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT genres FROM titles WHERE kind = ? AND genres <> ''`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, err
		}
		for _, x := range splitGenres(g) {
			counts[x]++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]GenreCount, 0, len(counts))
	for k, v := range counts {
		out = append(out, GenreCount{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	if len(out) > n {
		out = out[:n]
	}
	return out, nil
}

func (s *Store) Counts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, count(*) FROM titles GROUP BY kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{"movie": 0, "series": 0}
	for rows.Next() {
		var k string
		var c int
		if err := rows.Scan(&k, &c); err != nil {
			return nil, err
		}
		out[k] = c
	}
	return out, rows.Err()
}

func splitGenres(s string) []string {
	var out []string
	for _, g := range strings.Split(s, ",") {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

func splitNames(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "|")
}

// JoinNames sérialise une liste de noms pour le stockage (séparateur « | »).
func JoinNames(names []string) string {
	out := names[:0:0]
	for _, n := range names {
		if n = strings.TrimSpace(strings.ReplaceAll(n, "|", "/")); n != "" {
			out = append(out, n)
		}
	}
	return strings.Join(out, "|")
}
