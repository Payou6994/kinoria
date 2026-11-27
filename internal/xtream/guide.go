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

// Guide des programmes du compte : xmltv.php renvoie le guide de toutes les chaînes au format XMLTV (souvent plusieurs
// dizaines de Mo), lu au fil de l'eau par le paquet xmltv.

// guideClient : pas de délai global (le fichier peut être long à venir), la durée est bornée par le contexte.
var guideClient = &http.Client{}

// Guide lit le guide XMLTV du compte. L'adresse contient les identifiants : ils sont masqués dans les erreurs.
func (c *Client) Guide(ctx context.Context, h source.GuideHandler) error {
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
