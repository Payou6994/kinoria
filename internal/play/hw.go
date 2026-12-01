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

// HW décrit l'accélération matérielle disponible pour le transcodage (VAAPI, Intel Quick Sync).
type HW struct {
	Device    string `json:"device,omitempty"`
	Available bool   `json:"available"`
	Message   string `json:"message,omitempty"` // explication quand le transcodage est indisponible
	Driver    string `json:"driver,omitempty"`  // pilote VAAPI retenu (iHD, i965), vide : celui choisi par libva
}

// hevc10 : trois images HEVC Main 10 en 3840×2160, pour vérifier que le GPU décode ce que les films 4K HDR utilisent
// (un petit format passait alors que la 4K échouait).
//
//go:embed hevc10.hevc
var hevc10 []byte

// vaapiDrivers : pilotes essayés pour le décodage HEVC 10 bits. Selon le GPU Intel, le pilote récent (iHD) ou
// l'ancien (i965) le prend en charge ; libva choisit iHD par défaut.
var vaapiDrivers = []string{"", "i965", "iHD"}

// DefaultDevice est le nœud de rendu du GPU Intel monté dans le conteneur (devices: /dev/dri).
const DefaultDevice = "/dev/dri/renderD128"

// DetectHW vérifie que ffmpeg sait encoder en H.264 avec VAAPI (un court encodage d'image de test), puis décoder du
// HEVC 10 bits avec le GPU, en essayant les pilotes l'un après l'autre. Le pilote qui décode est retenu pour toutes
// les conversions (LIBVA_DRIVER_NAME, réglé pour les ffmpeg lancés par Kinoria).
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
	// Décodage HEVC 10 bits par le GPU : sinon ffmpeg retombe en décodage logiciel et la chaîne VAAPI échoue.
	var last string
	for _, drv := range vaapiDrivers {
		msg, ok := probeDecode(ctx, bin, device, drv)
		if ok {
			hw.Driver = drv
			if drv != "" {
				_ = os.Setenv("LIBVA_DRIVER_NAME", drv) // pour les ffmpeg lancés ensuite par Kinoria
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

// probeDecode décode l'échantillon HEVC 10 bits avec le GPU (pilote drv, vide : celui de libva) et le passe par
// scale_vaapi, comme une conversion : échec si le décodage retombe en logiciel.
func probeDecode(ctx context.Context, bin, device, drv string) (string, bool) {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "-hide_banner", "-loglevel", "error", "-nostdin", // #nosec G204 -- essai ffmpeg aux arguments fixes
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
