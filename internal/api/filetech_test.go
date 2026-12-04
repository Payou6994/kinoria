package api

import (
	"testing"

	"kinoria/internal/play"
	"kinoria/internal/source"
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
