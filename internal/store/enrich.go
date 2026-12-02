package store

import (
	"context"
	"time"
)

type EnrichTarget struct {
	ID     int64
	Kind   string
	TMDBID string
}

// PendingEnrich liste les titres avec un id TMDb pas encore enrichis, ceux qu'on voit d'abord : la tendance TMDb
// (Top 10, mis en avant), puis les plus récemment ajoutés (Nouveautés), puis le reste.
func (s *Store) PendingEnrich(ctx context.Context, limit int) ([]EnrichTarget, error) {
	// Un titre resté sans résumé est retenté au bout de 7 jours (TMDb se complète, surtout pour les sorties récentes).
	retry := time.Now().Add(-7 * 24 * time.Hour).Unix()
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, tmdb_id FROM titles WHERE tmdb_id <> ''
AND (enriched_at = 0 OR (description = '' AND enriched_at < ?))
ORDER BY EXISTS (SELECT 1 FROM trending WHERE tr_kind = titles.kind AND tr_tmdb = titles.tmdb_id) DESC, added_at DESC, id DESC
LIMIT ?`, retry, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EnrichTarget
	for rows.Next() {
		var t EnrichTarget
		if err := rows.Scan(&t.ID, &t.Kind, &t.TMDBID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type Enrichment struct {
	Description string
	Genres      string
	Rating      float64
	Poster      string
	Backdrop    string
	Logo        string
	Cast        []string
	Directors   []string
	Trailer     string
	Popularity  float64
	Votes       int    // nombre de votes TMDb de la note
	Lang        string // langue d'origine (ISO 639-1 : fr, en, ja…)
	Runtime     int    // durée en minutes (films), 0 si inconnue
	CertAge     int    // âge minimal de la classification (-1 : aucune), profils enfants
	// People : distribution et réalisation avec leurs identifiants TMDb (noms latins, ticket #23) ; non enregistré.
	People []Person
}

// Person : une personne chez TMDb.
type Person struct {
	ID   int64
	Name string
}

// EnrichCounts renvoie le nombre de titres avec un id TMDb et le nombre restant à enrichir.
func (s *Store) EnrichCounts(ctx context.Context) (total, pending int, err error) {
	retry := time.Now().Add(-7 * 24 * time.Hour).Unix()
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(enriched_at = 0 OR (description = '' AND enriched_at < ?)), 0)
FROM titles WHERE tmdb_id <> ''`, retry).Scan(&total, &pending)
	return total, pending, err
}

// SetEnriched applique les métadonnées TMDb ; un champ descriptif vide garde la valeur existante.
func (s *Store) SetEnriched(ctx context.Context, id int64, e *Enrichment) error {
	now := time.Now().Unix()
	if e == nil {
		_, err := s.db.ExecContext(ctx, `UPDATE titles SET enriched_at = ? WHERE id = ?`, now, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE titles SET
	description = CASE WHEN ? <> '' THEN ? ELSE description END,
	genres      = CASE WHEN ? <> '' THEN ? ELSE genres END,
	rating      = CASE WHEN ? >= 20 OR rating = 0 THEN ? ELSE rating END,
	votes = ?, tmdb_rating = ?,
	poster      = CASE WHEN poster = '' THEN ? ELSE poster END,
	backdrop    = CASE WHEN ? <> '' THEN ? ELSE backdrop END,
	logo = ?, cast_names = ?, directors = ?, trailer = ?, popularity = ?, tmdb_poster = ?,
	orig_lang   = CASE WHEN ? <> '' THEN ? ELSE orig_lang END,
	runtime     = CASE WHEN ? > 0 THEN ? ELSE runtime END,
	cert_age = ?, cert_at = ?,
	enriched_at = ?
WHERE id = ?`,
		e.Description, e.Description, e.Genres, e.Genres, e.Votes, e.Rating, e.Votes, e.Rating, e.Poster, e.Backdrop, e.Backdrop,
		e.Logo, JoinNames(e.Cast), JoinNames(e.Directors), e.Trailer, e.Popularity, e.Poster, e.Lang, e.Lang, e.Runtime, e.Runtime, e.CertAge, now, now, id)
	return err
}

// Runtime renvoie la durée d'un film chez TMDb, en secondes (0 si inconnue).
func (s *Store) Runtime(ctx context.Context, id int64) (int, error) {
	var min int
	err := s.db.QueryRowContext(ctx, `SELECT runtime FROM titles WHERE id = ?`, id).Scan(&min)
	return min * 60, err
}

// SetTrending remplace le classement « tendance » d'un type (ids TMDb dans l'ordre).
func (s *Store) SetTrending(ctx context.Context, kind string, tmdbIDs []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM trending WHERE tr_kind = ?`, kind); err != nil {
		return err
	}
	for i, id := range tmdbIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO trending (tr_kind, tr_tmdb, tr_rank) VALUES (?, ?, ?)`, kind, id, i+1); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Trending renvoie les titres du catalogue présents dans la tendance TMDb, dans l'ordre, sans doublon de version
// (la plus ancienne fiche d'un même titre TMDb, trouvée par l'index titles_tmdb).
func (s *Store) Trending(ctx context.Context, f Filter, limit int) ([]Title, error) {
	w, args := f.where()
	// Les conditions « tmdb_id <> '' » rendent l'index partiel titles_tmdb utilisable (sinon : une recherche par titre).
	q := `SELECT ` + cols + ` FROM trending JOIN titles ON tr_kind = kind AND tr_tmdb = tmdb_id AND tmdb_id <> ''
WHERE ` + w + ` AND NOT EXISTS (SELECT 1 FROM titles o WHERE o.kind = titles.kind AND o.tmdb_id = titles.tmdb_id AND o.tmdb_id <> '' AND o.id < titles.id)
ORDER BY tr_rank LIMIT ?`
	return s.query(ctx, q, append(args, limit)...)
}

// Tech renvoie la fiche technique mise en cache d'un titre (JSON brut, vide si jamais récupérée).
func (s *Store) Tech(ctx context.Context, id int64) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT tech FROM titles WHERE id = ?`, id).Scan(&v)
	return v, err
}

func (s *Store) SetTech(ctx context.Context, id int64, tech string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE titles SET tech = ? WHERE id = ?`, tech, id)
	return err
}

// Episodes renvoie la liste d'épisodes d'une série en cache (JSON) et sa date d'enregistrement.
func (s *Store) Episodes(ctx context.Context, id int64) (string, time.Time, error) {
	var v string
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT episodes, episodes_at FROM titles WHERE id = ?`, id).Scan(&v, &at)
	if err != nil || at == 0 {
		return v, time.Time{}, err
	}
	return v, time.Unix(at, 0), nil
}

// Sources renvoie les sources d'un film en cache (JSON) et leur date d'enregistrement.
func (s *Store) Sources(ctx context.Context, id int64) (string, time.Time, error) {
	var v string
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT sources, sources_at FROM titles WHERE id = ?`, id).Scan(&v, &at)
	if err != nil || at == 0 {
		return v, time.Time{}, err
	}
	return v, time.Unix(at, 0), nil
}

func (s *Store) SetSources(ctx context.Context, id int64, sources string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE titles SET sources = ?, sources_at = ? WHERE id = ?`, sources, at.Unix(), id)
	return err
}

func (s *Store) SetEpisodes(ctx context.Context, id int64, episodes string, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE titles SET episodes = ?, episodes_at = ? WHERE id = ?`, episodes, at.Unix(), id); err != nil {
		return err
	}
	// Positions d'épisodes mises de côté au changement de compte : rattachées dès que leur série est connue.
	var pending int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM progress_pending WHERE season <> 0 OR number <> 0`).Scan(&pending); err == nil && pending > 0 {
		_, err = s.RelinkProgress(ctx)
		return err
	}
	return nil
}
