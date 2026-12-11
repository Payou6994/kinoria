package api

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"kinoria/internal/store"
)

func ev(profile int64, kind string, at, target float64, ago time.Duration) store.CreditsEvent {
	return store.CreditsEvent{UUID: "e1", TitleID: 7, Season: 1, ProfileID: profile, Kind: kind, At: at, Target: target,
		Duration: 1600, Created: time.Now().Add(-ago)}
}

func TestReadViewing(t *testing.T) {
	v := readViewing([]store.CreditsEvent{
		ev(1, store.EventSeek, 12, 70, 0),     // jumped over the opening credits
		ev(1, store.EventSeek, 900, 870, 0),   // a step back: nothing to say
		ev(1, store.EventLeave, 1530, -1, 0),  // left during the end credits
		ev(1, store.EventLeave, 1598, -1, 0),  // a later leave does not move the earliest
		ev(1, store.EventSeek, 1540, 1590, 0), // jumped to the end, later than the leave
	})
	if v.introStart != 12 || v.introEnd != 70 || v.credits != 1530 {
		t.Fatalf("got %+v", v)
	}
	if v := readViewing([]store.CreditsEvent{ev(1, store.EventLeave, 1598, -1, 0)}); v.credits != -1 {
		t.Fatalf("watched to the end says nothing: %+v", v)
	}
	if v := readViewing([]store.CreditsEvent{ev(1, store.EventSeek, 300, 900, 0)}); v.introStart != -1 {
		t.Fatalf("a ten-minute jump is not the opening credits: %+v", v)
	}
}

func TestAgreed(t *testing.T) {
	if _, ok := agreed([]float64{1530}); ok {
		t.Fatal("one viewing is not enough")
	}
	if v, ok := agreed([]float64{1530, 1536, 1400}); !ok || v != 1536 {
		t.Fatalf("two agreeing out of three: %v %v", v, ok)
	}
	if _, ok := agreed([]float64{1530, 1400, 1300, 1200}); ok {
		t.Fatal("viewings that disagree")
	}
}

func TestSeasonGap(t *testing.T) {
	if g := seasonGap([]float64{-25, -24, -27, 3}); g != -25 {
		t.Fatalf("three episodes 25 s early: %v", g)
	}
	if g := seasonGap([]float64{-25, -24}); g != 0 {
		t.Fatalf("two episodes are not enough: %v", g)
	}
	if g := seasonGap([]float64{2, 3, 1}); g != 0 {
		t.Fatalf("a small gap is left alone: %v", g)
	}
}

// Two viewings leaving 60 s before the learned end credits correct the episode; three episodes doing so move the
// season's other learned episodes; an episode read from its chapters is left alone.
func TestCorrectFromUsage(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Server{st: st}
	_ = st.SaveCreditsSeason(ctx, store.CreditsSeason{TitleID: 7, Season: 1})
	for _, u := range []string{"e1", "e2", "e3", "e4"} {
		_ = st.SetEpisodeMarkers(ctx, u, store.Markers{IntroStart: 10, IntroEnd: 50, CreditsStart: 1500, Source: store.MarkersLearned})
		_ = st.MarkEpisodeLearned(ctx, u, 7, 1, 50, 1500)
	}
	_ = st.SetEpisodeMarkers(ctx, "e5", store.Markers{IntroStart: -1, IntroEnd: -1, CreditsStart: 1480, Source: "chapters"})
	_ = st.MarkEpisodeLearned(ctx, "e5", 7, 1, -1, 1480)

	for _, u := range []string{"e1", "e2", "e3"} {
		for p := int64(1); p <= 2; p++ {
			e := store.CreditsEvent{UUID: u, TitleID: 7, Season: 1, ProfileID: p, Kind: store.EventLeave, At: 1440 + float64(p),
				Duration: 1600}
			if err := st.AddCreditsEvent(ctx, e); err != nil {
				t.Fatal(err)
			}
		}
		s.correctFromUsage(ctx, 7, 1, u)
	}
	if m, _ := st.EpisodeMarkers(ctx, "e1"); m.CreditsStart != 1442 || m.Source != store.MarkersWatched || m.IntroEnd != 50 {
		t.Fatalf("watched episode: %+v", m)
	}
	if m, _ := st.EpisodeMarkers(ctx, "e4"); m.CreditsStart != 1442 || m.Source != store.MarkersLearned || m.IntroEnd != 50 {
		t.Fatalf("season gap on an episode nobody watched: %+v", m)
	}
	if m, _ := st.EpisodeMarkers(ctx, "e5"); m.CreditsStart != 1480 {
		t.Fatalf("chapters left alone: %+v", m)
	}
	if o := st.SeasonOffsetsOf(ctx, 7, 1); o.Credits != -58 {
		t.Fatalf("season offsets: %+v", o)
	}
	// A new learning of the season keeps what was watched.
	_ = st.SetEpisodeMarkers(ctx, "e1", store.Markers{IntroStart: 10, IntroEnd: 50, CreditsStart: 1500, Source: store.MarkersLearned})
	if m, _ := st.EpisodeMarkers(ctx, "e1"); m.CreditsStart != 1442 {
		t.Fatalf("learning replaced what was watched: %+v", m)
	}
}
