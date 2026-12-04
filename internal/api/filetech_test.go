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
	tc := mergeFileTech(old, f, "mkv")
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
	if tc := mergeFileTech(source.Tech{HDR: "HDR10+"}, f, "mkv"); tc.HDR != "HDR10+" {
		t.Fatalf("HDR10+ lost: %q", tc.HDR)
	}
	if tc := mergeFileTech(source.Tech{HDR: "HDR10+"}, play.FileInfo{VideoCodec: "h264"}, "mkv"); tc.HDR != "" {
		t.Fatalf("SDR file still HDR10+: %q", tc.HDR)
	}
}

// An episode's details are corrected in the cached list it was played from (ticket #157), once per playback.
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
	s.episodeFileSeen(source.Ref{Kind: "episode", ID: "102", Container: "mkv"}, f) // never played: ignored
	s.episodeLists.Store("102", episodeList{titleID: id})
	s.episodeFileSeen(source.Ref{Kind: "episode", ID: "102", Container: "mkv"}, f)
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
	if _, ok := s.episodeLists.Load("102"); ok {
		t.Fatal("entry kept after the correction")
	}
}
