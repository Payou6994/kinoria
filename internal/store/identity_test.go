package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// identityFixture: a store with one profile, and a sync of films or series given as groups.
func identityFixture(t *testing.T) (*Store, int64, func(kind string, at time.Time, groups ...Group)) {
	t.Helper()
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	u, err := st.Setup(ctx, "admin", "motdepasse1")
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := st.Profiles(ctx, u.ID)
	lo, hi := KeyRange(1)
	return st, ps[0].ID, func(kind string, at time.Time, groups ...Group) {
		t.Helper()
		if err := st.UpsertGroups(ctx, groups, at); err != nil {
			t.Fatal(err)
		}
		if _, err := st.PurgeSourceStreams(ctx, kind, lo, hi, at); err != nil {
			t.Fatal(err)
		}
		if _, err := st.RelinkMyList(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := st.RelinkProgress(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func pub(kind string, key int64, ident, name, tmdb string, year int) Group {
	return Group{Title: Title{Kind: kind, SourceID: key, Ident: ident, Name: name, TMDBID: tmdb, Year: year},
		Streams: []Stream{{Kind: kind, Key: key, Name: name}}}
}

func (s *Store) kept(t *testing.T, profile int64, name string) (position, listed int) {
	t.Helper()
	_ = s.db.QueryRow(`SELECT coalesce(max(p.position_s), 0) FROM progress p JOIN titles t ON t.id = p.title_id
		WHERE p.profile_id = ? AND t.name = ?`, profile, name).Scan(&position)
	_ = s.db.QueryRow(`SELECT count(*) FROM mylist m JOIN titles t ON t.id = m.title_id
		WHERE m.profile_id = ? AND t.name = ?`, profile, name).Scan(&listed)
	return position, listed
}

// The provider completes a film (TMDb ID, year), or drops it for one sync: its position and its place in My List stay.
// They were deleted with the title's old identity.
func TestUserDataSurvivesIdentityChange(t *testing.T) {
	ctx := context.Background()
	before := pub("movie", 10, "name:heat", "Heat", "", 0)
	other := pub("movie", 11, "name:alien", "Alien", "", 0)
	existing := pub("movie", 12, "tmdb:949", "Heat", "949", 1995)
	both := existing
	both.Title.SourceID = 10
	both.Streams = append([]Stream{{Kind: "movie", Key: 10, Name: "Heat"}}, existing.Streams...)
	for name, syncs := range map[string][][]Group{
		"TMDb ID added":        {{before, other}, {pub("movie", 10, "tmdb:949", "Heat", "949", 0), other}},
		"year added":           {{before, other}, {pub("movie", 10, "name:heat:1995", "Heat", "", 1995), other}},
		"absent for one sync":  {{before, other}, {other}, {before, other}},
		"joins another record": {{before, existing}, {both}},
	} {
		t.Run(name, func(t *testing.T) {
			st, pid, sync := identityFixture(t)
			at := time.Now().Add(-time.Hour)
			sync("movie", at, syncs[0]...)
			var id int64
			if err := st.db.QueryRow(`SELECT title_id FROM streams WHERE stream_key = 10`).Scan(&id); err != nil {
				t.Fatal(err)
			}
			if err := st.SaveProgress(ctx, pid, id, "", 3000, 6000); err != nil {
				t.Fatal(err)
			}
			if _, err := st.db.Exec(`INSERT INTO mylist (profile_id, title_id, added_at) VALUES (?, ?, 1)`, pid, id); err != nil {
				t.Fatal(err)
			}
			for i, groups := range syncs[1:] {
				sync("movie", at.Add(time.Duration(i+1)*time.Minute), groups...)
			}
			if pos, listed := st.kept(t, pid, "Heat"); pos != 3000 || listed != 1 {
				t.Fatalf("position %d, in My List %d; want 3000 and 1", pos, listed)
			}
		})
	}
}

// A provider that gives a film's number to an unrelated one does not hand it the position.
func TestReusedStreamKeyKeepsUserDataApart(t *testing.T) {
	ctx := context.Background()
	st, pid, sync := identityFixture(t)
	at := time.Now().Add(-time.Hour)
	sync("movie", at, pub("movie", 10, "name:heat", "Heat", "", 0))
	var id int64
	_ = st.db.QueryRow(`SELECT id FROM titles`).Scan(&id)
	if err := st.SaveProgress(ctx, pid, id, "", 3000, 6000); err != nil {
		t.Fatal(err)
	}
	sync("movie", at.Add(time.Minute), pub("movie", 10, "name:alien", "Alien", "", 0))
	if pos, _ := st.kept(t, pid, "Alien"); pos != 0 {
		t.Fatalf("Alien got the position of Heat: %d", pos)
	}
}

// Categories excluded for a while, then shown again: what was started is found again.
func TestUserDataSurvivesExclusion(t *testing.T) {
	ctx := context.Background()
	st, pid, sync := identityFixture(t)
	at := time.Now().Add(-time.Hour)
	heat := pub("movie", 10, "name:heat", "Heat", "", 0)
	sync("movie", at, heat)
	var id int64
	_ = st.db.QueryRow(`SELECT id FROM titles`).Scan(&id)
	if err := st.SaveProgress(ctx, pid, id, "", 3000, 6000); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DropStreams(ctx, "movie", []int64{10}); err != nil {
		t.Fatal(err)
	}
	sync("movie", at.Add(time.Minute), heat)
	if pos, _ := st.kept(t, pid, "Heat"); pos != 3000 {
		t.Fatalf("position lost: %d", pos)
	}
}

// The provider's numbers of a series' episodes change: positions and "new" marks follow season and number.
func TestRemapEpisodes(t *testing.T) {
	ctx := context.Background()
	st, pid, sync := identityFixture(t)
	sync("series", time.Now(), pub("series", 500, "name:lost", "Lost", "", 0))
	var id int64
	_ = st.db.QueryRow(`SELECT id FROM titles`).Scan(&id)
	if err := st.SaveProgress(ctx, pid, id, "501", 600, 2400); err != nil {
		t.Fatal(err)
	}
	if err := st.AddNewEpisodes(ctx, id, []int64{502}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.RemapEpisodes(ctx, id, map[int64]int64{501: 9001, 502: 9002}); err != nil {
		t.Fatal(err)
	}
	var key string
	var fresh int64
	_ = st.db.QueryRow(`SELECT episode_key FROM progress WHERE title_id = ? AND position_s = 600`, id).Scan(&key)
	_ = st.db.QueryRow(`SELECT episode_id FROM new_episodes WHERE title_id = ?`, id).Scan(&fresh)
	if key != "9001" || fresh != 9002 {
		t.Fatalf("position on %q, new episode %d; want 9001 and 9002", key, fresh)
	}
}
