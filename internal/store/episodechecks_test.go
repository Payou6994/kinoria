package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestEpisodeChecksRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	at := time.Unix(1_800_000_000, 0)
	if err := st.SetEpisodeCheck(ctx, "101", `{"width":1920}`, at); err != nil {
		t.Fatal(err)
	}
	if err := st.SetEpisodeCheck(ctx, "102", `{"width":3840}`, at); err != nil {
		t.Fatal(err)
	}
	got, err := st.EpisodeChecks(ctx, []string{"101", "102", "103"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["101"] != `{"width":1920}` || got["102"] != `{"width":3840}` {
		t.Fatalf("checks: %v", got)
	}
	if err := st.SetEpisodeCheck(ctx, "101", `{"width":1280}`, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.EpisodeChecks(ctx, []string{"101"}); got["101"] != `{"width":1280}` {
		t.Fatalf("not overwritten: %v", got)
	}
	if got, err = st.EpisodeChecks(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
}
