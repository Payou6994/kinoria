package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/bits"
	"time"
)

// Audio measures of episodes, taken second by second while they play (ticket #297): one small vector per second,
// stored one row per minute of episode. The schema number and the vector size are those of the code that measures.
const episodeMeasuresSchema = `CREATE TABLE IF NOT EXISTS episode_measures (
	stream_uuid TEXT    NOT NULL,
	schema      INTEGER NOT NULL,
	minute      INTEGER NOT NULL,
	title_id    INTEGER NOT NULL,
	container   TEXT    NOT NULL,
	mask        INTEGER NOT NULL,   -- bit i set: second minute*60+i is measured
	data        BLOB    NOT NULL,   -- 60 vectors, zeros where not measured
	heard_at    INTEGER NOT NULL,
	PRIMARY KEY (stream_uuid, schema, minute)
);
CREATE INDEX IF NOT EXISTS episode_measures_census ON episode_measures (schema, container, stream_uuid, mask)`

// Census of the measures of a schema: read every few seconds by an open administration page, from the index alone (the
// rows hold 3 kB each).
const (
	censusHeard   = `SELECT container, COUNT(DISTINCT stream_uuid) FROM episode_measures WHERE schema = ? GROUP BY container`
	censusSeconds = `SELECT mask FROM episode_measures WHERE schema = ?`
)

// SaveMeasures records the vectors (size bytes each) of the seconds from, from+1... of an episode's file, in its
// container ("mkv" or "other"). A second already measured is replaced, the others are kept.
func (s *Store) SaveMeasures(ctx context.Context, uuid string, titleID int64, schema, size int, container string, from int, vectors []byte) error {
	if size < 1 || from < 0 || len(vectors)%size != 0 {
		return fmt.Errorf("invalid measures: %d bytes of %d-byte vectors from second %d", len(vectors), size, from)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no effect after Commit
	now := time.Now().Unix()
	for second := from; len(vectors) > 0; {
		minute, first := second/60, second%60
		n := min(60-first, len(vectors)/size)
		var mask int64
		var data []byte
		err := tx.QueryRowContext(ctx, `SELECT mask, data FROM episode_measures WHERE stream_uuid = ? AND schema = ? AND minute = ?`,
			uuid, schema, minute).Scan(&mask, &data)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// Another length: discarded. A change of vector size needs a new schema number, or it would lose the measures.
		if len(data) != 60*size {
			mask, data = 0, make([]byte, 60*size)
		}
		copy(data[first*size:], vectors[:n*size])
		for i := range n {
			mask |= 1 << (first + i)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO episode_measures
(stream_uuid, schema, minute, title_id, container, mask, data, heard_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			uuid, schema, minute, titleID, container, mask, data, now); err != nil {
			return err
		}
		second, vectors = second+n, vectors[n*size:]
	}
	return tx.Commit()
}

// Measures returns the track of an episode's file from second 0 to the last one measured: size bytes per second in
// vectors (zeros where not measured), have[i] telling whether second i was.
func (s *Store) Measures(ctx context.Context, uuid string, schema, size int) (vectors []byte, have []bool, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT minute, mask, data FROM episode_measures
WHERE stream_uuid = ? AND schema = ? ORDER BY minute`, uuid, schema)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var minute int
		var mask int64
		var data []byte
		if err := rows.Scan(&minute, &mask, &data); err != nil {
			return nil, nil, err
		}
		if mask == 0 || len(data) != 60*size {
			continue
		}
		start, end := minute*60, minute*60+bits.Len64(uint64(mask)) // #nosec G115 -- a bit pattern, not a number
		have = append(have, make([]bool, end-len(have))...)
		vectors = append(vectors, make([]byte, end*size-len(vectors))...)
		copy(vectors[start*size:], data)
		for second := start; second < end; second++ {
			have[second] = mask&(1<<(second-start)) != 0
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return vectors, have, nil
}

// PurgeMeasures deletes the measures of any other schema than the given one.
func (s *Store) PurgeMeasures(ctx context.Context, schema int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM episode_measures WHERE schema <> ?`, schema)
	return err
}

// CreditsCensus counts what is known about episodes' credits (administration).
type CreditsCensus struct {
	Markers                          map[string]int // episodes with markers, by source
	SeasonsLearned, SeasonsChaptered int
	Heard                            map[string]int // episodes measured, by container
	HeardSeconds                     int64          // seconds measured, all episodes together
}

// CreditsCensus returns the census; the measures counted are those of the given schema.
func (s *Store) CreditsCensus(ctx context.Context, schema int) (CreditsCensus, error) {
	var c CreditsCensus
	var err error
	if c.Markers, err = s.countBy(ctx, `SELECT source, COUNT(*) FROM episode_markers GROUP BY source`); err != nil {
		return CreditsCensus{}, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(CASE WHEN chaptered = 1 THEN 1 END) FROM credits_seasons`).
		Scan(&c.SeasonsLearned, &c.SeasonsChaptered); err != nil {
		return CreditsCensus{}, err
	}
	if c.Heard, err = s.countBy(ctx, censusHeard, schema); err != nil {
		return CreditsCensus{}, err
	}
	// SQLite cannot count the bits of a mask: done here.
	rows, err := s.db.QueryContext(ctx, censusSeconds, schema)
	if err != nil {
		return CreditsCensus{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var mask int64
		if err := rows.Scan(&mask); err != nil {
			return CreditsCensus{}, err
		}
		c.HeardSeconds += int64(bits.OnesCount64(uint64(mask))) // #nosec G115 -- a bit pattern, not a number
	}
	if err := rows.Err(); err != nil {
		return CreditsCensus{}, err
	}
	return c, nil
}

// countBy runs a query returning (key, count) rows.
func (s *Store) countBy(ctx context.Context, query string, args ...any) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			return nil, err
		}
		out[key] = n
	}
	return out, rows.Err()
}
