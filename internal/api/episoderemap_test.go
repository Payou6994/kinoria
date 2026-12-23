package api

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"testing"
	"time"

	"kinoria/internal/source"
)

// renumberedSource answers a fixed episode list.
type renumberedSource struct {
	source.Source
	eps []source.Episode
}

func (e renumberedSource) Episodes(context.Context, int64) ([]source.Episode, error) {
	return slices.Clone(e.eps), nil
}

// The provider publishes a series again under other episode numbers: the positions follow (season, number), and only
// the episode that was not in the list before is new. Every episode used to look new, and the series left « Reprendre ».
func TestEpisodesRenumberedByProvider(t *testing.T) {
	ctx := context.Background()
	f := newProbeFixture(t)
	id := titleID(t, f.st, "Série Test")
	u, err := f.st.Setup(ctx, "admin", "motdepasse1")
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := f.st.Profiles(ctx, u.ID)
	pid := ps[0].ID
	old := []source.Episode{{ID: 1, Season: 1, Number: 1}, {ID: 2, Season: 1, Number: 2}}
	raw, _ := json.Marshal(old)
	if err := f.st.SetEpisodes(ctx, id, string(raw), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SaveProgress(ctx, pid, id, "2", 600, 2400); err != nil {
		t.Fatal(err)
	}
	title, err := f.st.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	src := renumberedSource{eps: []source.Episode{{ID: 71, Season: 1, Number: 1}, {ID: 72, Season: 1, Number: 2}, {ID: 73, Season: 1, Number: 3}}}
	if _, err := f.s.fetchEpisodes(ctx, title, src, old); err != nil {
		t.Fatal(err)
	}
	fresh, err := f.st.NewEpisodes(ctx, pid, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh) != 1 || fresh[0].Episode != 73 {
		t.Errorf("new episodes: %+v, want 73 only", fresh)
	}
	latest, err := f.st.LatestProgress(ctx, pid, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(latest) != 1 || latest[0].Episode != strconv.Itoa(72) || latest[0].Position != 600 {
		t.Errorf("position: %+v, want 600 on episode 72", latest)
	}
}

func TestRenumberedEpisodes(t *testing.T) {
	ep := func(id int64, season, number int) source.Episode {
		return source.Episode{ID: id, Season: season, Number: number}
	}
	got := renumberedEpisodes(
		[]source.Episode{ep(1, 1, 1), ep(2, 1, 2), ep(3, 1, 3), ep(4, 0, 0), ep(5, 2, 1)},
		// 1 stays; 2 becomes 12; 3 is gone; without a number, nothing to go by; two candidates for S02E01.
		[]source.Episode{ep(1, 1, 1), ep(12, 1, 2), ep(14, 0, 0), ep(15, 2, 1), ep(16, 2, 1)})
	if len(got) != 1 || got[2] != 12 {
		t.Fatalf("got %v, want 2 → 12", got)
	}
}
