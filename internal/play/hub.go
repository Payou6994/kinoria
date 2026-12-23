package play

import (
	"context"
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
	mu      sync.Mutex
	m       map[string]*broadcast
	opening map[string]*opening // channels being opened: a second viewer waits instead of opening it again
}

// opening is a channel being opened, for the viewers who wait for it; given up when none is left.
type opening struct {
	done    chan struct{}
	waiting int // under Hub.mu
	cancel  context.CancelFunc
}

// expect counts a viewer waiting for the opening until the returned function is called or ctx ends (Hub.mu held).
func (h *Hub) expect(ctx context.Context, o *opening) func() {
	o.waiting++
	var once sync.Once
	leave := func() {
		once.Do(func() {
			h.mu.Lock()
			o.waiting--
			last := o.waiting == 0
			h.mu.Unlock()
			if last {
				o.cancel()
			}
		})
	}
	context.AfterFunc(ctx, leave)
	return leave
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

// OpenLive opens a channel at the provider and returns the function that frees the connection. ctx ends when the
// opening is given up; the stream itself outlives it.
type OpenLive func(ctx context.Context) (io.ReadCloser, func(), error)

// Join joins a channel's broadcast, or starts it with open (which opens the stream at the provider and returns the
// function that frees the connection). open is only called if the channel is not already being broadcast.
func (h *Hub) Join(ctx context.Context, key string, open OpenLive) (*Sub, error) {
	// Two viewers opening the same channel within the provider's opening time: the second waits for the first and
	// joins its broadcast, instead of asking the provider for a second connection and being refused.
	// If the first opening fails, the next viewer tries for itself.
	for {
		h.mu.Lock()
		if b := h.m[key]; b != nil {
			if s := b.add(); s != nil {
				h.mu.Unlock()
				return s, nil
			}
		}
		if err := ctx.Err(); err != nil {
			h.mu.Unlock()
			return nil, err
		}
		o := h.opening[key]
		if o == nil {
			if h.opening == nil {
				h.opening = map[string]*opening{}
			}
			octx, cancel := context.WithCancel(context.WithoutCancel(ctx))
			o = &opening{done: make(chan struct{}), cancel: cancel}
			h.opening[key] = o
			leave := h.expect(ctx, o)
			h.mu.Unlock()
			defer func() {
				h.mu.Lock()
				close(o.done)
				delete(h.opening, key)
				h.mu.Unlock()
				leave()
			}()
			return h.start(octx, key, open)
		}
		leave := h.expect(ctx, o)
		h.mu.Unlock()
		select {
		case <-o.done:
		case <-ctx.Done():
		}
		leave()
	}
}

// start opens the channel and broadcasts it, with its first viewer.
func (h *Hub) start(ctx context.Context, key string, open OpenLive) (*Sub, error) {
	// Opening outside the lock: it may wait for another channel to free its connection (zapping), which needs
	// precisely this lock.
	body, release, err := open(ctx)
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
		if n > 0 && !b.publish(buf[:n]) {
			break
		}
		if err != nil {
			break
		}
	}
	b.stop(err)
}

// publish gives a chunk to every viewer. It answers false once the broadcast is over because its last viewer was too
// slow and has just been dropped: nobody is left to close it (Sub.Close only does it for a viewer still registered), and
// the provider's connection would stay held.
func (b *broadcast) publish(p []byte) bool {
	chunk := append([]byte(nil), p...)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.backlog = append(b.backlog, chunk...)
	// Buffer trimmed in one go when it reaches twice its size (and not at each chunk: copying
	// 3 MB at each stream read cost hundreds of MB/s of copies on the NAS).
	if len(b.backlog) >= 2*hubBacklog {
		// The kept stream starts at the beginning of a TS packet: found on the sync bytes rather than counted from the
		// start, since a stream resumed after a cut may have been appended in the middle of a packet.
		over := tsSync(b.backlog, len(b.backlog)-hubBacklog)
		b.backlog = append(make([]byte, 0, 2*hubBacklog), b.backlog[min(over, len(b.backlog)):]...)
	}
	dropped := false
	for s := range b.subs {
		if s.queued.Load()+int64(len(chunk)) > hubMaxPending {
			delete(b.subs, s)
			s.finish(ErrSlowViewer)
			dropped = true
			continue
		}
		select {
		case s.ch <- chunk:
			s.queued.Add(int64(len(chunk)))
		default:
			delete(b.subs, s)
			s.finish(ErrSlowViewer)
			dropped = true
		}
	}
	if dropped && len(b.subs) == 0 {
		b.done = true // a newcomer opens the channel again (add) while run gives the connection back
	}
	return !b.done
}

// stop ends the broadcast: viewers notified, connection freed.
func (b *broadcast) stop(err error) {
	b.hub.mu.Lock()
	if b.hub.m[b.key] == b {
		delete(b.hub.m, b.key)
	}
	b.hub.mu.Unlock()
	b.mu.Lock()
	left := b.done // closed by the departure of the last viewer (Sub.Close, publish), not by the provider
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

// tsSync returns the first position from `from` where MPEG-TS packets start (sync byte 0x47 three packets in a row),
// or from rounded up to a whole packet when none is found.
func tsSync(b []byte, from int) int {
	from = max(from, 0)
	for i := from; i+2*tsPacket < len(b) && i < from+4*tsPacket; i++ {
		if b[i] == 0x47 && b[i+tsPacket] == 0x47 && b[i+2*tsPacket] == 0x47 {
			return i
		}
	}
	return from + (tsPacket-from%tsPacket)%tsPacket
}
