package api

import (
	"context"
	"math"
	"math/rand"
	"path/filepath"
	"testing"

	"kinoria/internal/play"
	"kinoria/internal/store"
)

func fingerprint(r *rand.Rand, seconds float64) []uint32 {
	v := make([]uint32, int(seconds/play.FingerprintHop))
	for i := range v {
		v[i] = r.Uint32()
	}
	return v
}

func put(dst []uint32, at float64, src []uint32) {
	copy(dst[int(at/play.FingerprintHop):], src)
}

// Two episodes sharing a 50 s opening (at 62 s and 5 s) and 80 s of end credits running to their end: both get
// their markers, from the audio.
func TestCompareEpisodes(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Server{st: st}
	r := rand.New(rand.NewSource(1))
	opening, credits := fingerprint(r, 50), fingerprint(r, 80)

	aHead, bHead := fingerprint(r, 600), fingerprint(r, 600)
	put(aHead, 62, opening)
	put(bHead, 5, opening)
	aTail, bTail := fingerprint(r, 600), fingerprint(r, 600)
	put(aTail, 520, credits) // tail of a 45 min episode: starts at 2100 s, credits at 2620 s
	put(bTail, 520, credits)
	b := store.HeardEpisode{UUID: "b", Head: bHead, Tail: bTail, TailStart: 1900}
	a := store.HeardEpisode{UUID: "a", Head: aHead, Tail: aTail, TailStart: 2100}
	s.compareEpisodes(ctx, a, []store.HeardEpisode{b})

	near := func(got, want float64) bool { return math.Abs(got-want) < 1 }
	ma, _ := st.EpisodeMarkers(ctx, "a")
	mb, _ := st.EpisodeMarkers(ctx, "b")
	if !near(ma.IntroStart, 62) || !near(ma.IntroEnd, 112) || !near(ma.CreditsStart, 2620) || ma.Source != "audio" {
		t.Fatalf("episode a: %+v", ma)
	}
	if !near(mb.IntroStart, 5) || !near(mb.IntroEnd, 55) || !near(mb.CreditsStart, 2420) {
		t.Fatalf("episode b: %+v", mb)
	}
}

// Named chapters win over the audio, and are not replaced by it later.
func TestChapterMarkers(t *testing.T) {
	m, ok := chapterMarkers([]play.Chapter{{Start: 0, End: 30, Title: "Recap"}, {Start: 30, End: 95, Title: "Générique"},
		{Start: 95, End: 2500, Title: "Chapter 3"}, {Start: 2500, End: 2600, Title: "End Credits"}}, 2600)
	if !ok || m.IntroStart != 30 || m.IntroEnd != 95 || m.CreditsStart != 2500 || m.Source != "chapters" {
		t.Fatalf("chapters: %+v %v", m, ok)
	}
	if _, ok := chapterMarkers([]play.Chapter{{Start: 0, End: 600, Title: "Chapter 1"}, {Start: 600, End: 1200, Title: "Chapter 2"}}, 1200); ok {
		t.Fatal("markers read from unnamed chapters")
	}
	// An empty « Credits » chapter at the file's last second is not the end credits.
	if m, _ := chapterMarkers([]play.Chapter{{Start: 0, End: 2692, Title: "Episode"}, {Start: 2692, End: 2692, Title: "Credits"}}, 2692); m.CreditsStart >= 0 {
		t.Fatalf("empty credits chapter taken: %+v", m)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	_ = st.SetEpisodeMarkers(ctx, "x", m)
	_ = st.SetEpisodeMarkers(ctx, "x", store.Markers{IntroStart: 1, IntroEnd: 40, CreditsStart: 2000, Source: "audio"})
	if got, _ := st.EpisodeMarkers(ctx, "x"); got.IntroStart != 30 || got.CreditsStart != 2500 || got.Source != "chapters" {
		t.Fatalf("audio replaced chapters: %+v", got)
	}
}
