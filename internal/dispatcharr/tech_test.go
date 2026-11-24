package dispatcharr

import (
	"encoding/json"
	"testing"
)

func TestParseTech(t *testing.T) {
	var m map[string]any
	_ = json.Unmarshal([]byte(`{
		"container_extension": "MKV", "bitrate": "18500", "duration_secs": 7260,
		"video": {"codec_name": "hevc", "width": 3840, "height": 2160, "color_transfer": "smpte2084", "r_frame_rate": "24000/1001"},
		"audio": {"codec_name": "eac3", "channels": 6}
	}`), &m)
	got := parseTech(m)
	want := Tech{Container: "mkv", VideoCodec: "hevc", Width: 3840, Height: 2160, HDR: "HDR10", FrameRate: "23,976", AudioCodec: "eac3", Channels: 6, Bitrate: 18500, Duration: 7260}
	if got != want {
		t.Fatalf("parseTech = %+v\nattendu      %+v", got, want)
	}
	if empty := parseTech(map[string]any{}); empty != (Tech{}) {
		t.Fatalf("fiche vide = %+v", empty)
	}
	if frameRate("25/1") != "25" {
		t.Fatalf("frameRate(25/1) = %q", frameRate("25/1"))
	}
}
