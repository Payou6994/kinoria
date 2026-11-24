package dispatcharr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

const pageSize = 100

type Client struct {
	base string
	user string
	pass string
	http *http.Client

	mu      sync.Mutex
	access  string
	refresh string
}

func New(base, user, pass string) *Client {
	return &Client{base: base, user: user, pass: pass, http: &http.Client{Timeout: 60 * time.Second}}
}

type page struct {
	Count   int              `json:"count"`
	Next    *string          `json:"next"`
	Results []map[string]any `json:"results"`
}

// EachPage parcourt une liste paginée DRF (/api/vod/movies/, /api/vod/series/…).
func (c *Client) EachPage(ctx context.Context, path string, fn func(items []map[string]any, total int) error) error {
	for n := 1; ; n++ {
		q := url.Values{"page_size": {strconv.Itoa(pageSize)}, "page": {strconv.Itoa(n)}}
		var p page
		if err := c.getJSON(ctx, path+"?"+q.Encode(), &p); err != nil {
			return fmt.Errorf("%s page %d: %w", path, n, err)
		}
		if err := fn(p.Results, p.Count); err != nil {
			return err
		}
		if p.Next == nil || len(p.Results) == 0 {
			return nil
		}
	}
}

var errUnauthorized = errors.New("unauthorized")

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := c.token(ctx, attempt > 0)
		if err != nil {
			return err
		}
		err = c.do(ctx, http.MethodGet, path, tok, nil, out)
		if !errors.Is(err, errUnauthorized) {
			return err
		}
	}
	return errUnauthorized
}

func (c *Client) token(ctx context.Context, renew bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.access != "" && !renew {
		return c.access, nil
	}
	if c.refresh != "" {
		var r struct {
			Access string `json:"access"`
		}
		if err := c.do(ctx, http.MethodPost, "/api/accounts/token/refresh/", "", map[string]string{"refresh": c.refresh}, &r); err == nil && r.Access != "" {
			c.access = r.Access
			return c.access, nil
		}
	}
	var r struct {
		Access  string `json:"access"`
		Refresh string `json:"refresh"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/accounts/token/", "", map[string]string{"username": c.user, "password": c.pass}, &r); err != nil {
		return "", fmt.Errorf("login dispatcharr: %w", err)
	}
	c.access, c.refresh = r.Access, r.Refresh
	return c.access, nil
}

func (c *Client) do(ctx context.Context, method, path, tok string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errUnauthorized
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, b)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Test se connecte et renvoie le nombre de films et de séries vus par Dispatcharr.
func (c *Client) Test(ctx context.Context) (movies, series int, err error) {
	var p page
	if err = c.getJSON(ctx, "/api/vod/movies/?page_size=1", &p); err != nil {
		return 0, 0, err
	}
	movies = p.Count
	if err = c.getJSON(ctx, "/api/vod/series/?page_size=1", &p); err != nil {
		return 0, 0, err
	}
	return movies, p.Count, nil
}
