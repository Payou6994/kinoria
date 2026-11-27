package play

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// HW décrit l'accélération matérielle disponible pour le transcodage (VAAPI, Intel Quick Sync).
type HW struct {
	Device    string `json:"device,omitempty"`
	Available bool   `json:"available"`
	Message   string `json:"message,omitempty"` // explication quand le transcodage est indisponible
}

// DefaultDevice est le nœud de rendu du GPU Intel monté dans le conteneur (devices: /dev/dri).
const DefaultDevice = "/dev/dri/renderD128"

// DetectHW vérifie que ffmpeg sait encoder en H.264 avec VAAPI : un court encodage d'image de test suffit.
func DetectHW(ctx context.Context, device string) HW {
	hw := HW{Device: device}
	fi, err := os.Stat(device)
	if err != nil {
		hw.Message = fmt.Sprintf("%s absent : ajoutez « devices: [/dev/dri:/dev/dri] » au conteneur", device)
		return hw
	}
	if f, err := os.OpenFile(device, os.O_RDWR, 0); err != nil { // #nosec G304 -- périphérique GPU fixe (/dev/dri)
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
	cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "error", "-nostdin", // #nosec G204 -- essai ffmpeg aux arguments fixes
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
	hw.Available = true
	return hw
}
