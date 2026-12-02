package play

import (
	"bytes"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// upstream imite le flux d'une chaîne : des données envoyées à la demande, jusqu'à sa fermeture.
type upstream struct {
	pr *io.PipeReader
	pw *io.PipeWriter
}

func newUpstream() *upstream {
	pr, pw := io.Pipe()
	return &upstream{pr: pr, pw: pw}
}

func (u *upstream) Read(p []byte) (int, error) { return u.pr.Read(p) }
func (u *upstream) Close() error               { u.pw.CloseWithError(io.EOF); return u.pr.Close() }

func readN(t *testing.T, r io.Reader, n int) []byte {
	t.Helper()
	buf := make([]byte, n)
	done := make(chan error, 1)
	go func() { _, err := io.ReadFull(r, buf); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lecture bloquée")
	}
	return buf
}

func TestHubSharesOneConnection(t *testing.T) {
	var h Hub
	var opens, releases atomic.Int32
	up := newUpstream()
	open := func() (io.ReadCloser, func(), error) {
		opens.Add(1)
		return up, func() { releases.Add(1) }, nil
	}
	a, err := h.Join("9001", open)
	if err != nil {
		t.Fatal(err)
	}
	first := bytes.Repeat([]byte{0x47}, tsPacket*2)
	go up.pw.Write(first)
	if got := readN(t, a, len(first)); !bytes.Equal(got, first) {
		t.Fatal("premier spectateur : données différentes")
	}

	// Deuxième spectateur : même connexion, il reçoit d'abord ce qui a déjà été diffusé, puis la suite.
	b, err := h.Join("9001", open)
	if err != nil {
		t.Fatal(err)
	}
	if opens.Load() != 1 || h.Viewers("9001") != 2 {
		t.Fatalf("ouvertures %d, spectateurs %d", opens.Load(), h.Viewers("9001"))
	}
	if got := readN(t, b, len(first)); !bytes.Equal(got, first) {
		t.Fatal("nouveau venu : début du flux absent")
	}
	next := bytes.Repeat([]byte{1}, 1000)
	go up.pw.Write(next)
	var wg sync.WaitGroup
	for _, s := range []*Sub{a, b} {
		wg.Add(1)
		go func(s *Sub) {
			defer wg.Done()
			if got := readN(t, s, len(next)); !bytes.Equal(got, next) {
				t.Error("suite du flux différente")
			}
		}(s)
	}
	wg.Wait()

	// Le premier part : la diffusion continue. Le dernier part : connexion fermée et libérée.
	a.Close()
	if releases.Load() != 0 || h.Viewers("9001") != 1 {
		t.Fatalf("après le départ du premier : libérations %d, spectateurs %d", releases.Load(), h.Viewers("9001"))
	}
	b.Close()
	deadline := time.Now().Add(2 * time.Second)
	for releases.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if releases.Load() != 1 || h.Viewers("9001") != 0 {
		t.Fatalf("après le départ du dernier : libérations %d, spectateurs %d", releases.Load(), h.Viewers("9001"))
	}

	// Nouveau spectateur ensuite : nouvelle connexion.
	up = newUpstream()
	c, err := h.Join("9001", open)
	if err != nil || opens.Load() != 2 {
		t.Fatalf("réouverture : %v, ouvertures %d", err, opens.Load())
	}
	c.Close()
}

func TestHubBacklogKeepsWholePackets(t *testing.T) {
	var h Hub
	up := newUpstream()
	s, _ := h.Join("x", func() (io.ReadCloser, func(), error) { return up, nil, nil })
	defer s.Close()
	go func() {
		chunk := make([]byte, 100_000)
		for i := 0; i < 40; i++ {
			up.pw.Write(chunk)
		}
	}()
	readN(t, s, 4_000_000)
	h.mu.Lock()
	b := h.m["x"]
	h.mu.Unlock()
	b.mu.Lock()
	n := len(b.backlog)
	b.mu.Unlock()
	if n == 0 || n > 2*hubBacklog {
		t.Fatalf("mémoire tampon : %d octets", n)
	}
}

// Zapping : l'ouverture de la chaîne suivante attend la libération de la précédente, sans blocage.
func TestHubZapWaitsForRelease(t *testing.T) {
	var h Hub
	freed := make(chan struct{})
	a, _ := h.Join("a", func() (io.ReadCloser, func(), error) {
		return newUpstream(), func() { close(freed) }, nil
	})
	joined := make(chan error, 1)
	go func() {
		s, err := h.Join("b", func() (io.ReadCloser, func(), error) {
			select {
			case <-freed: // la connexion de « a » est rendue
				return newUpstream(), nil, nil
			case <-time.After(2 * time.Second):
				return nil, nil, io.ErrUnexpectedEOF
			}
		})
		if s != nil {
			s.Close()
		}
		joined <- err
	}()
	time.Sleep(50 * time.Millisecond) // « b » attend sa connexion
	a.Close()                         // le spectateur quitte « a »
	select {
	case err := <-joined:
		if err != nil {
			t.Fatalf("chaîne suivante : %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("blocage au zapping")
	}
}

// Lecteur natif : la chaîne passe telle quelle (MPEG-TS), par la diffusion partagée.
func TestServeLiveDirect(t *testing.T) {
	p := New()
	open := func() (io.ReadCloser, func(), error) {
		return io.NopCloser(strings.NewReader("TS-PAQUETS")), func() {}, nil
	}
	w := httptest.NewRecorder()
	if err := p.ServeLiveDirect(w, httptest.NewRequest("GET", "/api/live/1/stream?direct=1", nil), "1", open); err != nil {
		t.Fatal(err)
	}
	if w.Header().Get("Content-Type") != "video/mp2t" || w.Body.String() != "TS-PAQUETS" {
		t.Fatalf("flux : %q %q", w.Header().Get("Content-Type"), w.Body.String())
	}
}

// Un lecteur qui tarde à lire (lecteur natif qui démarre) reste connecté tant que l'attente ne dépasse pas
// hubMaxPending, même si le fournisseur envoie beaucoup de petits morceaux ; au-delà, il est déconnecté.
func TestSlowStartViewerKept(t *testing.T) {
	b := &broadcast{hub: &Hub{m: map[string]*broadcast{}}, subs: map[*Sub]struct{}{}}
	s := b.add()
	small := make([]byte, 1316) // sept paquets TS, taille courante d'une lecture réseau
	for range 2000 {             // 2,6 Mo en 2 000 morceaux : bien plus que l'ancienne limite de 256 morceaux
		b.publish(small)
	}
	if _, ok := b.subs[s]; !ok {
		t.Fatal("spectateur déconnecté alors qu'il attend moins de hubMaxPending")
	}
	big := make([]byte, 1<<20)
	for range hubMaxPending>>20 + 1 {
		b.publish(big)
	}
	if _, ok := b.subs[s]; ok {
		t.Fatal("spectateur gardé au-delà de hubMaxPending")
	}
}
