package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/store"
)

// fakeXtream imite un fournisseur Xtream : un film publié deux fois (HD et 4K) et une série de deux épisodes.
func fakeXtream(t *testing.T, activeCons ...string) *httptest.Server {
	t.Helper()
	api := map[string]string{
		"":                      `{"user_info":{"auth":1,"status":"Active","active_cons":"` + firstOr(activeCons, "0") + `","max_connections":"2"}}`,
		"get_vod_categories":    `[{"category_id":"1","category_name":"FR | FILMS HD"},{"category_id":"2","category_name":"FR | 4K UHD"}]`,
		"get_vod_streams":       `[{"stream_id":"101","name":"FR | Film Test (2020)","category_id":"1","container_extension":"mp4","tmdb":"777","stream_icon":"p.jpg","added":"1700000000"},{"stream_id":102,"name":"FR | Film Test 4K (2020)","category_id":"2","container_extension":"mp4","tmdb":"777","added":"1700000100"}]`,
		"get_vod_info:101":      `{"info":{"duration_secs":5400,"video":{"codec_name":"h264","width":1920,"height":800},"audio":{"codec_name":"aac","channels":2},"bitrate":4000},"movie_data":{"stream_id":101,"container_extension":"mp4"}}`,
		"get_vod_info:102":      `{"info":{"duration_secs":5400,"video":{"codec_name":"hevc","width":3840,"height":1600,"color_transfer":"smpte2084"},"audio":{"codec_name":"eac3","channels":6},"bitrate":16000},"movie_data":{"stream_id":102,"container_extension":"mp4"}}`,
		"get_series_categories": `[{"category_id":"9","category_name":"FR | SÉRIES"},{"category_id":"10","category_name":"FR | SÉRIES 4K"}]`,
		"get_series":            `[{"series_id":500,"name":"FR | Série Test","category_id":"9","cover":"c.jpg","releaseDate":"2010-01-01","last_modified":"1700000000"},{"series_id":501,"name":"FR | Série Test","category_id":"10","cover":"c.jpg","releaseDate":"2010-01-01","last_modified":"1700000000"}]`,
		"get_series_info:501":   `{"info":{"name":"Série Test"},"episodes":{"1":[{"id":"9101","episode_num":1,"title":"Pilote","container_extension":"mkv","info":{"video":{"codec_name":"hevc","width":3840,"height":2160,"color_transfer":"smpte2084"}}}]}}`,
		"get_series_info:500":   `{"info":{"name":"Série Test"},"episodes":{"1":[{"id":"9001","episode_num":1,"title":"Pilote","container_extension":"mp4","info":{"duration_secs":1500,"movie_image":"https://img.test/e1.jpg"}},{"id":"9002","episode_num":2,"title":"Suite","container_extension":"mp4"}]}}`,
	}
	files := map[string][]byte{
		"/movie/u/p/101.mp4":   []byte("MOVIE101"),
		"/movie/u/p/102.mp4":   []byte("MOVIE102"),
		"/series/u/p/9001.mp4": []byte("EPISODE1"),
		"/series/u/p/9101.mkv": []byte("EPISODE1-4K"),
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/player_api.php" {
			q := r.URL.Query()
			if q.Get("username") != "u" || q.Get("password") != "p" {
				w.Write([]byte(`{"user_info":{"auth":0}}`))
				return
			}
			key := q.Get("action")
			if id := q.Get("vod_id") + q.Get("series_id"); id != "" {
				key += ":" + id
			}
			body, ok := api[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write([]byte(body))
			return
		}
		data, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "f.mp4", time.Time{}, bytes.NewReader(data))
	}))
}

func TestXtreamSourceEndToEnd(t *testing.T) {
	ctx := context.Background()
	prov := fakeXtream(t)
	defer prov.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, app.Settings{XtreamURL: prov.URL, XtreamUser: "u", XtreamPassword: "p", SyncInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Syncer.Run(ctx) || a.Syncer.Status().Error != "" {
		t.Fatalf("synchro : %+v", a.Syncer.Status())
	}
	if s := a.Syncer.Status(); s.Movies != 1 || s.Series != 1 {
		t.Fatalf("1 film (2 publications regroupées) et 1 série attendus : %+v", s)
	}
	srv := httptest.NewServer(New(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}}))
	defer srv.Close()
	c := newClient(t, srv)
	if code, body := c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`); code != 201 {
		t.Fatalf("setup : %d %s", code, body)
	}
	// Administration : état du compte, catégories, test d'un compte, réglages sans secret.
	if code, body := c.do("GET", "/api/admin/status", ""); code != 200 || !strings.Contains(body, "0 connexion(s) active(s) sur 2") ||
		!strings.Contains(body, `"streams":{"active":0,"max":2}`) {
		t.Fatalf("état : %d %s", code, body)
	}
	if code, body := c.do("GET", "/api/admin/categories", ""); code != 200 || !strings.Contains(body, `{"name":"FR | 4K UHD","count":1}`) || !strings.Contains(body, `{"name":"FR | SÉRIES","count":1}`) {
		t.Fatalf("catégories : %d %s", code, body)
	}
	if code, body := c.do("POST", "/api/admin/test/xtream", fmt.Sprintf(`{"url":%q,"user":"u","password":"p"}`, prov.URL)); code != 200 || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("test du compte : %d %s", code, body)
	}
	if code, body := c.do("POST", "/api/admin/test/xtream", fmt.Sprintf(`{"url":%q,"user":"u","password":"faux"}`, prov.URL)); code != 200 || !strings.Contains(body, `"ok":false`) {
		t.Fatalf("mauvais mot de passe : %d %s", code, body)
	}
	if code, body := c.do("POST", "/api/admin/test/xtream/categories", fmt.Sprintf(`{"url":%q,"user":"u","password":"p"}`, prov.URL)); code != 200 ||
		!strings.Contains(body, `"name":"FR | 4K UHD"`) {
		t.Fatalf("aperçu des catégories : %d %s", code, body)
	}
	if code, body := c.do("GET", "/api/admin/settings", ""); code != 200 || !strings.Contains(body, `"xtreamUser":"u"`) ||
		!strings.Contains(body, `"xtreamPasswordSet":true`) || strings.Contains(body, `"xtreamPassword":`) {
		t.Fatalf("réglages : %d %s", code, body)
	}

	movie := titleID(t, st, "Film Test")
	series := titleID(t, st, "Série Test")

	// Versions : HD par défaut, 4K au choix, qualité lue dans get_vod_info.
	code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/sources", movie), "")
	var srcs struct {
		Sources []struct {
			ID      int64  `json:"id"`
			Label   string `json:"label"`
			Default bool   `json:"default"`
		} `json:"sources"`
	}
	if code != 200 || json.Unmarshal([]byte(body), &srcs) != nil || len(srcs.Sources) != 2 {
		t.Fatalf("versions : %d %s", code, body)
	}
	if srcs.Sources[0].ID != 102 || srcs.Sources[0].Label != "4K · HDR10" || srcs.Sources[1].ID != 101 || srcs.Sources[1].Label != "HD 1080p" || !srcs.Sources[1].Default {
		t.Fatalf("étiquettes et version par défaut : %s", body)
	}

	// Lecture directe (MP4) de chaque version, via la source Xtream.
	for src, want := range map[string]string{"": "MOVIE101", "?source=101": "MOVIE101", "?source=102": "MOVIE102"} {
		if code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/stream%s", movie, src), ""); code != 200 || body != want {
			t.Fatalf("flux %q : %d %q", src, code, body)
		}
	}
	code, body = c.do("GET", fmt.Sprintf("/api/titles/%d/play", movie), "")
	if code != 200 || !strings.Contains(body, `"mode":"direct"`) || !strings.Contains(body, `"duration":5400`) {
		t.Fatalf("play : %d %s", code, body)
	}
	// Navigateur sans son Dolby (ac3=0) : MP4 au son E-AC3 converti, MP4 au son AAC toujours lu tel quel.
	if code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/play?source=102&ac3=0", movie), ""); code != 200 || !strings.Contains(body, `"mode":"remux"`) {
		t.Fatalf("MP4 E-AC3 sans son Dolby : %d %s", code, body)
	}
	if code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/play?source=101&ac3=0", movie), ""); code != 200 || !strings.Contains(body, `"mode":"direct"`) {
		t.Fatalf("MP4 AAC : %d %s", code, body)
	}

	// Série : épisodes depuis get_series_info, lecture d'un épisode, vignette relayée.
	code, body = c.do("GET", fmt.Sprintf("/api/titles/%d/episodes", series), "")
	if code != 200 || !strings.Contains(body, `"id":9001`) || !strings.Contains(body, `"id":9002`) ||
		!strings.Contains(body, fmt.Sprintf(`/api/titles/%d/episodes/9001/image`, series)) || strings.Contains(body, "img.test") {
		t.Fatalf("épisodes : %d %s", code, body)
	}
	if code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/episodes/9001/stream", series), ""); code != 200 || body != "EPISODE1" {
		t.Fatalf("épisode : %d %q", code, body)
	}
	// Versions de la série : la publication 4K se choisit au niveau de la série, et l'épisode garde son identifiant.
	if code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/sources", series), ""); code != 200 || !strings.Contains(body, `"id":501,"label":"4K"`) ||
		!strings.Contains(body, `"id":500`) {
		t.Fatalf("versions de la série : %d %s", code, body)
	}
	for q, want := range map[string]string{"?source=501&direct=1": "EPISODE1-4K", "?best=1&direct=1": "EPISODE1-4K", "?source=500": "EPISODE1"} {
		if code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/episodes/9001/stream%s", series, q), ""); code != 200 || body != want {
			t.Fatalf("épisode %s : %d %q", q, code, body)
		}
	}
	if code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/episodes/9001/play?source=501", series), ""); code != 200 ||
		!strings.Contains(body, `"resolution":"4K"`) || !strings.Contains(body, `"id":9001`) {
		t.Fatalf("épisode 4K : %d %s", code, body)
	}
	// Les identifiants du fournisseur ne sortent jamais vers le navigateur.
	for _, path := range []string{fmt.Sprintf("/api/titles/%d/play", movie), fmt.Sprintf("/api/titles/%d/episodes/9001/play", series)} {
		if _, body := c.do("GET", path, ""); strings.Contains(body, prov.URL) || strings.Contains(body, "/u/p/") {
			t.Fatalf("adresse du fournisseur exposée par %s : %s", path, body)
		}
	}
}

func titleID(t *testing.T, st *store.Store, name string) int64 {
	t.Helper()
	res, err := st.Search(context.Background(), name, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Name == name {
			return r.ID
		}
	}
	t.Fatalf("titre %q introuvable : %+v", name, res)
	return 0
}

func firstOr(v []string, def string) string {
	if len(v) > 0 {
		return v[0]
	}
	return def
}

// Abonnement plein (TV en direct ou autre appareil sur le même compte) : la nouvelle lecture est refusée proprement.
func TestXtreamRefusesWhenAccountIsFull(t *testing.T) {
	ctx := context.Background()
	prov := fakeXtream(t, "2")
	defer prov.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := app.New(ctx, st, app.Settings{XtreamURL: prov.URL, XtreamUser: "u", XtreamPassword: "p", SyncInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	a.Syncer.Run(ctx)
	srv := httptest.NewServer(New(st, a, fstest.MapFS{"index.html": {Data: []byte("x")}}))
	defer srv.Close()
	c := newClient(t, srv)
	c.do("POST", "/api/setup", `{"username":"admin","password":"motdepasse1"}`)
	code, body := c.do("GET", fmt.Sprintf("/api/titles/%d/stream", titleID(t, st, "Film Test")), "")
	if code != http.StatusConflict || !strings.Contains(body, "utilisées hors de Kinoria") {
		t.Fatalf("compte plein : %d %s", code, body)
	}
}
