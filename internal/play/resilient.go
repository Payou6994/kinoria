package play

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"
)

// Reprise d'une chaîne coupée (ticket #123, relais interne) : le fournisseur coupe parfois un flux en direct ou cesse
// d'envoyer sans fermer. Plutôt que de terminer la diffusion (tous les spectateurs voient « la chaîne s'est
// interrompue »), on rouvre la chaîne et on reprend la distribution. Toujours une seule connexion : l'ancienne est
// fermée avant d'ouvrir la nouvelle, et la réservation de connexion (lease) reste la même.

const (
	// liveStall : sans aucune donnée pendant ce temps, le flux est considéré comme bloqué et rouvert.
	liveStall = 12 * time.Second
	// liveRetryFor : durée maximale des nouvelles tentatives après une coupure, avant d'abandonner.
	liveRetryFor = 45 * time.Second
)

// liveBackoff : attentes entre deux tentatives de réouverture (la dernière se répète jusqu'à liveRetryFor).
var liveBackoff = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

// Resilient lit un flux en direct et le rouvre (open) quand il se coupe ou se bloque. Close l'arrête pour de bon.
type Resilient struct {
	open  func(ctx context.Context) (io.ReadCloser, error)
	label string
	stall time.Duration
	retry time.Duration

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	body    io.ReadCloser
	stalled bool
	timer   *time.Timer

	reprises int // réouvertures réussies (statistiques)
}

// Reprises : nombre de fois où le flux a été repris après une coupure.
func (r *Resilient) Reprises() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reprises
}

// NewResilient ouvre le flux une première fois ; une erreur à cette ouverture est rendue telle quelle (chaîne refusée,
// connexion occupée…), seules les coupures suivantes sont reprises.
func NewResilient(label string, open func(ctx context.Context) (io.ReadCloser, error)) (*Resilient, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Resilient{open: open, label: label, stall: liveStall, retry: liveRetryFor, ctx: ctx, cancel: cancel}
	body, err := open(ctx)
	if err != nil {
		cancel()
		return nil, err
	}
	r.body = body
	r.timer = time.AfterFunc(r.stall, r.onStall)
	return r, nil
}

// onStall : plus de données depuis r.stall, la connexion est fermée ; Read voit l'erreur et rouvre.
func (r *Resilient) onStall() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.body != nil && r.ctx.Err() == nil {
		r.stalled = true
		_ = r.body.Close()
	}
}

func (r *Resilient) Read(p []byte) (int, error) {
	for {
		r.mu.Lock()
		body := r.body
		r.mu.Unlock()
		if body == nil {
			return 0, io.ErrClosedPipe
		}
		n, err := body.Read(p)
		if n > 0 {
			r.timer.Reset(r.stall)
			return n, nil
		}
		if err == nil {
			continue
		}
		if r.ctx.Err() != nil {
			return 0, io.EOF // arrêt demandé (dernier spectateur parti)
		}
		r.mu.Lock()
		why := err
		if r.stalled {
			why = errors.New("aucune donnée depuis " + r.stall.String())
		}
		r.stalled = false
		r.mu.Unlock()
		if !r.reopen(why) {
			return 0, err
		}
	}
}

// reopen ferme le flux coupé puis le rouvre, avec des attentes croissantes, pendant r.retry au plus.
func (r *Resilient) reopen(why error) bool {
	slog.Warn("direct : flux coupé, reprise", "chaîne", r.label, "err", why)
	r.mu.Lock()
	if r.body != nil {
		_ = r.body.Close() // une seule connexion : l'ancienne est fermée avant d'en rouvrir une
	}
	r.mu.Unlock()
	cut := time.Now()
	deadline := cut.Add(r.retry)
	for i := 0; time.Now().Before(deadline); i++ {
		wait := liveBackoff[min(i, len(liveBackoff)-1)]
		select {
		case <-r.ctx.Done():
			return false
		case <-time.After(wait):
		}
		body, err := r.open(r.ctx)
		if err != nil {
			slog.Warn("direct : reprise impossible pour l'instant", "chaîne", r.label, "essai", i+1, "err", err)
			continue
		}
		r.mu.Lock()
		if r.ctx.Err() != nil {
			r.mu.Unlock()
			_ = body.Close()
			return false
		}
		r.body = body
		r.reprises++
		r.mu.Unlock()
		r.timer.Reset(r.stall)
		slog.Info("direct : flux repris", "chaîne", r.label, "essai", i+1)
		RecordRelay(RelayEvent{Kind: EventResume, Name: r.label, Seconds: int(time.Since(cut).Round(time.Second) / time.Second)})
		return true
	}
	slog.Warn("direct : abandon de la reprise", "chaîne", r.label, "après", r.retry)
	RecordRelay(RelayEvent{Kind: EventGiveUp, Name: r.label, Seconds: int(r.retry / time.Second)})
	return false
}

// Close arrête la lecture et ferme la connexion chez le fournisseur.
func (r *Resilient) Close() error {
	r.cancel()
	r.timer.Stop()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.body == nil {
		return nil
	}
	err := r.body.Close()
	r.body = nil
	return err
}
