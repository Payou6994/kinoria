package api

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"hash/fnv"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"kinoria/internal/source"
	"kinoria/internal/store"
)

// Xtream Codes output (ticket #230): Kinoria answers like an Xtream Codes server, so that third-party players
// (Infuse, TiviMate, the players of LG and Samsung TVs…) use its catalogue and channels with its accounts, connection
// sharing and limits. They sign in with the account's username and a profile's app password (store/apppasswords.go);
// playback goes through Kinoria's own streams, in their « original file » mode (direct=1).
//
// Movies and series are grouped by Kinoria's genres, one entry per title (its versions grouped); channels keep the
// provider's categories. Images and streams carry the credentials in their address, as Xtream clients expect.

// xtreamUser checks the credentials of an Xtream request; nil when they are wrong (attempts slowed down per username).
func (s *Server) xtreamUser(r *http.Request, username, password string) *store.User {
	key := "xtream:" + strings.ToLower(username)
	if s.limit.blocked(key) > 0 {
		return nil
	}
	u, err := s.st.AppPasswordUser(r.Context(), username, password)
	if err != nil || u == nil {
		if err == nil {
			s.limit.failed(key)
		}
		return nil
	}
	s.limit.reset(key)
	return u
}

// asUser: the request as made by this account and profile, with these path values and this query.
func asUser(r *http.Request, u *store.User, path map[string]string, query url.Values) *http.Request {
	r2 := r.Clone(context.WithValue(r.Context(), userKey, u))
	for k, v := range path {
		r2.SetPathValue(k, v)
	}
	r2.URL.RawQuery = query.Encode()
	return r2
}

// xtreamBase: address of this server as the player reached it (scheme and host).
func xtreamBase(r *http.Request) string {
	scheme := "http"
	if secureRequest(r) {
		scheme = "https"
	}
	host := r.Host
	if fh := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); fh != "" {
		host = fh
	}
	return scheme + "://" + host
}

// categoryID: stable numeric id of a category name (Xtream clients expect numbers).
func categoryID(name string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return strconv.FormatUint(uint64(h.Sum32()%1_000_000_000), 10)
}

func splitGenres(g string) []string {
	var out []string
	for _, p := range strings.Split(g, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func hms(secs int) string {
	return fmt.Sprintf("%02d:%02d:%02d", secs/3600, secs/60%60, secs%60)
}

func ratingText(v float64) string {
	if v <= 0 {
		return ""
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

// xtreamCatalog: the titles of a kind that this account and profile may see, and a file extension per title.
func (s *Server) xtreamCatalog(r *http.Request, kind string) ([]store.Title, map[int64]string, error) {
	all, err := s.memo("xtream|titles|"+kind, func() (any, error) { return s.st.CatalogTitles(r.Context(), kind) })
	if err != nil {
		return nil, nil, err
	}
	exts, err := s.memo("xtream|containers|"+kind, func() (any, error) { return s.st.Containers(r.Context(), kind) })
	if err != nil {
		return nil, nil, err
	}
	v := s.viewer(r)
	if kind == "movie" && v.rights.NoMovies || kind == "series" && v.rights.NoSeries {
		return nil, nil, nil
	}
	return v.filter(all.([]store.Title)), exts.(map[int64]string), nil
}

// image: absolute address of a title image for a player (TMDb images directly, the provider's through the relay).
func (s *Server) xtreamImage(base, user, pass, img string, kind string, id int64) string {
	switch {
	case img == "":
		return ""
	case strings.HasPrefix(img, "https://"), strings.HasPrefix(img, "http://"):
		return img
	}
	return fmt.Sprintf("%s/images/%s/%s/%s/%d", base, url.PathEscape(user), url.PathEscape(pass), kind, id)
}

type xtreamCategory struct {
	ID       string `json:"category_id"`
	Name     string `json:"category_name"`
	ParentID int    `json:"parent_id"`
}

// genreCategories: the genres of these titles, most populated first.
func genreCategories(titles []store.Title) []xtreamCategory {
	count := map[string]int{}
	for _, t := range titles {
		for _, g := range splitGenres(t.Genres) {
			count[g]++
		}
	}
	names := make([]string, 0, len(count))
	for g := range count {
		names = append(names, g)
	}
	sort.Slice(names, func(i, j int) bool {
		if count[names[i]] != count[names[j]] {
			return count[names[i]] > count[names[j]]
		}
		return names[i] < names[j]
	})
	out := make([]xtreamCategory, len(names))
	for i, g := range names {
		out[i] = xtreamCategory{ID: categoryID(g), Name: g}
	}
	return out
}

// inCategory: the title has the genre whose id is cat (every title when cat is empty).
func inCategory(t *store.Title, cat string) bool {
	if cat == "" {
		return true
	}
	for _, g := range splitGenres(t.Genres) {
		if categoryID(g) == cat {
			return true
		}
	}
	return false
}

func genreIDs(t *store.Title) (first string, all []string) {
	for _, g := range splitGenres(t.Genres) {
		all = append(all, categoryID(g))
	}
	if len(all) > 0 {
		first = all[0]
	}
	return first, all
}

// playerAPI: GET /player_api.php?username=…&password=…[&action=…] — the Xtream Codes API.
func (s *Server) playerAPI(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	user, pass := q.Get("username"), q.Get("password")
	u := s.xtreamUser(r, user, pass)
	if u == nil {
		writeJSON(w, map[string]any{"user_info": map[string]any{"auth": 0}})
		return
	}
	r = asUser(r, u, nil, q)
	base := xtreamBase(r)
	switch q.Get("action") {
	case "":
		s.xtreamInfo(w, r, u, user, pass, base)
	case "get_vod_categories", "get_series_categories":
		kind := "movie"
		if q.Get("action") == "get_series_categories" {
			kind = "series"
		}
		titles, _, err := s.xtreamCatalog(r, kind)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, genreCategories(titles))
	case "get_vod_streams":
		s.xtreamMovies(w, r, user, pass, base, q.Get("category_id"))
	case "get_vod_info":
		s.xtreamMovieInfo(w, r, user, pass, base, q.Get("vod_id"))
	case "get_series":
		s.xtreamSeries(w, r, user, pass, base, q.Get("category_id"))
	case "get_series_info":
		s.xtreamSeriesInfo(w, r, user, pass, base, q.Get("series_id"))
	case "get_live_categories":
		s.xtreamLiveCategories(w, r)
	case "get_live_streams":
		s.xtreamChannels(w, r, user, pass, base, q.Get("category_id"))
	case "get_short_epg", "get_simple_data_table":
		s.xtreamEPG(w, r, q.Get("stream_id"), q.Get("limit"), q.Get("action") == "get_simple_data_table")
	default:
		writeJSON(w, []any{})
	}
}

func (s *Server) xtreamInfo(w http.ResponseWriter, r *http.Request, u *store.User, user, pass, base string) {
	proto, port := "http", "80"
	if secureRequest(r) {
		proto, port = "https", "443"
	}
	host := strings.TrimPrefix(base, proto+"://")
	if h, p, err := net.SplitHostPort(host); err == nil {
		host, port = h, p
	}
	limit := u.Effective().MaxStreams
	if limit == 0 {
		limit = max(s.app.StreamLimit(r.Context()), 1)
	}
	now := time.Now()
	writeJSON(w, map[string]any{
		"user_info": map[string]any{
			"username": user, "password": pass, "message": "", "auth": 1, "status": "Active", "exp_date": nil,
			"is_trial": "0", "active_cons": "0", "created_at": strconv.FormatInt(u.CreatedAt, 10),
			"max_connections": strconv.Itoa(limit), "allowed_output_formats": []string{"ts"},
		},
		"server_info": map[string]any{
			"url": host, "port": port, "https_port": port, "server_protocol": proto, "rtmp_port": "0",
			"timezone": now.Location().String(), "timestamp_now": now.Unix(), "time_now": now.Format("2006-01-02 15:04:05"),
			"process": true,
		},
	})
}

func (s *Server) xtreamMovies(w http.ResponseWriter, r *http.Request, user, pass, base, cat string) {
	titles, exts, err := s.xtreamCatalog(r, "movie")
	if err != nil {
		fail(w, err)
		return
	}
	out := []map[string]any{}
	for i := range titles {
		t := &titles[i]
		if !inCategory(t, cat) {
			continue
		}
		first, all := genreIDs(t)
		out = append(out, map[string]any{
			"num": len(out) + 1, "name": t.Name, "stream_type": "movie", "stream_id": t.ID,
			"stream_icon": s.xtreamImage(base, user, pass, t.Poster, "poster", t.ID),
			"rating":      ratingText(t.Rating), "rating_5based": t.Rating / 2, "added": strconv.FormatInt(t.AddedAt, 10),
			"is_adult": 0, "category_id": first, "category_ids": all, "container_extension": extOr(exts[t.ID], "mkv"),
			"custom_sid": "", "direct_source": "", "tmdb": t.TMDBID, "year": yearText(t.Year),
		})
	}
	writeJSON(w, out)
}

func extOr(ext, def string) string {
	ext = strings.TrimPrefix(strings.ToLower(ext), ".")
	if ext == "" || len(ext) > 5 {
		return def
	}
	return ext
}

func yearText(y int) string {
	if y <= 0 {
		return ""
	}
	return strconv.Itoa(y)
}

// xtreamTitle: a title this account may see, by its id as a string.
func (s *Server) xtreamTitle(r *http.Request, id, kind string) *store.Title {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return nil
	}
	t, err := s.st.Get(r.Context(), n)
	if err != nil || t == nil || t.Kind != kind || !s.viewer(r).allows(t) {
		return nil
	}
	return t
}

func backdrops(t *store.Title) []string {
	// Backdrops are TMDb images (absolute); the provider's relay only serves posters.
	if strings.HasPrefix(t.Backdrop, "https://") || strings.HasPrefix(t.Backdrop, "http://") {
		return []string{t.Backdrop}
	}
	return []string{}
}

func titleInfo(s *Server, base, user, pass string, t *store.Title) map[string]any {
	trailer := ""
	if strings.Contains(t.Trailer, "youtube") || !strings.Contains(t.Trailer, "/") {
		trailer = t.Trailer
		if i := strings.LastIndexAny(trailer, "=/"); i >= 0 {
			trailer = trailer[i+1:]
		}
	}
	return map[string]any{
		"name": t.Name, "o_name": t.Name, "plot": t.Description, "description": t.Description,
		"cover_big": s.xtreamImage(base, user, pass, t.Poster, "poster", t.ID), "movie_image": s.xtreamImage(base, user, pass, t.Poster, "poster", t.ID),
		"cover":         s.xtreamImage(base, user, pass, t.Poster, "poster", t.ID),
		"backdrop_path": backdrops(t), "youtube_trailer": trailer,
		"director": strings.Join(t.Directors, ", "), "cast": strings.Join(t.Cast, ", "), "actors": strings.Join(t.Cast, ", "),
		"genre": strings.Join(splitGenres(t.Genres), ", "), "releasedate": yearText(t.Year), "releaseDate": yearText(t.Year),
		"rating": ratingText(t.Rating), "rating_5based": t.Rating / 2, "tmdb_id": t.TMDBID,
		"duration_secs": t.Duration, "duration": hms(t.Duration), "episode_run_time": strconv.Itoa(t.Duration / 60),
	}
}

func (s *Server) xtreamMovieInfo(w http.ResponseWriter, r *http.Request, user, pass, base, id string) {
	t := s.xtreamTitle(r, id, "movie")
	if t == nil {
		writeJSON(w, map[string]any{"info": []any{}, "movie_data": []any{}})
		return
	}
	_, exts, err := s.xtreamCatalog(r, "movie")
	if err != nil {
		fail(w, err)
		return
	}
	first, _ := genreIDs(t)
	writeJSON(w, map[string]any{
		"info": titleInfo(s, base, user, pass, t),
		"movie_data": map[string]any{"stream_id": t.ID, "name": t.Name, "added": strconv.FormatInt(t.AddedAt, 10),
			"category_id": first, "container_extension": extOr(exts[t.ID], "mkv"), "custom_sid": "", "direct_source": ""},
	})
}

func (s *Server) xtreamSeries(w http.ResponseWriter, r *http.Request, user, pass, base, cat string) {
	titles, _, err := s.xtreamCatalog(r, "series")
	if err != nil {
		fail(w, err)
		return
	}
	out := []map[string]any{}
	for i := range titles {
		t := &titles[i]
		if !inCategory(t, cat) {
			continue
		}
		first, all := genreIDs(t)
		item := titleInfo(s, base, user, pass, t)
		item["num"], item["series_id"], item["category_id"], item["category_ids"] = len(out)+1, t.ID, first, all
		item["last_modified"] = strconv.FormatInt(t.AddedAt, 10)
		out = append(out, item)
	}
	writeJSON(w, out)
}

func (s *Server) xtreamSeriesInfo(w http.ResponseWriter, r *http.Request, user, pass, base, id string) {
	t := s.xtreamTitle(r, id, "series")
	src := s.app.Source()
	if t == nil || src == nil {
		writeJSON(w, map[string]any{"seasons": []any{}, "info": []any{}, "episodes": map[string]any{}})
		return
	}
	// Reading the episodes is a call to the provider (cached): the player asked for this series.
	eps, err := s.loadEpisodes(r.Context(), t, src)
	if err != nil {
		fail(w, err)
		return
	}
	bySeason := map[string][]map[string]any{}
	var seasons []int
	for _, e := range eps {
		key := strconv.Itoa(e.Season)
		if _, ok := bySeason[key]; !ok {
			seasons = append(seasons, e.Season)
		}
		img := e.Image
		if img != "" && !strings.HasPrefix(img, "https://image.tmdb.org/") {
			img = fmt.Sprintf("%s/images/%s/%s/episode/%d/%d", base, url.PathEscape(user), url.PathEscape(pass), t.ID, e.ID)
		}
		bySeason[key] = append(bySeason[key], map[string]any{
			"id": strconv.FormatInt(e.ID, 10), "episode_num": e.Number, "title": episodeTitle(e), "season": e.Season,
			"container_extension": extOr(e.Container, "mkv"), "custom_sid": "", "added": strconv.FormatInt(t.AddedAt, 10),
			"direct_source": "",
			"info": map[string]any{"duration_secs": e.Duration, "duration": hms(e.Duration), "plot": e.Plot,
				"movie_image": img, "rating": ratingText(e.Rating), "releasedate": e.AirDate, "name": e.Name},
		})
	}
	sort.Ints(seasons)
	seasonList := make([]map[string]any, len(seasons))
	for i, n := range seasons {
		seasonList[i] = map[string]any{"season_number": n, "name": fmt.Sprintf("Saison %d", n),
			"episode_count": len(bySeason[strconv.Itoa(n)]), "cover": s.xtreamImage(base, user, pass, t.Poster, "poster", t.ID)}
	}
	first, _ := genreIDs(t)
	info := titleInfo(s, base, user, pass, t)
	info["category_id"] = first
	writeJSON(w, map[string]any{"seasons": seasonList, "info": info, "episodes": bySeason})
}

func episodeTitle(e source.Episode) string {
	if e.Name != "" {
		return e.Name
	}
	return fmt.Sprintf("S%02dE%02d", e.Season, e.Number)
}

// xtreamChannelList: the channels this account and profile may watch, in provider order.
func (s *Server) xtreamChannelList(r *http.Request) ([]store.Channel, error) {
	snap, err := s.liveSnap(r)
	if err != nil {
		return nil, err
	}
	v := s.viewer(r)
	var out []store.Channel
	for _, c := range snap.chs {
		if v.allowsChannel(c) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Server) xtreamLiveCategories(w http.ResponseWriter, r *http.Request) {
	chs, err := s.xtreamChannelList(r)
	if err != nil {
		fail(w, err)
		return
	}
	out := []xtreamCategory{}
	seen := map[string]bool{}
	for _, c := range chs {
		if !seen[c.Category] {
			seen[c.Category] = true
			out = append(out, xtreamCategory{ID: categoryID(c.Category), Name: c.Category})
		}
	}
	writeJSON(w, out)
}

func (s *Server) logoURL(base, user, pass string, c store.Channel) string {
	if c.Logo == "" {
		return ""
	}
	return fmt.Sprintf("%s/images/%s/%s/logo/%d", base, url.PathEscape(user), url.PathEscape(pass), c.Key)
}

func (s *Server) xtreamChannels(w http.ResponseWriter, r *http.Request, user, pass, base, cat string) {
	chs, err := s.xtreamChannelList(r)
	if err != nil {
		fail(w, err)
		return
	}
	out := []map[string]any{}
	for _, c := range chs {
		id := categoryID(c.Category)
		if cat != "" && id != cat {
			continue
		}
		archive := 0
		if c.Archive {
			archive = 1
		}
		out = append(out, map[string]any{
			"num": c.Num, "name": c.Name, "stream_type": "live", "stream_id": c.Key, "stream_icon": s.logoURL(base, user, pass, c),
			"epg_channel_id": store.GuideKey(c), "added": "0", "is_adult": 0, "category_id": id, "category_ids": []string{id},
			"custom_sid": "", "tv_archive": archive, "direct_source": "", "tv_archive_duration": 0,
		})
	}
	writeJSON(w, out)
}

// xtreamEPG: get_short_epg (next programmes) and get_simple_data_table (the whole stored guide) of one channel.
func (s *Server) xtreamEPG(w http.ResponseWriter, r *http.Request, id, limit string, table bool) {
	empty := map[string]any{"epg_listings": []any{}}
	key, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		writeJSON(w, empty)
		return
	}
	c, found, err := s.st.Channel(r.Context(), key)
	if err != nil || !found || !s.viewer(r).allowsChannel(c) {
		writeJSON(w, empty)
		return
	}
	now := time.Now()
	from, to := now, now.Add(48*time.Hour)
	if table {
		from = now.Add(-24 * time.Hour)
	}
	gk := store.GuideKey(c)
	progs, err := s.st.Schedule(r.Context(), []string{gk}, from, to)
	if err != nil {
		fail(w, err)
		return
	}
	n, _ := strconv.Atoi(limit)
	if n <= 0 {
		n = 4
	}
	list := []map[string]any{}
	b64 := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }
	for i, p := range progs[gk] {
		if !table && i >= n {
			break
		}
		item := map[string]any{
			"id": strconv.Itoa(i + 1), "epg_id": gk, "channel_id": gk, "title": b64(p.Title), "description": b64(p.Description), "lang": "",
			"start": p.Start.Format("2006-01-02 15:04:05"), "end": p.Stop.Format("2006-01-02 15:04:05"),
			"start_timestamp": strconv.FormatInt(p.Start.Unix(), 10), "stop_timestamp": strconv.FormatInt(p.Stop.Unix(), 10),
		}
		if table {
			playing := 0
			if !now.Before(p.Start) && now.Before(p.Stop) {
				playing = 1
			}
			item["now_playing"], item["has_archive"] = playing, 0
		}
		list = append(list, item)
	}
	writeJSON(w, map[string]any{"epg_listings": list})
}

// xtreamM3U: GET /get.php?username=…&password=…&type=m3u_plus — channels and movies as an M3U playlist.
func (s *Server) xtreamM3U(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	user, pass := q.Get("username"), q.Get("password")
	u := s.xtreamUser(r, user, pass)
	if u == nil {
		http.Error(w, "identifiant ou mot de passe incorrect", http.StatusUnauthorized)
		return
	}
	r = asUser(r, u, nil, q)
	base := xtreamBase(r)
	chs, err := s.xtreamChannelList(r)
	if err != nil {
		fail(w, err)
		return
	}
	movies, exts, err := s.xtreamCatalog(r, "movie")
	if err != nil {
		fail(w, err)
		return
	}
	attr := func(v string) string { return strings.NewReplacer(`"`, "'", "\n", " ", "\r", " ").Replace(v) }
	line := func(v string) string { return strings.NewReplacer("\n", " ", "\r", " ").Replace(v) }
	eu, ep := url.PathEscape(user), url.PathEscape(pass)
	var b strings.Builder
	fmt.Fprintf(&b, "#EXTM3U url-tvg=\"%s/xmltv.php?username=%s&password=%s\"\n", base, url.QueryEscape(user), url.QueryEscape(pass))
	for _, c := range chs {
		fmt.Fprintf(&b, "#EXTINF:-1 tvg-id=\"%s\" tvg-name=\"%s\" tvg-logo=\"%s\" group-title=\"%s\",%s\n%s/live/%s/%s/%d.ts\n",
			attr(store.GuideKey(c)), attr(c.Name), attr(s.logoURL(base, user, pass, c)), attr(c.Category), line(c.Name), base, eu, ep, c.Key)
	}
	for i := range movies {
		t := &movies[i]
		group := "Films"
		if g := splitGenres(t.Genres); len(g) > 0 {
			group = "Films · " + g[0]
		}
		fmt.Fprintf(&b, "#EXTINF:-1 tvg-name=\"%s\" tvg-logo=\"%s\" group-title=\"%s\",%s\n%s/movie/%s/%s/%d.%s\n",
			attr(t.Name), attr(s.xtreamImage(base, user, pass, t.Poster, "poster", t.ID)), attr(group), line(t.Name), base, eu, ep, t.ID, extOr(exts[t.ID], "mkv"))
	}
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="kinoria.m3u"`)
	_, _ = w.Write([]byte(b.String()))
}

// xtreamXMLTV: GET /xmltv.php?username=…&password=… — the programme guide of the account's channels (XMLTV).
func (s *Server) xtreamXMLTV(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	u := s.xtreamUser(r, q.Get("username"), q.Get("password"))
	if u == nil {
		http.Error(w, "identifiant ou mot de passe incorrect", http.StatusUnauthorized)
		return
	}
	r = asUser(r, u, nil, q)
	chs, err := s.xtreamChannelList(r)
	if err != nil {
		fail(w, err)
		return
	}
	keys := make([]string, 0, len(chs))
	seen := map[string]bool{}
	for _, c := range chs {
		if k := store.GuideKey(c); !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	now := time.Now()
	progs, err := s.st.Schedule(r.Context(), keys, now.Add(-6*time.Hour), now.Add(48*time.Hour))
	if err != nil {
		fail(w, err)
		return
	}
	esc := func(v string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(v))
		return b.String()
	}
	const stamp = "20060102150405 -0700"
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<tv generator-info-name=\"Kinoria\">\n")
	done := map[string]bool{}
	for _, c := range chs {
		k := store.GuideKey(c)
		if done[k] {
			continue
		}
		done[k] = true
		fmt.Fprintf(&b, "<channel id=\"%s\"><display-name>%s</display-name></channel>\n", esc(k), esc(c.Name))
	}
	for _, k := range keys {
		for _, p := range progs[k] {
			fmt.Fprintf(&b, "<programme start=\"%s\" stop=\"%s\" channel=\"%s\"><title>%s</title>", p.Start.Format(stamp), p.Stop.Format(stamp), esc(k), esc(p.Title))
			if p.Description != "" {
				fmt.Fprintf(&b, "<desc>%s</desc>", esc(p.Description))
			}
			if p.Category != "" {
				fmt.Fprintf(&b, "<category>%s</category>", esc(p.Category))
			}
			b.WriteString("</programme>\n")
		}
	}
	b.WriteString("</tv>\n")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

// fileID: the id before the extension of a stream file name (« 2159.mkv » → 2159).
func fileID(name string) string {
	if i := strings.IndexByte(name, '.'); i >= 0 {
		name = name[:i]
	}
	return name
}

// xtreamStream: GET /movie|series|live/{user}/{pass}/{file} — playback through Kinoria's own streams, original file.
func (s *Server) xtreamStream(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.xtreamUser(r, r.PathValue("user"), r.PathValue("pass"))
		if u == nil {
			http.Error(w, "identifiant ou mot de passe incorrect", http.StatusUnauthorized)
			return
		}
		id := fileID(r.PathValue("file"))
		direct := url.Values{"direct": {"1"}}
		switch kind {
		case "movie":
			s.stream(w, asUser(r, u, map[string]string{"id": id}, direct))
		case "live":
			s.liveStream(w, asUser(r, u, map[string]string{"id": id}, direct))
		case "series":
			eid, err := strconv.ParseInt(id, 10, 64)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			tid, err := s.st.EpisodeSeries(r.Context(), eid)
			if err != nil {
				fail(w, err)
				return
			}
			if tid == 0 {
				http.NotFound(w, r)
				return
			}
			s.episodeStream(w, asUser(r, u, map[string]string{"id": strconv.FormatInt(tid, 10), "eid": id}, direct))
		}
	}
}

// xtreamImages: GET /images/{user}/{pass}/{kind}/{id…} — posters, backdrops, episode images and channel logos relayed
// from the provider, for players (their addresses never leave the server).
func (s *Server) xtreamImages(w http.ResponseWriter, r *http.Request) {
	u := s.xtreamUser(r, r.PathValue("user"), r.PathValue("pass"))
	if u == nil {
		http.Error(w, "identifiant ou mot de passe incorrect", http.StatusUnauthorized)
		return
	}
	parts := strings.Split(r.PathValue("rest"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "poster":
		s.poster(w, asUser(r, u, map[string]string{"id": parts[1]}, nil))
	case len(parts) == 2 && parts[0] == "logo":
		s.channelLogo(w, asUser(r, u, map[string]string{"id": parts[1]}, nil))
	case len(parts) == 3 && parts[0] == "episode":
		s.episodeImage(w, asUser(r, u, map[string]string{"id": parts[1], "eid": parts[2]}, nil))
	default:
		http.NotFound(w, r)
	}
}
