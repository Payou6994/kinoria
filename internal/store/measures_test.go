package store

import (
	"bytes"
	"context"
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestSaveMeasuresRoundTrip(t *testing.T) {
	// seconds 58..62 of episode "e1" (size 3): two minute rows.
	st := newTestStore(t)
	ctx := context.Background()
	in := []byte{1, 1, 1, 2, 2, 2, 3, 3, 3, 4, 4, 4, 5, 5, 5}
	if err := st.SaveMeasures(ctx, "e1", 7, 1, 3, "mkv", 58, in); err != nil {
		t.Fatal(err)
	}
	v, have, err := st.Measures(ctx, "e1", 1, 3)
	if err != nil || len(have) != 63 || len(v) != 63*3 {
		t.Fatalf("%d %d %v", len(have), len(v), err)
	}
	if have[57] || !have[58] || !have[62] || !bytes.Equal(v[58*3:], in) {
		t.Fatalf("have %v", have[55:])
	}
}

func TestSaveMeasuresMerges(t *testing.T) {
	// seconds 10..11 saved, then 11..12: 10 kept, 11 replaced, 12 added.
	st := newTestStore(t)
	ctx := context.Background()
	if err := st.SaveMeasures(ctx, "e1", 7, 1, 1, "mkv", 10, []byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMeasures(ctx, "e1", 7, 1, 1, "mkv", 11, []byte{9, 3}); err != nil {
		t.Fatal(err)
	}
	v, have, err := st.Measures(ctx, "e1", 1, 1)
	if err != nil || len(have) != 13 {
		t.Fatalf("%d %v", len(have), err)
	}
	if !bytes.Equal(v[10:13], []byte{1, 9, 3}) || have[9] || !have[12] {
		t.Fatalf("%v", v[9:])
	}
}

// Whole minutes never heard, between two that were: zeros, told apart from what was measured.
func TestMeasuresWithGap(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	for second, v := range map[int]byte{0: 7, 200: 9} {
		if err := st.SaveMeasures(ctx, "e1", 7, 1, 2, "mkv", second, []byte{v, v}); err != nil {
			t.Fatal(err)
		}
	}
	v, have, err := st.Measures(ctx, "e1", 1, 2)
	if err != nil || len(have) != 201 || len(v) != 201*2 {
		t.Fatalf("%d seconds, %d bytes, %v", len(have), len(v), err)
	}
	for second, h := range have {
		want := map[int]byte{0: 7, 200: 9}[second]
		if h != (want != 0) || v[2*second] != want || v[2*second+1] != want {
			t.Fatalf("second %d: %v %v", second, h, v[2*second:2*second+2])
		}
	}
}

// The administration polls the census: neither query reads the table.
func TestCensusReadsIndexOnly(t *testing.T) {
	st := newTestStore(t)
	for _, q := range []string{censusHeard, censusSeconds} {
		rows, err := st.db.Query("EXPLAIN QUERY PLAN "+q, 1)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		if len(plan) == 0 || !strings.Contains(plan[0], "USING COVERING INDEX episode_measures_census") {
			t.Fatalf("%s: %q", q, plan)
		}
	}
}

func TestMeasuresRejectsWrongSize(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	for name, c := range map[string]struct {
		size, from int
		vectors    []byte
	}{
		"partial vector": {size: 3, from: 0, vectors: []byte{1, 2, 3, 4}},
		"negative from":  {size: 1, from: -1, vectors: []byte{1}},
		"size below one": {size: 0, from: 0, vectors: []byte{1}},
	} {
		if err := st.SaveMeasures(ctx, "e1", 7, 1, c.size, "mkv", c.from, c.vectors); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	var rows int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM episode_measures`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("%d rows written, %v", rows, err)
	}
}

func TestPurgeMeasuresKeepsCurrentSchema(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	for _, schema := range []int{1, 2} {
		if err := st.SaveMeasures(ctx, "e1", 7, schema, 1, "mkv", 0, []byte{byte(schema)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PurgeMeasures(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if _, have, err := st.Measures(ctx, "e1", 1, 1); err != nil || len(have) != 0 {
		t.Fatalf("schema 1 left: %v, %v", have, err)
	}
	if v, _, err := st.Measures(ctx, "e1", 2, 1); err != nil || !bytes.Equal(v, []byte{2}) {
		t.Fatalf("schema 2: %v, %v", v, err)
	}
}

func TestCreditsCensus(t *testing.T) {
	// two episodes heard in mkv, one in other, 3 markers: 2 "chapters", 1 "audio"; one season chaptered of two.
	st := newTestStore(t)
	ctx := context.Background()
	for _, e := range []struct {
		uuid, container   string
		schema, from, sec int
	}{
		{"e1", "mkv", 1, 59, 2},   // two minute rows, one episode
		{"e2", "mkv", 1, 0, 3},    //
		{"e3", "other", 1, 10, 1}, //
		{"old", "mkv", 2, 0, 4},   // another schema: not counted
	} {
		if err := st.SaveMeasures(ctx, e.uuid, 7, e.schema, 1, e.container, e.from, make([]byte, e.sec)); err != nil {
			t.Fatal(err)
		}
	}
	for uuid, source := range map[string]string{"e1": "chapters", "e2": "chapters", "e3": "audio"} {
		if err := st.SetEpisodeMarkers(ctx, uuid, Markers{IntroStart: -1, IntroEnd: -1, CreditsStart: 1500, Source: source}); err != nil {
			t.Fatal(err)
		}
	}
	for season, chaptered := range map[int]bool{1: true, 2: false} {
		if err := st.SaveCreditsSeason(ctx, CreditsSeason{TitleID: 7, Season: season, Chaptered: chaptered}); err != nil {
			t.Fatal(err)
		}
	}

	c, err := st.CreditsCensus(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(c.Markers, map[string]int{"chapters": 2, "audio": 1}) || c.SeasonsLearned != 2 || c.SeasonsChaptered != 1 ||
		!maps.Equal(c.Heard, map[string]int{"mkv": 2, "other": 1}) || c.HeardSeconds != 6 {
		t.Fatalf("%+v", c)
	}
}
