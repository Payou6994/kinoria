package xtream

import (
	"context"
	"strings"

	"kinoria/internal/source"
)

// --- TV en direct ---

// LiveCategories renvoie les catégories de chaînes (get_live_categories).
func (c *Client) LiveCategories(ctx context.Context) ([]Category, error) {
	return c.categories(ctx, "get_live_categories")
}

type rawChannel struct {
	Num        Int    `json:"num"`
	Name       String `json:"name"`
	StreamID   Int    `json:"stream_id"`
	StreamType String `json:"stream_type"`
	Icon       String `json:"stream_icon"`
	EPGID      String `json:"epg_channel_id"`
	CategoryID String `json:"category_id"`
	Archive    Int    `json:"tv_archive"`
}

// Channels lit toutes les chaînes du compte avec le nom de leur catégorie (get_live_streams, en un appel).
func (c *Client) Channels(ctx context.Context) ([]source.Channel, error) {
	cats, err := c.LiveCategories(ctx)
	if err != nil {
		return nil, err
	}
	names := categoryNames(cats)
	var raw List[rawChannel]
	if err := c.call(ctx, "get_live_streams", nil, &raw); err != nil {
		return nil, err
	}
	out := make([]source.Channel, 0, len(raw))
	for _, r := range raw {
		name := strings.TrimSpace(string(r.Name))
		if r.StreamID == 0 || name == "" {
			continue
		}
		// Certains fournisseurs glissent des films ou des radios dans la liste : on ne garde que les chaînes.
		if t := strings.ToLower(string(r.StreamType)); t != "" && t != "live" {
			continue
		}
		out = append(out, source.Channel{
			Key: int64(r.StreamID), Num: int(r.Num), Name: name, Logo: strings.TrimSpace(string(r.Icon)),
			EPGID: strings.TrimSpace(string(r.EPGID)), Category: categoryName(names, string(r.CategoryID)), Archive: r.Archive > 0,
		})
	}
	return out, nil
}
