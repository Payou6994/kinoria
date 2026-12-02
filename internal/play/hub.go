package play

import (
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
)

// Partage d'une chaîne : le flux d'une chaîne n'est ouvert qu'une fois chez le fournisseur, quel que soit le nombre de
// spectateurs. Chaque spectateur reçoit une copie du flux MPEG-TS (et a sa propre conversion) ; un spectateur qui
// arrive en cours reçoit d'abord les dernières secondes gardées en mémoire, pour démarrer aussitôt. La connexion chez
// le fournisseur se ferme quand le dernier spectateur part.

const (
	hubBacklog = 3 << 20 // octets gardés pour les nouveaux venus (quelques secondes de flux)
	hubChunk   = 64 << 10
	// Attente permise par spectateur, en octets (environ une minute de flux HD) : le fournisseur envoie souvent de
	// petits morceaux, et un lecteur natif (Kinoria TV) met une seconde ou deux à commencer à lire ; compter en
	// morceaux déconnectait le lecteur avant qu'il ait démarré. Au-delà, le spectateur trop lent est déconnecté.
	hubMaxPending = 48 << 20
	hubQueue      = 1 << 14 // morceaux en attente au plus (la limite en octets s'applique d'abord)
	tsPacket      = 188
)

// ErrSlowViewer : le spectateur ne lit pas assez vite, il est déconnecté pour ne pas freiner les autres.
var ErrSlowViewer = errors.New("spectateur trop lent")

// Hub regroupe les diffusions en cours, une par chaîne.
type Hub struct {
	mu sync.Mutex
	m  map[string]*broadcast
}

type broadcast struct {
	hub     *Hub
	key     string
	body    io.ReadCloser
	release func()

	mu      sync.Mutex
	subs    map[*Sub]struct{}
	backlog []byte
	done    bool
}

// Sub est un spectateur d'une diffusion : un io.ReadCloser sur le flux MPEG-TS.
type Sub struct {
	b       *broadcast
	ch      chan []byte
	pending []byte
	queued  atomic.Int64 // octets envoyés au spectateur et pas encore lus
	joined  bool
	err     error
	once    sync.Once
}

// Viewers renvoie le nombre de spectateurs d'une chaîne (0 si elle n'est pas diffusée).
func (h *Hub) Viewers(key string) int {
	h.mu.Lock()
	b := h.m[key]
	h.mu.Unlock()
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// Join rejoint la diffusion d'une chaîne, ou la démarre avec open (qui ouvre le flux chez le fournisseur et rend la
// fonction qui libère la connexion). open n'est appelée que si la chaîne n'est pas déjà diffusée.
func (h *Hub) Join(key string, open func() (io.ReadCloser, func(), error)) (*Sub, error) {
	if s := h.existing(key); s != nil {
		return s, nil
	}
	// Ouverture hors verrou : elle peut attendre qu'une autre chaîne libère sa connexion (zapping), ce qui demande
	// justement ce verrou.
	body, release, err := open()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.m[key]; b != nil {
		// Un autre spectateur a ouvert la même chaîne entre-temps : on le rejoint et on rend notre connexion.
		if s := b.add(); s != nil {
			_ = body.Close()
			if release != nil {
				release()
			}
			return s, nil
		}
	}
	if h.m == nil {
		h.m = map[string]*broadcast{}
	}
	b := &broadcast{hub: h, key: key, body: body, release: release, subs: map[*Sub]struct{}{}}
	h.m[key] = b
	s := b.add()
	go b.run()
	slog.Info("direct : diffusion ouverte", "chaîne", key)
	return s, nil
}

// existing rejoint la diffusion en cours d'une chaîne (nil s'il n'y en a pas).
func (h *Hub) existing(key string) *Sub {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.m[key]; b != nil {
		return b.add()
	}
	return nil
}

// add inscrit un spectateur, avec les dernières secondes du flux (nil si la diffusion vient de se terminer).
func (b *broadcast) add() *Sub {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done {
		return nil
	}
	s := &Sub{b: b, ch: make(chan []byte, hubQueue)}
	if len(b.backlog) > 0 {
		s.pending = append([]byte(nil), b.backlog...)
		s.joined = true
	}
	b.subs[s] = struct{}{}
	return s
}

// run lit le flux du fournisseur et le distribue, jusqu'à sa fin ou au départ du dernier spectateur.
func (b *broadcast) run() {
	buf := make([]byte, hubChunk)
	var err error
	for {
		var n int
		n, err = b.body.Read(buf)
		if n > 0 {
			b.publish(buf[:n])
		}
		if err != nil {
			break
		}
	}
	b.stop(err)
}

func (b *broadcast) publish(p []byte) {
	chunk := append([]byte(nil), p...)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.backlog = append(b.backlog, chunk...)
	// Mémoire tampon taillée d'un coup quand elle atteint le double de sa taille (et non à chaque morceau : recopier
	// 3 Mo à chaque lecture du flux coûtait des centaines de Mo/s de copies sur le NAS).
	if len(b.backlog) >= 2*hubBacklog {
		over := len(b.backlog) - hubBacklog
		// On retire des paquets TS entiers : le flux gardé commence toujours au début d'un paquet.
		over += (tsPacket - over%tsPacket) % tsPacket
		b.backlog = append(make([]byte, 0, 2*hubBacklog), b.backlog[min(over, len(b.backlog)):]...)
	}
	for s := range b.subs {
		if s.queued.Load()+int64(len(chunk)) > hubMaxPending {
			delete(b.subs, s)
			s.finish(ErrSlowViewer)
			continue
		}
		select {
		case s.ch <- chunk:
			s.queued.Add(int64(len(chunk)))
		default:
			delete(b.subs, s)
			s.finish(ErrSlowViewer)
		}
	}
}

// stop termine la diffusion : spectateurs prévenus, connexion libérée.
func (b *broadcast) stop(err error) {
	b.hub.mu.Lock()
	if b.hub.m[b.key] == b {
		delete(b.hub.m, b.key)
	}
	b.hub.mu.Unlock()
	b.mu.Lock()
	left := b.done // fermée par le départ du dernier spectateur (Sub.Close), pas par le fournisseur
	b.done = true
	for s := range b.subs {
		delete(b.subs, s)
		s.finish(io.EOF)
	}
	b.mu.Unlock()
	_ = b.body.Close()
	if b.release != nil {
		b.release()
	}
	if left {
		slog.Info("direct : diffusion fermée, plus de spectateur", "chaîne", b.key)
	} else {
		slog.Warn("direct : diffusion interrompue par le fournisseur", "chaîne", b.key, "err", err)
	}
}

// finish ferme le canal du spectateur (une seule fois) ; err est rendue après les données déjà reçues.
func (s *Sub) finish(err error) {
	s.once.Do(func() {
		s.err = err
		close(s.ch)
	})
}

// Joined indique que le spectateur a rejoint une diffusion en cours (il reçoit d'abord les dernières secondes).
func (s *Sub) Joined() bool { return s.joined }

func (s *Sub) Read(p []byte) (int, error) {
	for len(s.pending) == 0 {
		chunk, ok := <-s.ch
		if !ok {
			return 0, s.err
		}
		s.queued.Add(-int64(len(chunk)))
		s.pending = chunk
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	return n, nil
}

// Close retire le spectateur ; le dernier qui part ferme la connexion chez le fournisseur.
func (s *Sub) Close() error {
	b := s.b
	// Même ordre de verrous que Join (diffusions, puis diffusion) : un nouveau venu ne peut pas rejoindre une
	// diffusion que le dernier spectateur est en train de fermer.
	b.hub.mu.Lock()
	b.mu.Lock()
	_, member := b.subs[s]
	delete(b.subs, s)
	last := member && len(b.subs) == 0 && !b.done
	if last {
		b.done = true
		if b.hub.m[b.key] == b {
			delete(b.hub.m, b.key)
		}
	}
	b.mu.Unlock()
	b.hub.mu.Unlock()
	s.finish(io.EOF)
	if last {
		// La lecture en cours (run) s'arrête sur cette fermeture, puis stop libère la connexion.
		_ = b.body.Close()
	}
	return nil
}
