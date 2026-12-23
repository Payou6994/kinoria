package play

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"kinoria/internal/source"
)

// providerStall: longest silence of the provider in the middle of a file. Beyond it, its answer is closed, and resumed
// like one it cut itself; shorter than ffmpeg's own limit (rwTimeout), which ends the conversion.
var providerStall = 25 * time.Second

var errStalled = errors.New("aucune donnée du fournisseur")

// stallGuard closes a provider's answer that stays silent. Only the time spent waiting for the provider counts: a
// viewer who pauses reads nothing, and the connection is left alone.
type stallGuard struct {
	io.ReadCloser
	stalled atomic.Bool
}

func guardStall(b io.ReadCloser) io.ReadCloser { return &stallGuard{ReadCloser: b} }

func (g *stallGuard) Read(p []byte) (int, error) {
	t := time.AfterFunc(providerStall, func() {
		g.stalled.Store(true)
		_ = g.ReadCloser.Close()
	})
	n, err := g.ReadCloser.Read(p)
	t.Stop()
	if err != nil && g.stalled.Load() {
		err = errStalled
	}
	return n, err
}

// replayBody opens a programme of a channel's archive for one viewer. It is not shared like a live channel: it is read
// at the viewer's pace (an archive arrives faster than it is watched), from the moment they chose, and ends with them.
func replayBody(r *http.Request, open OpenLive) (io.ReadCloser, func(), error) {
	body, release, err := open(r.Context())
	if err != nil {
		return nil, nil, err
	}
	g := guardStall(body)
	stop := context.AfterFunc(r.Context(), func() { _ = g.Close() })
	return g, func() {
		stop()
		_ = g.Close()
		if release != nil {
			release()
		}
	}, nil
}

// ServeReplay converts a replayed programme for the browser, like ServeLive.
func (p *Player) ServeReplay(w http.ResponseWriter, r *http.Request, key string, open OpenLive, o LiveOpts) error {
	body, end, err := replayBody(r, open)
	if err != nil {
		return err
	}
	defer end()
	return p.convertLive(w, r, key, body, false, o)
}

// ServeReplayDirect sends a replayed programme as is to a native player.
func (p *Player) ServeReplayDirect(w http.ResponseWriter, r *http.Request, open OpenLive) error {
	body, end, err := replayBody(r, open)
	if err != nil {
		return err
	}
	defer end()
	return sendLive(w, r, body)
}

// tonemaps tells whether to convert this file's HDR to SDR on the GPU: not when that already failed on it.
func (p *Player) tonemaps(t source.Ref, hdr bool) bool { return hdr && !p.TonemapFailed(t) }
