package play

import "testing"

const ffmpegDV = `Input #0, matroska,webm, from 'http://127.0.0.1:1/k':
  Duration: 02:22:31.05, start: 0.000000, bitrate: 60000 kb/s
  Stream #0:0: Video: mjpeg (Baseline), yuvj420p(pc), 600x900, 90k tbr (attached pic)
  Stream #0:1(eng): Video: hevc (Main 10), yuv420p10le(tv, bt2020nc/bt2020/smpte2084), 3840x2160, SAR 1:1 DAR 16:9, 23.98 fps (default)
      Side data:
        DOVI configuration record: version: 1.0, profile: 8, level: 6, rpu flag: 1, el flag: 0, bl flag: 1, compatibility id: 1
  Stream #0:2(fre): Audio: truehd (Dolby TrueHD + Dolby Atmos), 48000 Hz, 7.1, s32 (24 bit) (default)
  Stream #0:3(eng): Audio: ac3, 48000 Hz, 5.1(side), fltp, 640 kb/s
Stream mapping:
  Stream #0:1 -> #0:0 (copy)
Output #0, mp4, to 'pipe:1':
`

func TestParseFile(t *testing.T) {
	f := parseFile(ffmpegDV)
	if f.VideoCodec != "hevc" || f.Width != 3840 || f.Height != 2160 || f.HDR != "Dolby Vision" || f.DVProfile != 8 || f.Duration != 2*3600+22*60+31 {
		t.Fatalf("video: %+v", f)
	}
	if len(f.Tracks) != 2 || f.Tracks[0].Profile != "Dolby TrueHD + Dolby Atmos" || Channels(f.Tracks[0].Channels) != 8 || Channels(f.Tracks[1].Channels) != 6 {
		t.Fatalf("tracks: %+v", f.Tracks)
	}
	if f := parseFile(ffmpegHead); f.HDR != "HDR10" || f.Width != 3840 || f.Height != 1632 {
		t.Fatalf("HDR10 : %+v", f)
	}
}
