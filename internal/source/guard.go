package source

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// What a provider or a playlist answers (redirect, segment list) can name any address. The address the administrator
// chose is trusted, the others are reached on the Internet only, unless the provider itself is on the local network.

// ErrTooLarge: an answer beyond any plausible size.
var ErrTooLarge = errors.New("réponse trop volumineuse")

// Capped reads r up to n bytes, then fails with ErrTooLarge.
func Capped(r io.Reader, n int64) io.Reader { return &capped{r: r, left: n} }

type capped struct {
	r    io.Reader
	left int64
}

func (c *capped) Read(p []byte) (int, error) {
	if int64(len(p)) > c.left+1 {
		p = p[:c.left+1]
	}
	n, err := c.r.Read(p)
	if int64(n) > c.left {
		n, c.left = int(c.left), 0
		return n, ErrTooLarge
	}
	c.left -= int64(n)
	return n, err
}

// providerDial opens the connections asked for by the provider whose configured address is base.
func providerDial(base string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	own := ""
	if u, err := url.Parse(strings.TrimSpace(base)); err == nil {
		own = u.Hostname()
	}
	trusted := &net.Dialer{Timeout: 10 * time.Second}
	public := &net.Dialer{Timeout: 10 * time.Second, Control: PublicOnly}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if own != "" && strings.EqualFold(host, own) {
			return trusted.DialContext(ctx, network, addr)
		}
		c, err := public.DialContext(ctx, network, addr)
		if errors.Is(err, ErrLocalAddress) && isLocal(ctx, own) {
			return trusted.DialContext(ctx, network, addr)
		}
		return c, err
	}
}

// isLocal tells whether a host is on the local network.
func isLocal(ctx context.Context, host string) bool {
	if host == "" {
		return false
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return false
	}
	for _, ip := range ips {
		if PublicOnly("", netip.AddrPortFrom(ip, 1).String(), nil) != nil {
			return true
		}
	}
	return false
}

// ProviderTransport: connections to the provider configured at base, and to the addresses it sends to.
func ProviderTransport(base string) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	if u, err := url.Parse(strings.TrimSpace(base)); err == nil {
		if p, err := http.ProxyFromEnvironment(&http.Request{URL: u}); err == nil && p != nil {
			return t // a proxy of the administrator's makes the connections
		}
	}
	t.Proxy = nil
	t.DialContext = providerDial(base)
	return t
}

// ProviderClient is StreamClient for the provider configured at base (see ProviderTransport).
func ProviderClient(base string) *http.Client {
	t := ProviderTransport(base)
	t.ResponseHeaderTimeout = StreamHeaderTimeout
	return &http.Client{Transport: t}
}

// Proxy is an HTTP proxy on the loopback interface, for a program that makes its own requests (ffmpeg).
type Proxy struct {
	URL   string
	srv   *http.Server
	mu    sync.Mutex
	conns map[net.Conn]struct{} // tunnels, which the server no longer follows; nil once closed
}

// GuardedProxy starts a proxy that follows ProviderTransport's rule for the provider configured at base.
func GuardedProxy(base string) (*Proxy, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	t := ProviderTransport(base)
	forward := &httputil.ReverseProxy{Transport: t, Rewrite: func(*httputil.ProxyRequest) {}, FlushInterval: -1,
		// Not logged: the program says itself what it could not read, and addresses may hold credentials.
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) }}
	p := &Proxy{URL: "http://" + l.Addr().String(), conns: map[net.Conn]struct{}{}}
	p.srv = &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodConnect:
			p.tunnel(w, r, providerDial(base))
		case r.URL.IsAbs():
			forward.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})}
	p.srv.RegisterOnShutdown(t.CloseIdleConnections)
	go func() { _ = p.srv.Serve(l) }()
	return p, nil
}

func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request, dial func(context.Context, string, string) (net.Conn, error)) {
	up, err := dial(r.Context(), "tcp", r.Host)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer up.Close()
	h, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "tunnel impossible", http.StatusInternalServerError)
		return
	}
	down, buf, err := h.Hijack()
	if err != nil {
		return
	}
	defer down.Close()
	if !p.follow(up, down) {
		return
	}
	defer p.unfollow(up, down)
	if _, err := io.WriteString(down, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, buf); done <- struct{}{} }()
	go func() { _, _ = io.Copy(down, up); done <- struct{}{} }()
	<-done // one side is over: closing both ends the other copy
}

func (p *Proxy) follow(cs ...net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conns == nil {
		return false
	}
	for _, c := range cs {
		p.conns[c] = struct{}{}
	}
	return true
}

func (p *Proxy) unfollow(cs ...net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range cs {
		delete(p.conns, c)
	}
}

// Close stops the proxy and cuts what goes through it.
func (p *Proxy) Close() {
	_ = p.srv.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}
