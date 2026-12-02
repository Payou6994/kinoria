package tmdb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// Recommendations returns the TMDb ids of the titles recommended for a title ("because you watched…",
// ticket #25), in TMDb's order: two pages, about forty titles.
func (c *Client) Recommendations(ctx context.Context, kind, id string) ([]string, error) {
	media := "movie"
	if kind == "series" {
		media = "tv"
	}
	var ids []string
	for page := 1; page <= 2; page++ {
		q := url.Values{"language": {c.lang}, "page": {strconv.Itoa(page)}}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/"+media+"/"+url.PathEscape(id)+"/recommendations", nil)
		if err != nil {
			return nil, err
		}
		c.authorize(req, q)
		resp, err := c.do(req)
		if err != nil {
			return nil, err
		}
		var body struct {
			Results []struct {
				ID int64 `json:"id"`
			} `json:"results"`
			TotalPages int `json:"total_pages"`
		}
		if resp.StatusCode >= 300 {
			resp.Body.Close()
			return nil, fmt.Errorf("tmdb recommandations %s %s : HTTP %d", media, id, resp.StatusCode)
		}
		err = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, r := range body.Results {
			ids = append(ids, strconv.FormatInt(r.ID, 10))
		}
		if page >= body.TotalPages {
			break
		}
	}
	return ids, nil
}
