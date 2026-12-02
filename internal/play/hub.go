package play

import (
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
)

// Channel sharing: a channel's stream is opened only once at the provider, whatever the number of
// viewers. Each viewer gets a copy of the MPEG-TS stream (and has their own conversion); a viewer who
// joins midway first gets the last seconds kept in memory, to start at once. The provider connection
// closes when the last viewer leaves.

const (
	hubBacklog = 3 << 20 // bytes kept for newcomers (a few seconds of stream)
	hubChunk   = 64 << 10
	// Wait allowed per viewer, in bytes (about one minute of HD stream): the provider often sends
	// small chunks, and a native player (Kinoria TV) takes a second or two to start reading; counting in
	// chunks disconnected the player before it had started. Beyond that, the too-slow viewer is disconnected.
	hubMaxPending = 48 << 20
	hubQueue      = 1 << 14 // maximum chunks waiting (the byte limit applies first)
	tsPacket      = 188
)

// ErrSlowViewer: the viewer does not read fast enough, it is disconnected so as not to slow down the others.
var ErrSlowViewer = errors.New("spectateur trop lent")

// Hub groups the broadcasts in progress, one per channel.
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

// Sub is a viewer of a broadcast: an io.ReadCloser on the MPEG-TS stream.
type Sub struct {
	b       *broadcast
	ch      chan []byte
	pending []byte
	queued  atomic.Int64 // bytes sent to the viewer and not yet read
	joined  bool
	err     error
	once    sync.Once
}

// Viewers returns the number of viewers of a channel (0 if it is not being broadcast).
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

// Join joins a channel's broadcast, or starts it with open (which opens the stream at the provider and returns the
// function that frees the connection). open is only called if the channel is not already being broadcast.
func (h *Hub) Join(key string, open func() (io.ReadCloser, func(), error)) (*Sub, error) {
	if s := h.existing(key); s != nil {
		return s, nil
	}
	// Opening outside the lock: it may wait for another channel to free its connection (zapping), which needs
	// precisely this lock.
	body, release, err := open()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.m[key]; b != nil {
		// Another viewer opened the same channel in the meantime: join it and give back our connection.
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
	slog.Info("live: broadcast opened", "channel", key)
	return s, nil
}

// existing joins the broadcast in progress of a channel (nil if there is none).
func (h *Hub) existing(key string) *Sub {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.m[key]; b != nil {
		return b.add()
	}
	return nil
}

// add registers a viewer, with the last seconds of the stream (nil if the broadcast just ended).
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

// run reads the provider's stream and distributes it, until its end or the departure of the last viewer.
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
	// Buffer trimmed in one go when it reaches twice its size (and not at each chunk: copying
	// 3 MB at each stream read cost hundreds of MB/s of copies on the NAS).
	if len(b.backlog) >= 2*hubBacklog {
		over := len(b.backlog) - hubBacklog
		// Whole TS packets are removed: the kept stream always starts at the beginning of a packet.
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

// stop ends the broadcast: viewers notified, connection freed.
func (b *broadcast) stop(err error) {
	b.hub.mu.Lock()
	if b.hub.m[b.key] == b {
		delete(b.hub.m, b.key)
	}
	b.hub.mu.Unlock()
	b.mu.Lock()
	left := b.done // closed by the departure of the last viewer (Sub.Close), not by the provider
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
		slog.Info("live: broadcast closed, no viewers left", "channel", b.key)
	} else {
		slog.Warn("live: broadcast interrupted by the provider", "channel", b.key, "err", err)
	}
}

// finish closes the viewer's channel (only once); err is returned after the data already received.
func (s *Sub) finish(err error) {
	s.once.Do(func() {
		s.err = err
		close(s.ch)
	})
}

// Joined tells that the viewer joined a broadcast in progress (it first gets the last seconds).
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

// Close removes the viewer; the last one to leave closes the provider connection.
func (s *Sub) Close() error {
	b := s.b
	// Same lock order as Join (broadcasts, then broadcast): a newcomer cannot join a
	// broadcast the last viewer is closing.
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
		// The read in progress (run) stops on this close, then stop frees the connection.
		_ = b.body.Close()
	}
	return nil
}
