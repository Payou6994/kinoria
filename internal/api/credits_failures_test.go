package api

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"testing"

	"kinoria/internal/play"
	"kinoria/internal/source"
)

// fakeEar plays 1500 s episodes whose end credits, from 1320 s, have the same music. fail is the number of the listening
// that the provider refuses, short the one it cuts halfway (from 1; 0: none); down refuses everything.
type fakeEar struct {
	calls, fail, short int
	down               bool
}

const earDuration, earCredits = 1500.0, 1320.0

func (f *fakeEar) ProbeFile(context.Context, source.Source, source.Ref) (string, error) {
	if f.down {
		return "", errors.New("refused")
	}
	return "format|duration=1500\n", nil
}

func (f *fakeEar) ListenPart(_ context.Context, _ source.Source, t source.Ref, start, seconds float64, _ bool) (play.Fingerprints, []play.Span, error) {
	f.calls++
	var fp play.Fingerprints
	if f.down || f.calls == f.fail {
		return fp, nil, errors.New("refused")
	}
	seconds = min(seconds, earDuration-start)
	if f.calls == f.short {
		seconds /= 2
	}
	own := int64(len(t.ID))
	for _, c := range t.ID {
		own = own*31 + int64(c)
	}
	first := int(math.Round(start / play.FingerprintHop))
	for k := range fp {
		for i := range int(seconds / play.FingerprintHop) {
			seed := own<<20 + int64(first+i)
			if at := first + i - int(earCredits/play.FingerprintHop); at >= 0 {
				seed = int64(at)
			}
			fp[k] = append(fp[k], rand.New(rand.NewSource(seed)).Uint32()) // #nosec G404 -- test data
		}
	}
	return fp, nil, nil
}

func learnOnce(t *testing.T, ear *fakeEar) (f *probeFixture, title int64, did bool) {
	t.Helper()
	f = newProbeFixture(t)
	f.s.ear = ear
	title = titleID(t, f.st, "Série Test")
	f.s.learning.enqueue(title)
	return f, title, f.s.learnNext(context.Background())
}

func (f *probeFixture) learnedCount(t *testing.T, title int64) int {
	t.Helper()
	m, err := f.st.LearnedEpisodes(context.Background(), title)
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

func TestLearnSeasonFromSharedMusic(t *testing.T) {
	f, title, did := learnOnce(t, &fakeEar{})
	if !did || f.learnedCount(t, title) != 2 {
		t.Fatalf("learned: %v, %d episodes", did, f.learnedCount(t, title))
	}
	for _, uuid := range []string{"9001", "9002"} {
		m, err := f.st.EpisodeMarkers(context.Background(), uuid)
		if err != nil || math.Abs(m.CreditsStart-earCredits) > 2 {
			t.Fatalf("episode %s: %+v, %v; want credits at %v", uuid, m, err, earCredits)
		}
	}
}

// A provider that refuses, or cuts a listening short, teaches nothing: nothing is recorded, and the episode is tried
// again later. The season used to be saved as « no credits » for good, or with credits a minute off.
func TestLearnNothingFromFailures(t *testing.T) {
	for name, ear := range map[string]*fakeEar{
		"provider down":       {down: true},
		"one refusal":         {fail: 3},
		"one refusal, later":  {fail: 7},
		"cut in the middle":   {short: 1},
		"cut before the tail": {short: 7},
	} {
		t.Run(name, func(t *testing.T) {
			f, title, did := learnOnce(t, ear)
			ctx := context.Background()
			if ref, err := f.st.CreditsSeason(ctx, title, 1); did || err != nil || ref != nil || f.learnedCount(t, title) != 0 {
				t.Fatalf("recorded after a failure: did %v, season %+v, %d episodes, %v", did, ref, f.learnedCount(t, title), err)
			}
			// Not insisted upon: the other episode alone has nothing to be compared with, and is not given up on.
			calls := ear.calls
			if f.s.learnNext(ctx) || ear.calls != calls || f.learnedCount(t, title) != 0 {
				t.Fatalf("tried again at once, or given up on: %d calls, %d episodes", ear.calls-calls, f.learnedCount(t, title))
			}
			// « Learn now », once the provider is back.
			*ear = fakeEar{}
			f.s.learning.enqueue(title)
			if !f.s.learnNext(ctx) || f.learnedCount(t, title) != 2 {
				t.Fatal("not learned once the provider is back")
			}
		})
	}
}
