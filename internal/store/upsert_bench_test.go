package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A second sync of an unchanged catalogue no longer rewrites the titles (ticket #158); measured here.
func TestResyncUnchangedTitles(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	groups := make([]Group, 5000)
	for i := range groups {
		groups[i] = Group{
			Title:   Title{Kind: "series", Ident: fmt.Sprintf("serie-%d", i), Name: fmt.Sprintf("Série %d", i), SourceID: int64(i + 1), Year: 2020},
			Streams: []Stream{{Key: int64(i + 1), Name: fmt.Sprintf("Série %d", i), Category: "FR"}},
		}
	}
	if err := st.UpsertGroups(ctx, groups, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Heavy rows, like series with their episode list cached.
	big := strings.Repeat(`{"id":1,"title":"Épisode","plot":"Un résumé assez long pour peser."},`, 200)
	if _, err := st.db.Exec(`UPDATE titles SET episodes = ?`, "["+strings.TrimSuffix(big, ",")+"]"); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	if err := st.UpsertGroups(ctx, groups, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	t.Logf("resync of %d unchanged titles: %v", len(groups), time.Since(t0).Round(time.Millisecond))
	var n int
	_ = st.db.QueryRow(`SELECT count(*) FROM titles`).Scan(&n)
	if n != len(groups) {
		t.Fatalf("%d titles", n)
	}
	// A changed title is still updated, and its id kept.
	var before int64
	_ = st.db.QueryRow(`SELECT id FROM titles WHERE ident = 'serie-7'`).Scan(&before)
	groups[7].Title.Name = "Série renommée"
	if err := st.UpsertGroups(ctx, groups, time.Now().Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	var name string
	var after int64
	_ = st.db.QueryRow(`SELECT id, name FROM titles WHERE ident = 'serie-7'`).Scan(&after, &name)
	if name != "Série renommée" || after != before {
		t.Fatalf("changed title: %q, id %d → %d", name, before, after)
	}
}
