package play

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// HW describes the hardware acceleration available for transcoding (VAAPI, Intel Quick Sync).
type HW struct {
	Device    string `json:"device,omitempty"`
	Available bool   `json:"available"`
	Message   string `json:"message,omitempty"` // explanation when transcoding is unavailable
	Driver    string `json:"driver,omitempty"`  // VAAPI driver selected (iHD, i965), empty: the one chosen by libva
}

// hevc10: three HEVC Main 10 frames at 3840×2160, to check that the GPU decodes what 4K HDR movies use
// (a small format passed while 4K failed).
//
//go:embed hevc10.hevc
var hevc10 []byte

// vaapiDrivers: drivers tried for 10-bit HEVC decoding. Depending on the Intel GPU, the recent driver (iHD) or
// the old one (i965) supports it; libva picks iHD by default.
var vaapiDrivers = []string{"", "i965", "iHD"}

// DefaultDevice is the render node of the Intel GPU mounted in the container (devices: /dev/dri).
const DefaultDevice = "/dev/dri/renderD128"

// DetectHW checks that ffmpeg can encode H.264 with VAAPI (a short encode of a test image), then decode
// 10-bit HEVC with the GPU, trying the drivers one after another. The driver that decodes is kept for all
// conversions (LIBVA_DRIVER_NAME, set for the ffmpeg processes started by Kinoria).
func DetectHW(ctx context.Context, device string) HW {
	hw := HW{Device: device}
	fi, err := os.Stat(device)
	if err != nil {
		hw.Message = fmt.Sprintf("%s absent : ajoutez « devices: [/dev/dri:/dev/dri] » au conteneur", device)
		return hw
	}
	if f, err := os.OpenFile(device, os.O_RDWR, 0); err != nil { // #nosec G304 -- fixed GPU device (/dev/dri)
		hw.Message = fmt.Sprintf("%s inaccessible (%v)", device, err)
		if gid, ok := fileGID(fi); ok {
			hw.Message += fmt.Sprintf(" : ajoutez « group_add: [\"%d\"] » au conteneur", gid)
		}
		return hw
	} else {
		f.Close()
	}
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		hw.Message = ErrNoFFmpeg.Error()
		return hw
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "error", "-nostdin", // #nosec G204 -- ffmpeg test with fixed arguments
		"-init_hw_device", "vaapi=va:"+device, "-filter_hw_device", "va",
		"-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=24", "-frames:v", "24",
		"-vf", "format=nv12,hwupload", "-c:v", "h264_vaapi", "-f", "null", "-")
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 300 {
			msg = msg[:300]
		}
		hw.Message = fmt.Sprintf("encodage H.264 VAAPI impossible : %v %s", err, msg)
		return hw
	}
	// 10-bit HEVC decoding by the GPU: otherwise ffmpeg falls back to software decoding and the VAAPI chain fails.
	var last string
	for _, drv := range vaapiDrivers {
		msg, ok := probeDecode(ctx, bin, device, drv)
		if ok {
			hw.Driver = drv
			if drv != "" {
				_ = os.Setenv("LIBVA_DRIVER_NAME", drv) // for the ffmpeg processes Kinoria starts afterwards
			}
			hw.Available = true
			return hw
		}
		name := drv
		if name == "" {
			name = "par défaut"
		}
		last = fmt.Sprintf("pilote %s : %s", name, msg)
	}
	hw.Message = "décodage HEVC 10 bits par le GPU impossible (" + last + ")"
	return hw
}

// probeDecode decodes the 10-bit HEVC sample with the GPU (driver drv, empty: libva's) and passes it through
// scale_vaapi, like a conversion: fails if decoding falls back to software.
func probeDecode(ctx context.Context, bin, device, drv string) (string, bool) {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "error", "-nostdin", // #nosec G204 -- ffmpeg test with fixed arguments
		"-hwaccel", "vaapi", "-hwaccel_device", device, "-hwaccel_output_format", "vaapi",
		"-f", "hevc", "-i", "pipe:0", "-vf", "scale_vaapi=format=nv12", "-f", "null", "-")
	cmd.Stdin = bytes.NewReader(hevc10)
	cmd.Stderr = &stderr
	if drv != "" {
		cmd.Env = append(os.Environ(), "LIBVA_DRIVER_NAME="+drv)
	}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(msg, "\n"); i >= 0 && len(msg) > 200 {
			msg = msg[i+1:]
		}
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return fmt.Sprintf("%v %s", err, msg), false
	}
	return "", true
}
