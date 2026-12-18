package api

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"kinoria/internal/play"
	"kinoria/internal/source"
	"kinoria/internal/store"
)

// The file is authoritative for video, HDR and audio; the declared bitrate is kept.
func TestMergeFileTech(t *testing.T) {
	old := source.Tech{Container: "mkv", VideoCodec: "png", Width: 600, Height: 900, Bitrate: 60000}
	f := play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, HDR: "Dolby Vision", Duration: 8551,
		Tracks: []play.Track{{Kind: "audio", Codec: "truehd", Profile: "Dolby TrueHD + Dolby Atmos", Channels: "7.1", Lang: "fre"}, {Kind: "subtitle", Codec: "subrip"}}}
	tc := mergeFileTech(old, f, "mkv", 0, time.Time{})
	if tc.VideoCodec != "hevc" || tc.Width != 3840 || tc.HDR != "Dolby Vision" || tc.Bitrate != 60000 || tc.Duration != 8551 {
		t.Fatalf("video: %+v", tc)
	}
	if len(tc.Audio) != 1 || tc.AudioCodec != "truehd" || tc.Channels != 8 || tc.AudioProfile != "Dolby TrueHD + Dolby Atmos" {
		t.Fatalf("audio: %+v", tc)
	}
}

// HDR10+ is not shown by ffmpeg's stream description: the declared HDR10+ survives a correction from the file.
func TestMergeFileTechKeepsHDR10Plus(t *testing.T) {
	f := play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, HDR: "HDR10"}
	if tc := mergeFileTech(source.Tech{HDR: "HDR10+"}, f, "mkv", 0, time.Time{}); tc.HDR != "HDR10+" {
		t.Fatalf("HDR10+ lost: %q", tc.HDR)
	}
	if tc := mergeFileTech(source.Tech{HDR: "HDR10+"}, play.FileInfo{VideoCodec: "h264"}, "mkv", 0, time.Time{}); tc.HDR != "" {
		t.Fatalf("SDR file still HDR10+: %q", tc.HDR)
	}
}

// The sheet is marked checked, with the bitrate measured from the file size and duration; the declared bitrate stays.
func TestMergeFileTechChecked(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	f := play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, Duration: 7200}
	tc := mergeFileTech(source.Tech{Bitrate: 60000}, f, "mkv", 4_500_000_000, now)
	if tc.Checked != now.Unix() || tc.MeasuredBitrate != 5000 || tc.Bitrate != 60000 {
		t.Fatalf("checked: %+v", tc)
	}
	// File without duration: the declared one is used.
	tc = mergeFileTech(source.Tech{Duration: 7200}, play.FileInfo{VideoCodec: "hevc"}, "mkv", 4_500_000_000, now)
	if tc.MeasuredBitrate != 5000 {
		t.Fatalf("declared duration: %+v", tc)
	}
}

// HDR announced by the provider but absent from the file is remembered as claimed.
func TestMergeFileTechClaimedHDR(t *testing.T) {
	f := play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160}
	tc := mergeFileTech(source.Tech{HDR: "HDR10"}, f, "mkv", 0, time.Unix(1, 0))
	if tc.HDR != "" || tc.ClaimedHDR != "HDR10" {
		t.Fatalf("claimed: %+v", tc)
	}
	// A second check keeps what was claimed.
	if tc = mergeFileTech(tc, f, "mkv", 0, time.Unix(2, 0)); tc.HDR != "" || tc.ClaimedHDR != "HDR10" {
		t.Fatalf("claimed lost: %+v", tc)
	}
}

// ffprobe sees HDR10+ as HDR10: it stays HDR10+ and is not a claim.
func TestMergeFileTechHDR10PlusKept(t *testing.T) {
	f := play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, HDR: "HDR10"}
	tc := mergeFileTech(source.Tech{HDR: "HDR10+"}, f, "mkv", 0, time.Unix(1, 0))
	if tc.HDR != "HDR10+" || tc.ClaimedHDR != "" {
		t.Fatalf("HDR10+: %+v", tc)
	}
}

// A provider that gives no size: checked, but nothing measured.
func TestMergeFileTechNoSize(t *testing.T) {
	f := play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, Duration: 7200}
	tc := mergeFileTech(source.Tech{}, f, "mkv", 0, time.Unix(5, 0))
	if tc.Checked != 5 || tc.MeasuredBitrate != 0 {
		t.Fatalf("no size: %+v", tc)
	}
}

// An episode's details are corrected in the cached list it was played from.
func TestEpisodeFileSeen(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Upsert(ctx, []store.Title{{Kind: "series", SourceID: 7, Name: "Série Test"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	id := titleID(t, st, "Série Test")
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := st.SetEpisodes(ctx, id, `[{"id":1,"uuid":"101","season":1,"episode":1},{"id":2,"uuid":"102","season":1,"episode":2}]`, at); err != nil {
		t.Fatal(err)
	}
	s := &Server{st: st}
	f := play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, HDR: "HDR10"}
	s.fileChecked(source.Ref{Kind: "episode", ID: "102", Container: "mkv"}, f, 0) // never played: ignored
	s.episodeLists.Store("102", episodeList{titleID: id})
	s.fileChecked(source.Ref{Kind: "episode", ID: "102", Container: "mkv"}, f, 0)
	raw, when, err := st.Episodes(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var eps []source.Episode
	if err := json.Unmarshal([]byte(raw), &eps); err != nil {
		t.Fatal(err)
	}
	if eps[0].Tech != nil || eps[1].Tech == nil || eps[1].Tech.Width != 3840 || eps[1].Tech.HDR != "HDR10" || eps[1].Tech.Container != "mkv" {
		t.Fatalf("episodes: %s", raw)
	}
	if !when.Equal(at) {
		t.Fatalf("list date changed: %v, want %v", when, at)
	}
	if _, ok := s.episodeLists.Load("102"); !ok {
		t.Fatal("entry dropped: the episode's audio needs it too")
	}
}

// A check made without a size (web conversion) keeps the bitrate measured earlier.
func TestMergeFileTechKeepsMeasuredWithoutSize(t *testing.T) {
	f := play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, Duration: 7200}
	old := mergeFileTech(source.Tech{}, f, "mkv", 4_500_000_000, time.Unix(1, 0))
	tc := mergeFileTech(old, f, "mkv", 0, time.Unix(2, 0))
	if tc.MeasuredBitrate != 5000 || tc.Checked != 2 {
		t.Fatalf("measured lost: %+v", tc)
	}
}

// A probed episode keeps its sheet when the provider's list is fetched again without one.
func TestEpisodeCheckSurvivesRefetch(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Server{st: st}
	f := play.FileInfo{VideoCodec: "hevc", Width: 1920, Height: 1080, Duration: 3000}
	// Played from no cached list: the check is kept all the same.
	s.fileChecked(source.Ref{Kind: "episode", ID: "102", Container: "mkv"}, f, 1_500_000_000)
	fresh := []source.Episode{{ID: 1, UUID: "101"}, {ID: 2, UUID: "102", Tech: &source.Tech{Width: 3840, Height: 2160}}}
	if !s.applyEpisodeChecks(ctx, fresh) {
		t.Fatal("nothing applied")
	}
	if fresh[0].Tech != nil {
		t.Fatalf("unchecked episode changed: %+v", fresh[0].Tech)
	}
	tc := fresh[1].Tech
	if tc == nil || tc.Checked == 0 || tc.MeasuredBitrate != 4000 || tc.Width != 1920 {
		t.Fatalf("check lost: %+v", tc)
	}
	if s.applyEpisodeChecks(ctx, fresh) {
		t.Fatal("applied twice")
	}
}

// A series publication is described by its checked episode rather than the first one that has a sheet.
func TestSeriesVersionUsesCheckedEpisode(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Upsert(ctx, []store.Title{{Kind: "series", SourceID: 7, Name: "Série Test"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	id := titleID(t, st, "Série Test")
	eps := []source.Episode{
		{ID: 1, UUID: "101", Tech: &source.Tech{Width: 3840, Height: 2160}},
		{ID: 2, UUID: "102"},
		{ID: 3, UUID: "103", Tech: &source.Tech{Width: 1920, Height: 1080, Checked: 5}},
	}
	b, _ := json.Marshal(eps)
	if err := st.SetEpisodes(ctx, id, string(b), time.Now()); err != nil {
		t.Fatal(err)
	}
	s := &Server{st: st}
	tc, ok := s.cachedEpisodeTech(ctx, &store.Title{ID: id, SourceID: 7}, 7)
	if !ok || tc.Width != 1920 {
		t.Fatalf("tech: %+v %v", tc, ok)
	}
}

// A web conversion knows the file size from the relay: the bitrate is measured from it.
func TestFileSeenMeasuresBitrate(t *testing.T) {
	st := movieStore(t)
	s := &Server{st: st}
	s.fileSeen(movieRef, play.FileInfo{VideoCodec: "hevc", Width: 3840, Height: 2160, Duration: 7200}, 4_500_000_000)
	_, raw, _, err := st.StreamTech(context.Background(), "movie", 5)
	if err != nil {
		t.Fatal(err)
	}
	var tc source.Tech
	_ = json.Unmarshal([]byte(raw), &tc)
	if tc.Checked == 0 || tc.MeasuredBitrate != 5000 {
		t.Fatalf("sheet: %s", raw)
	}
}
