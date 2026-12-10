package store

import (
	"context"
	"path/filepath"
	"testing"
)

// What was heard while watching never replaces what was learned ahead or read in the chapters; the reverse is true.
func TestMarkersRank(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	_ = st.SetEpisodeMarkers(ctx, "a", Markers{IntroStart: 10, IntroEnd: 40, CreditsStart: 1500, Source: MarkersLearned})
	_ = st.SetEpisodeMarkers(ctx, "a", Markers{IntroStart: 12, IntroEnd: 42, CreditsStart: 1580, Source: "audio"})
	if got, _ := st.EpisodeMarkers(ctx, "a"); got.IntroStart != 10 || got.CreditsStart != 1500 || got.Source != MarkersLearned {
		t.Fatalf("the audio heard replaced what was learned: %+v", got)
	}

	_ = st.SetEpisodeMarkers(ctx, "b", Markers{IntroStart: -1, IntroEnd: -1, CreditsStart: 1580, Source: "audio"})
	_ = st.SetEpisodeMarkers(ctx, "b", Markers{IntroStart: 12, IntroEnd: 42, CreditsStart: 1500, Source: MarkersLearned})
	if got, _ := st.EpisodeMarkers(ctx, "b"); got.IntroStart != 12 || got.CreditsStart != 1500 || got.Source != MarkersLearned {
		t.Fatalf("what was learned did not replace the audio heard: %+v", got)
	}

	_ = st.SetEpisodeMarkers(ctx, "c", Markers{IntroStart: 5, IntroEnd: 30, CreditsStart: -1, Source: "audio"})
	_ = st.SetEpisodeMarkers(ctx, "c", Markers{IntroStart: -1, IntroEnd: -1, CreditsStart: 1400, Source: "audio"})
	if got, _ := st.EpisodeMarkers(ctx, "c"); got.IntroStart != 5 || got.CreditsStart != 1400 {
		t.Fatalf("a missing marker erased a known one: %+v", got)
	}
}
