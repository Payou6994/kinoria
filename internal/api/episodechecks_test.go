package api

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/catalog"
	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// episodesSource serves a fixed episode list, without sheets.
type episodesSource struct {
	source.Source
	eps []source.Episode
}

func (e *episodesSource) Episodes(context.Context, int64) ([]source.Episode, error) {
	return slices.Clone(e.eps), nil
}

func checkStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

var checkedFile = play.FileInfo{VideoCodec: "h264", Width: 1920, Height: 1080, Duration: 3000}

// A stale cached list of another publication is fetched again: the probed episode keeps its check.
func TestVersionEpisodesKeepsChecks(t *testing.T) {
	ctx := context.Background()
	st := checkStore(t)
	s := &Server{st: st}
	s.fileChecked(source.Ref{Kind: "episode", ID: "102", Container: "mkv"}, checkedFile, 1_500_000_000)
	if err := st.UpsertGroups(ctx, []store.Group{{Title: store.Title{Kind: "series", SourceID: 8, Ident: "s", Name: "S"},
		Streams: []store.Stream{{Kind: "series", Key: 8, Name: "S"}}}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SetStreamEpisodes(ctx, 8, `[{"id":2,"uuid":"102"}]`, time.Now().Add(-2*episodesTTL)); err != nil {
		t.Fatal(err)
	}
	src := &episodesSource{eps: []source.Episode{{ID: 1, UUID: "101"}, {ID: 2, UUID: "102"}}}
	eps, err := s.versionEpisodes(ctx, 8, src)
	if err != nil {
		t.Fatal(err)
	}
	if eps[0].Tech != nil || eps[1].Tech == nil || eps[1].Tech.Checked == 0 || eps[1].Tech.MeasuredBitrate != 4000 {
		t.Fatalf("returned list: %+v", eps)
	}
	raw, _, _ := st.StreamEpisodes(ctx, 8)
	var saved []source.Episode
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || len(saved) != 2 || saved[1].Tech == nil || saved[1].Tech.Checked == 0 {
		t.Fatalf("saved list: %s (%v)", raw, err)
	}
}

// Same for the main publication, through fetchEpisodes.
func TestFetchEpisodesKeepsChecks(t *testing.T) {
	ctx := context.Background()
	st := checkStore(t)
	s := &Server{st: st, app: &app.App{}}
	s.fileChecked(source.Ref{Kind: "episode", ID: "102", Container: "mkv"}, checkedFile, 1_500_000_000)
	if err := st.Upsert(ctx, []store.Title{{Kind: "series", SourceID: 7, Name: "Série Test"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	title, err := st.Get(ctx, titleID(t, st, "Série Test"))
	if err != nil {
		t.Fatal(err)
	}
	src := &episodesSource{eps: []source.Episode{{ID: 1, UUID: "101"}, {ID: 2, UUID: "102"}}}
	eps, err := s.fetchEpisodes(ctx, title, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if eps[1].Tech == nil || eps[1].Tech.Checked == 0 || eps[1].Tech.MeasuredBitrate != 4000 {
		t.Fatalf("returned list: %+v", eps)
	}
	raw, _, _ := st.Episodes(ctx, title.ID)
	var saved []source.Episode
	if err := json.Unmarshal([]byte(raw), &saved); err != nil || saved[1].Tech == nil || saved[1].Tech.Checked == 0 {
		t.Fatalf("saved list: %s (%v)", raw, err)
	}
}

// A checked episode describes its publication: a 1080p SDR file under a "4K HDR" name no longer counts as 4K / HDR.
// Main publication (key 7) and another one (key 8) are both covered; the other publication of the title is plain.
func TestEpisodeCheckDescribesPublication(t *testing.T) {
	for _, key := range []int64{7, 8} {
		ctx := context.Background()
		st := checkStore(t)
		spare := int64(15 - key)
		if err := st.UpsertGroups(ctx, []store.Group{{Title: store.Title{Kind: "series", SourceID: 7, Ident: "s", Name: "Série"},
			Streams: []store.Stream{{Kind: "series", Key: key, Name: "Série 4K HDR"}, {Kind: "series", Key: spare, Name: "Série"}}}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		id := titleID(t, st, "Série")
		if err := st.RefreshQuality(ctx, id, catalog.StreamQuality); err != nil {
			t.Fatal(err)
		}
		if title, _ := st.Get(ctx, id); !slices.Contains(title.Quality, "4k") || !slices.Contains(title.Quality, "hdr") {
			t.Fatalf("key %d: before the check: %v", key, title.Quality)
		}
		eps := `[{"id":2,"uuid":"102"}]`
		if key == 7 {
			_ = st.SetEpisodes(ctx, id, eps, time.Now())
		} else {
			_ = st.SetStreamEpisodes(ctx, key, eps, time.Now())
		}
		s := &Server{st: st}
		list := episodeList{titleID: id}
		if key != 7 {
			list.key = key
		}
		s.episodeLists.Store("102", list)
		s.fileChecked(source.Ref{Kind: "episode", ID: "102", Container: "mkv"}, checkedFile, 1_500_000_000)
		_, raw, ok, err := st.StreamTech(ctx, "series", key)
		var tc source.Tech
		if err != nil || !ok || json.Unmarshal([]byte(raw), &tc) != nil || tc.Checked == 0 || tc.Width != 1920 {
			t.Fatalf("key %d: stream tech %q (%v %v)", key, raw, ok, err)
		}
		if _, raw, _, _ := st.StreamTech(ctx, "series", spare); raw != "" {
			t.Fatalf("key %d: other publication got %q", key, raw)
		}
		title, _ := st.Get(ctx, id)
		if slices.Contains(title.Quality, "4k") || slices.Contains(title.Quality, "hdr") {
			t.Fatalf("key %d: qualities not refreshed: %v", key, title.Quality)
		}
	}
}
