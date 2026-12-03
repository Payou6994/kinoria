package xtream

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"kinoria/internal/source"
	"kinoria/internal/xmltv"
)

// Account programme guide: xmltv.php returns the guide of all channels in XMLTV format (often several
// tens of MB), streamed through the xmltv package.

// guideClient: no global timeout (the file can be slow to arrive), a bounded wait for the answer; the whole download
// is bounded by xmltv.FetchTimeout.
var guideClient = source.StreamClient()

// Guide reads the account's XMLTV guide. The address contains the credentials: they are masked in errors.
func (c *Client) Guide(ctx context.Context, h source.GuideHandler) error {
	ctx, cancel := context.WithTimeout(ctx, xmltv.FetchTimeout)
	defer cancel()
	if err := c.gate.wait(ctx); err != nil {
		return err
	}
	u := c.base + "/xmltv.php?" + url.Values{"username": {c.user}, "password": {c.pass}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return errors.New(c.redact(err.Error()))
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := guideClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("guide des programmes : %s", c.redact(err.Error()))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrAuth
	case resp.StatusCode >= 300:
		return fmt.Errorf("guide des programmes : HTTP %d", resp.StatusCode)
	}
	c.gate.ok()
	return xmltv.Parse(resp.Body, h)
}
