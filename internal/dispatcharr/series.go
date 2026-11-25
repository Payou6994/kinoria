package dispatcharr

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Episode décrit un épisode de série tel que Dispatcharr le connaît.
type Episode struct {
	ID        int64   `json:"id"`
	UUID      string  `json:"uuid"`
	Season    int     `json:"season"`
	Number    int     `json:"number"`
	Name      string  `json:"name"`
	Plot      string  `json:"plot,omitempty"`
	Duration  int     `json:"duration,omitempty"`
	Image     string  `json:"image,omitempty"`
	AirDate   string  `json:"airDate,omitempty"`
	Rating    float64 `json:"rating,omitempty"`
	Container string  `json:"container"`
}

// SeriesEpisodes lit les épisodes d'une série (id Dispatcharr), triés par saison puis numéro.
// Dispatcharr interroge le fournisseur la première fois puis au plus toutes les 24 h, et répond sinon depuis sa base :
// l'appelant garde le résultat et ne l'appelle qu'à la demande d'un utilisateur.
func (c *Client) SeriesEpisodes(ctx context.Context, seriesID int64) ([]Episode, error) {
	var m map[string]any
	if err := c.getJSON(ctx, fmt.Sprintf("/api/vod/series/%d/provider-info/?include_episodes=true", seriesID), &m); err != nil {
		return nil, err
	}
	return parseEpisodes(m), nil
}

func parseEpisodes(m map[string]any) []Episode {
	var out []Episode
	add := func(v any, seasonKey string) {
		e, ok := v.(map[string]any)
		if !ok {
			return
		}
		ep := Episode{
			ID:        int64(numValue(e["id"])),
			UUID:      strText(e["uuid"]),
			Season:    int(numValue(e["season_number"])),
			Number:    int(numValue(e["episode_number"])),
			Name:      strings.TrimSpace(firstText(e, "title", "name")),
			Plot:      strings.TrimSpace(firstText(e, "plot", "description")),
			Duration:  int(numValue(e["duration_secs"])),
			Image:     strText(e["movie_image"]),
			AirDate:   strText(e["air_date"]),
			Rating:    numValue(e["rating"]),
			Container: strings.ToLower(strings.TrimSpace(strText(e["container_extension"]))),
		}
		if ep.Season == 0 && seasonKey != "" {
			ep.Season, _ = strconv.Atoi(seasonKey)
		}
		if ep.Container == "" {
			ep.Container = "mp4"
		}
		if ep.ID != 0 && ep.UUID != "" {
			out = append(out, ep)
		}
	}
	switch eps := m["episodes"].(type) {
	case map[string]any: // { "1": [ … ], "2": [ … ] }
		for k, list := range eps {
			if l, ok := list.([]any); ok {
				for _, e := range l {
					add(e, k)
				}
			}
		}
	case []any:
		for _, e := range eps {
			add(e, "")
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Season != out[j].Season {
			return out[i].Season < out[j].Season
		}
		return out[i].Number < out[j].Number
	})
	return out
}

func firstText(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := strText(m[k]); s != "" {
			return s
		}
	}
	return ""
}
