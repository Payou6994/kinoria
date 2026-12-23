// Package xmltv reads a programme guide in XMLTV format, streamed: the provider's guide (xmltv.php) or an
// external guide chosen in the administration (often gzip-compressed).
package xmltv

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"kinoria/internal/source"
)

// Handler receives the guide content: channels (id and display names), then programmes.
type Handler = source.GuideHandler

type text struct {
	Lang string `xml:"lang,attr"`
	Text string `xml:",chardata"`
}

type rawProgramme struct {
	Start    string   `xml:"start,attr"`
	Stop     string   `xml:"stop,attr"`
	Channel  string   `xml:"channel,attr"`
	Title    []text   `xml:"title"`
	Desc     []text   `xml:"desc"`
	Category []string `xml:"category"`
}

type rawChannel struct {
	ID    string `xml:"id,attr"`
	Names []text `xml:"display-name"`
}

// Time parses an XMLTV date ("20261127180000 +0100", time zone optional).
func Time(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	for _, layout := range []string{"20060102150405 -0700", "20060102150405 -07:00", "20060102150405"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// maxGuide: largest guide read (a week of a thousand channels weighs a few hundred MB).
const maxGuide = 4 << 30

// Parse decodes an XMLTV guide, gzip-compressed or not. Programmes without a channel, without a title or with
// inconsistent dates are skipped.
func Parse(r io.Reader, h Handler) error {
	br := bufio.NewReader(r)
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		zr, err := gzip.NewReader(br)
		if err != nil {
			return fmt.Errorf("guide des programmes illisible : %w", err)
		}
		defer zr.Close()
		r = zr
	} else {
		r = br
	}
	dec := xml.NewDecoder(source.Capped(r, maxGuide)) // once decompressed: a small file can unfold without end
	dec.Strict = false
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil } // UTF-8 expected
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("guide des programmes illisible : %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "channel":
			var c rawChannel
			if err := dec.DecodeElement(&c, &se); err != nil {
				return fmt.Errorf("guide des programmes illisible : %w", err)
			}
			if h.Channel != nil && strings.TrimSpace(c.ID) != "" {
				names := make([]string, 0, len(c.Names))
				for _, n := range c.Names {
					if t := strings.TrimSpace(n.Text); t != "" {
						names = append(names, t)
					}
				}
				h.Channel(strings.TrimSpace(c.ID), names)
			}
		case "programme":
			var p rawProgramme
			if err := dec.DecodeElement(&p, &se); err != nil {
				return fmt.Errorf("guide des programmes illisible : %w", err)
			}
			start, ok1 := Time(p.Start)
			stop, ok2 := Time(p.Stop)
			ch := strings.TrimSpace(p.Channel)
			if !ok1 || !ok2 || !stop.After(start) || ch == "" || len(p.Title) == 0 {
				continue
			}
			prog := source.Programme{Channel: ch, Start: start, Stop: stop, Title: pick(p.Title)}
			if len(p.Desc) > 0 {
				prog.Description = pick(p.Desc)
			}
			if len(p.Category) > 0 {
				prog.Category = strings.TrimSpace(p.Category[0])
			}
			if prog.Title == "" || h.Programme == nil {
				continue
			}
			if err := h.Programme(prog); err != nil {
				return err
			}
		}
	}
}

// pick chooses the French text if there is one, otherwise the first.
func pick(vals []text) string {
	for _, v := range vals {
		if strings.HasPrefix(strings.ToLower(v.Lang), "fr") && strings.TrimSpace(v.Text) != "" {
			return strings.TrimSpace(v.Text)
		}
	}
	return strings.TrimSpace(vals[0].Text)
}

// client: no global timeout (a guide can be slow to arrive), but a bounded wait for the answer and FetchTimeout for
// the whole download.
var client = func() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = time.Minute
	return &http.Client{Transport: t}
}()

// FetchTimeout: longest download of a guide. The caller's context is the application's, which never ends: a guide
// server that stopped sending kept the catalogue sync « running » forever, and no sync ran any more.
const FetchTimeout = 15 * time.Minute

// Fetch downloads an external guide (http or https) and passes it to Parse.
func Fetch(ctx context.Context, url, userAgent string, h Handler) error {
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("guide des programmes : adresse invalide")
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The address may contain a token: only the host appears in the error (and therefore in the logs).
		return fmt.Errorf("guide des programmes : %s injoignable", req.URL.Host)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("guide des programmes : HTTP %d", resp.StatusCode)
	}
	return Parse(resp.Body, h)
}
