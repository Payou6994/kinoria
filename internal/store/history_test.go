package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	t0 := time.Now().Add(-3 * time.Hour).Unix()
	add := func(key, user string, uid int64, kind string, id int64, name string, start, end int64) {
		t.Helper()
		if err := st.AddHistory(ctx, HistoryEntry{Key: key, UserID: uid, Username: user, Kind: kind, TitleID: id, Name: name, StartedAt: start, EndedAt: end}); err != nil {
			t.Fatal(err)
		}
	}
	add("1:movie:10", "jeremy", 1, "movie", 10, "Inception", t0, t0+1200)
	add("1:movie:10", "jeremy", 1, "movie", 10, "Inception", t0+1230, t0+3000) // resumed after 30 s: same row
	add("2:movie:10", "maman", 2, "movie", 10, "Inception", t0, t0+1200)
	add("2:live:5", "maman", 2, "live", 5, "TF1", t0+4000, t0+7600)
	add("1:movie:11", "jeremy", 1, "movie", 11, "Court", t0, t0+20) // less than one minute: not ranked

	all, _ := st.History(ctx, 0, 50)
	if len(all) != 4 {
		t.Fatalf("history: %d rows", len(all))
	}
	mine, _ := st.History(ctx, 1, 50)
	if len(mine) != 2 {
		t.Fatalf("jeremy's history: %+v", mine)
	}
	for _, e := range mine {
		if e.TitleID == 10 && e.Seconds != 1200+1770 {
			t.Errorf("merged resume: %+v", e)
		}
	}
	top, _ := st.TopWatched(ctx, time.Now().Add(-24*time.Hour), 10)
	if len(top) != 2 || top[0].Name != "Inception" || top[0].Viewers != 2 || top[0].Plays != 2 || top[1].Name != "TF1" {
		t.Fatalf("ranking: %+v", top)
	}
}
