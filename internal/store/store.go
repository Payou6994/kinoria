package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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
	Ident       string   `json:"-"` // identity key (tmdb:…, imdb:…, name:…) of the sources grouped by Kinoria
	New         bool     `json:"new,omitempty"`
	Quality     []string `json:"quality,omitempty"` // "4k", "dv", "hdr", "atmos" (see catalog.StreamQuality)
	CertAge     int      `json:"-"`                 // minimum age of the TMDb rating (-1: unknown)
	// TMDb collection (saga) of a movie: id > 0 and name when it belongs to one.
	CollectionID int64  `json:"collectionId,omitempty"`
	Collection   string `json:"collection,omitempty"`
	// ProviderPoster: the provider's poster, when TMDb gives none. Its address never goes to the browser:
	// Poster is then Kinoria's relay (/api/titles/{id}/poster).
	ProviderPoster string `json:"-"`
}

type Store struct {
	db *sql.DB
	bg sync.WaitGroup // background statistics at startup: Close waits for them
}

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
-- Index of the latest additions: created in migrate() (titles_added).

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
	// cache_size (32 MB per connection) and temp_store: the catalogue's sorts and counts stay in memory instead of
	// the default 2 MB cache and temporary files.
	for _, p := range []string{"journal_mode(WAL)", "busy_timeout(5000)", "foreign_keys(1)", "synchronous(NORMAL)",
		"cache_size(-32000)", "temp_store(MEMORY)"} {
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
	// Index statistics at startup (in the background: a few seconds on a large catalog).
	st.bg.Add(1)
	go func() {
		defer st.bg.Done()
		_ = st.Optimize(context.Background())
	}()
	return st, nil
}

// Optimize updates the statistics that guide SQLite's choice of indexes. Without them, it believes the index on
// kind (two values) is selective and walks tens of thousands of rows at random instead of reading the table:
// catalog queries are then three to four times slower. Called at startup and after each sync.
func (s *Store) Optimize(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `PRAGMA analysis_limit = 1000`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `PRAGMA optimize = 0x10002`)
	return err
}

// Close waits for the background statistics (a database closed under them left files behind), then closes.
func (s *Store) Close() error {
	s.bg.Wait()
	return s.db.Close()
}

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func migrate(db *sql.DB) error {
	// Latin names: when their table is created, the records with non-Latin names go once more through
	// TMDb enrichment.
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
		{"runtime", "INTEGER NOT NULL DEFAULT 0"},   // movie runtime at TMDb, in minutes
		{"quality", "TEXT NOT NULL DEFAULT ''"},     // detected qualities (4k,dv,hdr,atmos), see RefreshQuality
		{"search_name", "TEXT NOT NULL DEFAULT ''"}, // name without case or accents for search (searchFold)
		{"cert_age", "INTEGER NOT NULL DEFAULT -1"}, // minimum age of the TMDb rating (-1: unknown), kids profiles
		{"cert_at", "INTEGER NOT NULL DEFAULT 0"},   // date the rating was read (0: never)
		// TMDb collection of a movie: -1 not read yet, 0 none.
		{"collection_id", "INTEGER NOT NULL DEFAULT -1"},
		{"collection", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, c := range cols {
		if have[c.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE titles ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
			return err
		}
		// New TMDb metadata: the whole catalog goes once more through enrichment.
		if (c.name == "logo" || c.name == "tmdb_poster" || c.name == "votes" || c.name == "orig_lang" || c.name == "runtime") && have["enriched_at"] {
			if _, err := db.Exec(`UPDATE titles SET enriched_at = 0`); err != nil {
				return err
			}
		}
	}
	// Accent-insensitive search: normalized name of the titles that lack it (new column).
	if err := fillSearchNames(db); err != nil {
		return err
	}
	// Profiles attached to an account (profiles created before accounts go to the first administrator).
	var hasUser int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('profiles') WHERE name = 'user_id'`).Scan(&hasUser); err != nil {
		return err
	}
	if hasUser == 0 {
		if _, err := db.Exec(`ALTER TABLE profiles ADD COLUMN user_id INTEGER REFERENCES users(id) ON DELETE CASCADE`); err != nil {
			return err
		}
	}
	// Per-account permissions (phase 4.2): JSON, empty = everything allowed.
	var hasRights int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('users') WHERE name = 'rights'`).Scan(&hasRights); err != nil {
		return err
	}
	if hasRights == 0 {
		if _, err := db.Exec(`ALTER TABLE users ADD COLUMN rights TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	// Schema version: the steps below run once each, in order, and PRAGMA user_version records how many
	// have run. Append new steps at the end, never insert or remove one. Every step stays idempotent (IF NOT EXISTS,
	// duplicate column ignored): databases from before the version number replay them all once.
	var done int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&done); err != nil {
		return err
	}
	steps := []string{
		`CREATE INDEX IF NOT EXISTS titles_enrich ON titles (enriched_at) WHERE tmdb_id <> ''`,
		`CREATE INDEX IF NOT EXISTS titles_popular ON titles (kind, popularity DESC)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS titles_ident ON titles (kind, ident) WHERE ident <> ''`,
		// Latest additions: walked backwards, the index directly gives the order "added_at DESC, id DESC"
		// (the old DESC index made it sort all titles by id).
		`CREATE INDEX IF NOT EXISTS titles_added ON titles (kind, added_at)`,
		`DROP INDEX IF EXISTS titles_kind_added`,
		// Home rows: sorting by rating (listQuery) walks this index in order and stops at the first 40
		// titles kept, instead of reading and sorting the whole table (heavy rows: episodes, sources).
		`CREATE INDEX IF NOT EXISTS titles_rating ON titles (kind, (backdrop <> ''), ` + weightedRating + `, year)`,
		// Trending (one version per TMDb title) and the most populated genres: read from the index alone.
		`CREATE INDEX IF NOT EXISTS titles_tmdb ON titles (kind, tmdb_id) WHERE tmdb_id <> ''`,
		`CREATE INDEX IF NOT EXISTS titles_genres ON titles (kind, genres)`,
		// Banner: only eligible titles (same conditions as FeaturedIDs, keep them identical).
		`CREATE INDEX IF NOT EXISTS titles_featured ON titles (kind, logo <> '') WHERE ` + featuredWhere,
		streamsSchema,
		`CREATE INDEX IF NOT EXISTS streams_title ON streams (title_id)`,
		// Series: cached episodes of each publication (version choice, see api/series.go).
		`ALTER TABLE streams ADD COLUMN episodes TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE streams ADD COLUMN episodes_at INTEGER NOT NULL DEFAULT 0`,
		// Profile interface language (fr, en; empty: the device's).
		`ALTER TABLE profiles ADD COLUMN lang TEXT NOT NULL DEFAULT ''`,
		// Kids profile: maximum content age (0: adult profile).
		`ALTER TABLE profiles ADD COLUMN max_age INTEGER NOT NULL DEFAULT 0`,
		// Profile chosen in this session: the kids limit is applied by the server, not by a header.
		`ALTER TABLE sessions ADD COLUMN profile_id INTEGER`,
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
		// Ticket #158: programmes still airing (channel list, purge), and the Browse sorts by name and by year walked
		// in index order instead of sorting the whole catalogue.
		"CREATE INDEX IF NOT EXISTS programmes_stop ON programmes (stop)",
		"CREATE INDEX IF NOT EXISTS titles_name ON titles (kind, name COLLATE NOCASE, year)",
		"CREATE INDEX IF NOT EXISTS titles_year ON titles (kind, year DESC, rating DESC)",
		// Ticket #158: search and person pages through a trigram full-text index (substring matches, as LIKE '%…%')
		// instead of reading the whole catalogue. External content: the index follows titles through triggers.
		`CREATE VIRTUAL TABLE IF NOT EXISTS titles_fts USING fts5(search_name, cast_names, directors, content='titles', content_rowid='id', tokenize='trigram')`,
		ftsTriggers[0], ftsTriggers[1], ftsTriggers[2],
		`INSERT INTO titles_fts (titles_fts) VALUES ('rebuild')`,
		// Tickets #142 and #150: episodes' audio fingerprints and opening / end credits markers.
		markersSchema,
		// Ticket #235: films of a TMDb collection (saga).
		"CREATE INDEX IF NOT EXISTS titles_collection ON titles (collection_id) WHERE collection_id > 0",
		// Ticket #230: app passwords of the profiles, for third-party players (Xtream Codes output).
		appPasswordsSchema,
		// Ticket #249: genre names rewritten under their French names (canonStoredGenres, run after the steps).
		genresStep,
		// Profile that watched, to order the channels by use (ticket #232).
		`ALTER TABLE history ADD COLUMN profile_id INTEGER NOT NULL DEFAULT 0`,
		"CREATE INDEX IF NOT EXISTS history_live ON history (kind, profile_id, ended_at)",
		// Ticket #268: opening and end credits learned ahead, per season and per episode.
		creditsSchema,
		// 1.6.1: the learning reads the files' named chapters first; what 1.6.0 learned is learned again (the markers
		// stay until replaced).
		"DELETE FROM credits_seasons",
		"DELETE FROM credits_episodes",
		// #275: end credits read from the picture alone; every phase of the music compared. Learned again.
		`ALTER TABLE credits_seasons ADD COLUMN pictures INTEGER NOT NULL DEFAULT 0`,
		"DELETE FROM credits_seasons",
		"DELETE FROM credits_episodes",
		// #273: how episodes are watched around their credits, and the season gaps found from it.
		creditsEventsSchema,
		`ALTER TABLE credits_seasons ADD COLUMN intro_offset REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE credits_seasons ADD COLUMN credits_offset REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE credits_episodes ADD COLUMN learned_intro REAL NOT NULL DEFAULT -1`,
		`ALTER TABLE credits_episodes ADD COLUMN learned_credits REAL NOT NULL DEFAULT -1`,
		// #289: episodes added to a series after its first listing (home page row).
		newEpisodesSchema,
		`ALTER TABLE titles ADD COLUMN episodes_modified INTEGER NOT NULL DEFAULT 0`,
		// #287: episode sheets read from the file, kept across list refreshes.
		episodeChecksSchema,
		// #297: per-second audio measures of episodes, taken while they play.
		episodeMeasuresSchema,
	}
	genresAt := slices.Index(steps, genresStep)
	for _, q := range steps[min(done, len(steps)):] {
		if _, err := db.Exec(q); err != nil {
			if strings.HasPrefix(q, "ALTER TABLE") && strings.Contains(err.Error(), "duplicate column") {
				continue // column already added
			}
			return err
		}
	}
	if done <= genresAt {
		if err := canonStoredGenres(db); err != nil {
			return err
		}
	}
	if done != len(steps) {
		if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, len(steps))); err != nil {
			return err
		}
	}
	return nil
}

// Upsert saves a batch of titles and marks their presence (seen_at) for the end-of-sync purge.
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

// Purge deletes the titles of a type missing from the last full sync.
func (s *Store) Purge(ctx context.Context, kind string, before time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `DELETE FROM titles WHERE kind = ? AND seen_at < ?`, kind, before.Unix())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

const cols = `id, kind, source_id, uuid, name, year, description, genres, rating, poster, backdrop, logo, cast_names, directors, trailer, tmdb_id, added_at, tmdb_poster, duration, quality, cert_age, collection_id, collection`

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
			&t.Poster, &t.Backdrop, &t.Logo, &cast, &dirs, &t.Trailer, &t.TMDBID, &t.AddedAt, &tmdbPoster, &t.Duration, &quality, &t.CertAge, &t.CollectionID, &t.Collection); err != nil {
			return nil, err
		}
		if quality != "" {
			t.Quality = strings.Split(quality, ",")
		}
		t.CollectionID = max(t.CollectionID, 0) // -1: not read from TMDb yet, nothing to show
		// TMDb poster (without provider banner) first, the provider's as a fallback, relayed by Kinoria.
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

// Filter restricts a catalog query; empty fields are ignored.
type Filter struct {
	Kind    string
	Genre   string
	Lang    string // original language (ISO 639-1)
	MinYear int
	MaxYear int
	Quality string // "4k", "dv", "hdr" or "atmos"
	MaxAge  int    // kids profile: maximum age (0: no limit), see KidsAllowed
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

// weightedRating ranks by weighted TMDb rating (Bayesian average: 300 fictitious votes at 6.0).
const weightedRating = "((votes * tmdb_rating + 300 * 6.0) / (votes + 300))"

// List returns filtered titles; order is "added", "rating" or "year".
func (s *Store) List(ctx context.Context, f Filter, order string, limit int) ([]Title, error) {
	w, ob, args := listQuery(f, order)
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE `+w+` ORDER BY `+ob+` LIMIT ?`, append(args, limit)...)
}

func listQuery(f Filter, order string) (where, orderBy string, args []any) {
	w, args := f.where()
	ob := "added_at DESC, id DESC"
	switch order {
	case "rating":
		// TMDb rating weighted by the number of votes: a 10/10 on three votes does not get ahead of a classic.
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

// Page returns a page of filtered titles and their total count ("Browse" pages). order: see List, plus
// "name" (alphabetical order) and "popular" (TMDb popularity). Sorting by rating keeps only sufficiently rated titles.
func (s *Store) Page(ctx context.Context, f Filter, order string, limit, offset int) ([]Title, int, error) {
	total, err := s.Count(ctx, f, order)
	if err != nil {
		return nil, 0, err
	}
	ts, err := s.PageItems(ctx, f, order, limit, offset)
	return ts, total, err
}

// Count returns the number of titles of a Browse page (see Page); the caller may keep it between pages.
func (s *Store) Count(ctx context.Context, f Filter, order string) (int, error) {
	w, _, args := listQuery(f, order)
	var total int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM titles WHERE `+w, args...).Scan(&total)
	return total, err
}

// PageItems returns a page of filtered titles, without their count (see Page).
func (s *Store) PageItems(ctx context.Context, f Filter, order string, limit, offset int) ([]Title, error) {
	w, ob, args := listQuery(f, order)
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE `+w+` ORDER BY `+ob+` LIMIT ? OFFSET ?`, append(args, limit, offset)...)
}

// Count is a filter value and the number of matching titles.
type Count struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Facets returns the original languages (most populated first), the decades (most recent first) and the
// qualities (in the order of qualities, those that exist) present among the displayable titles of a type,
// optionally of a genre.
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
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM titles WHERE `+w+` AND (',' || quality || ',') LIKE ?`, append(args, "%,"+q+",%")...).Scan(&n); err != nil { // #nosec G202 -- clause built by Filter.where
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

// featuredWhere: titles worthy of the banner (condition of the partial index titles_featured).
const featuredWhere = "backdrop <> '' AND description <> '' AND tmdb_rating >= 7 AND votes >= 200"

// FeaturedIDs returns the titles worthy of the banner (image, overview, well rated), those with a logo first:
// the banner picks one at random without re-sorting the table on every home page display.
func (s *Store) FeaturedIDs(ctx context.Context, f Filter) (withLogo, others []int64, err error) {
	w, args := f.where()
	rows, err := s.db.QueryContext(ctx, `SELECT id, logo <> '' FROM titles WHERE `+w+` AND `+featuredWhere, args...) // #nosec G202 -- clause built by Filter.where (values as parameters)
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

// Similar ranks titles of the same type by number of shared genres, then by rating.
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

// ftsTriggers keep the search index (titles_fts) in step with titles: the only triggers of a Kinoria database, a
// backup is accepted with exactly these (see plainBackup).
var ftsTriggers = []string{
	`CREATE TRIGGER IF NOT EXISTS titles_fts_insert AFTER INSERT ON titles BEGIN
	INSERT INTO titles_fts (rowid, search_name, cast_names, directors) VALUES (new.id, new.search_name, new.cast_names, new.directors);
END`,
	`CREATE TRIGGER IF NOT EXISTS titles_fts_delete AFTER DELETE ON titles BEGIN
	INSERT INTO titles_fts (titles_fts, rowid, search_name, cast_names, directors) VALUES ('delete', old.id, old.search_name, old.cast_names, old.directors);
END`,
	`CREATE TRIGGER IF NOT EXISTS titles_fts_update AFTER UPDATE OF search_name, cast_names, directors ON titles BEGIN
	INSERT INTO titles_fts (titles_fts, rowid, search_name, cast_names, directors) VALUES ('delete', old.id, old.search_name, old.cast_names, old.directors);
	INSERT INTO titles_fts (rowid, search_name, cast_names, directors) VALUES (new.id, new.search_name, new.cast_names, new.directors);
END`,
}

// ftsTable: the search index and its internal tables, rebuilt rather than copied on restore.
func ftsTable(name string) bool {
	return name == "titles_fts" || strings.HasPrefix(name, "titles_fts_")
}

// ftsPhrase: text as an FTS5 phrase restricted to columns ("search_name", "{cast_names directors}"); the trigram
// index finds it anywhere in them, like LIKE '%…%'. Under three characters there is no trigram: ok is false.
func ftsPhrase(columns, text string) (match string, ok bool) {
	if utf8.RuneCountInString(text) < 3 {
		return "", false
	}
	return columns + ` : "` + strings.ReplaceAll(text, `"`, `""`) + `"`, true
}

// Person returns the titles a person acts in or directs.
func (s *Store) Person(ctx context.Context, name string, limit int) ([]Title, error) {
	p := "%|" + name + "|%"
	where := `(('|' || cast_names || '|') LIKE ? OR ('|' || directors || '|') LIKE ?)`
	args := []any{p, p}
	if m, ok := ftsPhrase("{cast_names directors}", name); ok {
		where = `id IN (SELECT rowid FROM titles_fts WHERE titles_fts MATCH ?) AND ` + where
		args = append([]any{m}, args...)
	}
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE `+where+` ORDER BY year DESC, rating DESC LIMIT ?`, append(args, limit)...)
}

func (s *Store) Search(ctx context.Context, q string, limit int) ([]Title, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return []Title{}, nil
	}
	// Ignoring case and accents: "evades" and "ÉVADÉS" find "Les Évadés" (search_name column).
	f := searchFold(q)
	if f == "" {
		return []Title{}, nil
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f)
	where, first := `search_name LIKE ? ESCAPE '\'`, any("%"+esc+"%")
	if m, ok := ftsPhrase("search_name", f); ok {
		where, first = `id IN (SELECT rowid FROM titles_fts WHERE titles_fts MATCH ?)`, m
	}
	return s.query(ctx, `SELECT `+cols+` FROM titles WHERE `+where+`
ORDER BY (search_name LIKE ? ESCAPE '\') DESC, (' ' || search_name LIKE ? ESCAPE '\') DESC, rating DESC LIMIT ?`,
		first, esc+"%", "% "+esc+"%", limit)
}

// CatalogStart returns the date of the first import: titles of that batch are not "new".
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

// JoinNames serializes a list of names for storage (separator "|").
func JoinNames(names []string) string {
	out := names[:0:0]
	for _, n := range names {
		if n = strings.TrimSpace(strings.ReplaceAll(n, "|", "/")); n != "" {
			out = append(out, n)
		}
	}
	return strings.Join(out, "|")
}
