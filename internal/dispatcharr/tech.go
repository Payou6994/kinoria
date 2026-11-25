package dispatcharr

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Tech regroupe les caractéristiques techniques d'un film telles que le fournisseur les déclare.
type Tech struct {
	Container  string `json:"container"`
	VideoCodec string `json:"videoCodec,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	HDR        string `json:"hdr,omitempty"`
	FrameRate  string `json:"frameRate,omitempty"`
	AudioCodec string `json:"audioCodec,omitempty"`
	Channels   int    `json:"channels,omitempty"`
	Bitrate    int    `json:"bitrate,omitempty"`
	Duration   int    `json:"duration,omitempty"`
}

// MovieTech lit la fiche technique d'un film. Dispatcharr interroge le fournisseur la première fois (puis toutes les 24 h) :
// l'appelant garde le résultat.
func (c *Client) MovieTech(ctx context.Context, movieID int64) (Tech, error) {
	var m map[string]any
	if err := c.getJSON(ctx, fmt.Sprintf("/api/vod/movies/%d/provider-info/", movieID), &m); err != nil {
		return Tech{}, err
	}
	return parseTech(m), nil
}

// SourceTech lit la fiche technique d'une source précise d'un film (relation Dispatcharr). Même règle d'appel que MovieTech.
func (c *Client) SourceTech(ctx context.Context, movieID, relationID int64) (Tech, error) {
	var m map[string]any
	if err := c.getJSON(ctx, fmt.Sprintf("/api/vod/movies/%d/provider-info/?relation_id=%d", movieID, relationID), &m); err != nil {
		return Tech{}, err
	}
	return parseTech(m), nil
}

// coverCodecs : codecs d'image fixe. Certains fournisseurs relèvent la jaquette du fichier au lieu de la vidéo.
var coverCodecs = map[string]bool{"png": true, "mjpeg": true, "jpeg": true, "bmp": true, "gif": true, "webp": true}

// Clean retire d'une fiche enregistrée avant cette correction la « vidéo » qui n'était que la jaquette.
func (t Tech) Clean() Tech {
	if coverCodecs[t.VideoCodec] {
		t.VideoCodec, t.Width, t.Height, t.HDR, t.FrameRate = "", 0, 0, "", ""
	}
	return t
}

func parseTech(m map[string]any) Tech {
	t := Tech{
		Container: strings.ToLower(strText(m["container_extension"])),
		Bitrate:   int(numValue(m["bitrate"])),
		Duration:  int(numValue(m["duration_secs"])),
	}
	if v, ok := m["video"].(map[string]any); ok && !coverCodecs[strings.ToLower(strText(v["codec_name"]))] {
		t.VideoCodec = strings.ToLower(strText(v["codec_name"]))
		t.Width, t.Height = int(numValue(v["width"])), int(numValue(v["height"]))
		switch strText(v["color_transfer"]) {
		case "smpte2084":
			t.HDR = "HDR10"
		case "arib-std-b67":
			t.HDR = "HLG"
		}
		if strings.Contains(strings.ToLower(strText(v["codec_tag_string"])+strText(v["profile"])), "dolby") {
			t.HDR = "Dolby Vision"
		}
		t.FrameRate = frameRate(strText(v["r_frame_rate"]))
	}
	if a, ok := m["audio"].(map[string]any); ok {
		t.AudioCodec = strings.ToLower(strText(a["codec_name"]))
		t.Channels = int(numValue(a["channels"]))
	}
	return t
}

// frameRate convertit « 24000/1001 » en « 23,976 ».
func frameRate(s string) string {
	num, den, ok := strings.Cut(s, "/")
	n, err1 := strconv.ParseFloat(num, 64)
	d, err2 := strconv.ParseFloat(den, 64)
	if !ok || err1 != nil || err2 != nil || d == 0 || n == 0 {
		return ""
	}
	return strings.Replace(strings.TrimRight(strings.TrimRight(strconv.FormatFloat(n/d, 'f', 3, 64), "0"), "."), ".", ",", 1)
}

func strText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

func numValue(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	}
	return 0
}
