package xtream

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"kinoria/internal/source"
)

// Guide des programmes : xmltv.php renvoie le guide de toutes les chaînes du compte au format XMLTV (souvent plusieurs
// dizaines de Mo). Il est lu au fil de l'eau, programme par programme, sans être gardé en mémoire.

// guideClient : pas de délai global (le fichier peut être long à venir), la durée est bornée par le contexte.
var guideClient = &http.Client{}

// xmltvTime lit une date XMLTV (« 20261127180000 +0100 », fuseau facultatif).
func xmltvTime(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	for _, layout := range []string{"20060102150405 -0700", "20060102150405 -07:00", "20060102150405"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

type xmltvProgramme struct {
	Start   string `xml:"start,attr"`
	Stop    string `xml:"stop,attr"`
	Channel string `xml:"channel,attr"`
	Title   []struct {
		Lang string `xml:"lang,attr"`
		Text string `xml:",chardata"`
	} `xml:"title"`
	Desc []struct {
		Lang string `xml:"lang,attr"`
		Text string `xml:",chardata"`
	} `xml:"desc"`
	Category []string `xml:"category"`
}

// Guide lit le guide XMLTV du compte et passe chaque programme à fn (dans l'ordre du fichier).
func (c *Client) Guide(ctx context.Context, fn func(source.Programme) error) error {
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
	return parseXMLTV(resp.Body, fn)
}

// parseXMLTV décode un flux XMLTV programme par programme. Les programmes sans chaîne, sans titre ou aux dates
// illisibles sont ignorés.
func parseXMLTV(r io.Reader, fn func(source.Programme) error) error {
	dec := xml.NewDecoder(r)
	dec.Strict = false
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil } // UTF-8 attendu ; latin-1 lu tel quel
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("guide des programmes illisible : %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "programme" {
			continue
		}
		var p xmltvProgramme
		if err := dec.DecodeElement(&p, &se); err != nil {
			return fmt.Errorf("guide des programmes illisible : %w", err)
		}
		start, ok1 := xmltvTime(p.Start)
		stop, ok2 := xmltvTime(p.Stop)
		ch := strings.TrimSpace(p.Channel)
		if !ok1 || !ok2 || !stop.After(start) || ch == "" || len(p.Title) == 0 {
			continue
		}
		prog := source.Programme{Channel: ch, Start: start, Stop: stop, Title: pickLang(p.Title)}
		if len(p.Desc) > 0 {
			prog.Description = pickLang(p.Desc)
		}
		if len(p.Category) > 0 {
			prog.Category = strings.TrimSpace(p.Category[0])
		}
		if prog.Title == "" {
			continue
		}
		if err := fn(prog); err != nil {
			return err
		}
	}
}

// pickLang choisit le texte en français s'il existe, sinon le premier.
func pickLang(vals []struct {
	Lang string `xml:"lang,attr"`
	Text string `xml:",chardata"`
}) string {
	for _, v := range vals {
		if strings.HasPrefix(strings.ToLower(v.Lang), "fr") && strings.TrimSpace(v.Text) != "" {
			return strings.TrimSpace(v.Text)
		}
	}
	return strings.TrimSpace(vals[0].Text)
}
