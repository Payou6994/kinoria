package catalog

import (
	"testing"

	"kinoria/internal/source"
)

func TestLowBitrate(t *testing.T) {
	cases := []struct {
		h     int
		codec string
		kbps  int
		want  bool
	}{
		{2160, "hevc", 7999, true},
		{2160, "hevc", 8000, false},
		{2160, "h264", 11999, true},
		{2160, "av1", 9000, false},
		{1080, "hevc", 2499, true},
		{1080, "h264", 3999, true},
		{1080, "h264", 4000, false},
		{720, "h264", 500, false},
		{2160, "hevc", 0, false},
	}
	for _, c := range cases {
		if got := LowBitrate(c.h, c.codec, c.kbps); got != c.want {
			t.Errorf("LowBitrate(%d,%q,%d) = %v, want %v", c.h, c.codec, c.kbps, got, c.want)
		}
	}
}

func TestJudgeUnchecked(t *testing.T) {
	if v := Judge(source.Tech{Height: 2160, MeasuredBitrate: 3000}, " 4K "); v != (Verdict{}) {
		t.Errorf("unchecked sheet must give an empty verdict, got %+v", v)
	}
}

func TestJudgeFake4K(t *testing.T) {
	v := Judge(source.Tech{Checked: 1, Width: 3840, Height: 2160, VideoCodec: "hevc", MeasuredBitrate: 5000}, "")
	if !v.Fake4K || !v.LowBitrate || v.Real4K {
		t.Errorf("got %+v", v)
	}
}

func TestJudgeReal4K(t *testing.T) {
	v := Judge(source.Tech{Checked: 1, Width: 3840, Height: 2160, VideoCodec: "hevc", MeasuredBitrate: 20000, HDR: "HDR10"}, "")
	if !v.Real4K || !v.RealHDR || v.Fake4K || v.NoHDR {
		t.Errorf("got %+v", v)
	}
}

func TestJudgeNoHDR(t *testing.T) {
	v := Judge(source.Tech{Checked: 1, Width: 3840, Height: 2160}, " FILM 4K HDR ")
	if !v.NoHDR {
		t.Errorf("named HDR with a plain file: got %+v", v)
	}
	v = Judge(source.Tech{Checked: 1, Width: 3840, Height: 2160, ClaimedHDR: "Dolby Vision"}, "")
	if !v.NoHDR {
		t.Errorf("claimed HDR with a plain file: got %+v", v)
	}
}

func TestJudgeNoSize(t *testing.T) {
	v := Judge(source.Tech{Checked: 1, Width: 3840, Height: 2160, VideoCodec: "hevc"}, "")
	if v.Fake4K || v.LowBitrate || !v.Real4K {
		t.Errorf("got %+v", v)
	}
}
