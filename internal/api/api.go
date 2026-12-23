package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"math/rand/v2"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kinoria/internal/app"
	"kinoria/internal/play"
	"kinoria/internal/store"
)

type Server struct {
	// episodeLists: where the cached list of each episode stream played lives, for fileSeen (stream id → episodeList).
	episodeLists sync.Map
	memos        map[string]memoEntry // responses kept by memo (under mu)
	liveCache    *liveSnapshot        // channel list and now/next (under mu), see liveSnap
	st           *store.Store
	app          *app.App
	web          fs.FS
	limit        limiter
	play         *play.Player
	ear          listener  // what credits learning listens with; nil: play (tests inject)
	probeQuality probeFunc // header probe at native playback start; nil: play.ProbeQuality (tests inject)
	hw           atomic.Pointer[play.HW]

	streams    streamLeases               // ongoing playbacks, for the simultaneous streams limit
	hidden     hiddenCache                // titles hidden by denied categories (account rights)
	logos      logoCache                  // channel logos (third-party sites)
	activity   activity                   // ongoing playbacks (dashboard), stoppable by the administrator
	hls        hlsManager                 // HLS sessions (Safari, iOS app)
	tokens     playTokens                 // playback tokens of the iOS native player
	learnFn    func(context.Context) bool // one learning step (default learnNext); injected in tests
	learning   learning                   // credits learned ahead (credits_learn.go), stopped by any playback
	afterYield func()                     // tests: runs in tryLease between the yield and the acquire (nil in production)

	refreshing atomic.Bool // followed series being read again after a sync (newepisodes.go)

	mu          sync.Mutex
	cache       map[string]cached
	featuredIDs map[string]featuredSet // banner candidates, per page
	start       int64
}

type cached struct {
	rows []row
	at   time.Time
}

// maxCached: most responses each of these caches keeps.
const maxCached = 200

// memoEntry: response kept by memo (genres, filters of the Movies and Series pages).
type memoEntry struct {
	v  any
	at time.Time
}

const (
	rowSize  = 40
	cacheTTL = 10 * time.Minute
)

// Start builds the server's handler and starts its background work until ctx ends: credits learned ahead
// (credits_learn.go).
func Start(ctx context.Context, st *store.Store, a *app.App, web fs.FS) http.Handler {
	h, s := build(st, a, web)
	go s.purgeMeasures(ctx)
	go s.learnLoop(ctx)
	a.Syncer.OnSynced(s.afterSync(ctx))
	return h
}

// New builds the server's handler, without background work (tests).
func New(st *store.Store, a *app.App, web fs.FS) http.Handler {
	h, _ := build(st, a, web)
	return h
}

func build(st *store.Store, a *app.App, web fs.FS) (http.Handler, *Server) {
	s := &Server{st: st, app: a, web: web, cache: map[string]cached{}, limit: limiter{fail: map[string]*attempts{}}, play: play.New()}
	s.play.OnFile = s.fileSeen        // technical details corrected from the converted file
	play.OnAudio = s.episodeHeard     // opening and end credits found in the episodes' audio (intro.go)
	play.OnMeasures = s.measuresHeard // per-second measures kept while episodes play (measures.go)
	s.activity.done = s.recordHistory
	go s.detectHardware()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/about", s.about)
	mux.HandleFunc("GET /api/openapi.yaml", openapi)
	mux.HandleFunc("GET /api/setup", s.setupStatus)
	mux.HandleFunc("POST /api/setup", s.setup)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("PUT /api/me/password", s.changeMyPassword)
	mux.HandleFunc("POST /api/me/verify", s.verifyPassword)
	mux.HandleFunc("PUT /api/me/profile", s.selectProfile)
	mux.HandleFunc("GET /api/me/app-passwords", s.appPasswords)
	mux.HandleFunc("POST /api/me/app-passwords/{pid}", s.createAppPassword)
	mux.HandleFunc("DELETE /api/me/app-passwords/{pid}", s.deleteAppPassword)
	mux.HandleFunc("GET /api/admin/status", s.adminStatus)
	mux.HandleFunc("POST /api/admin/sync", s.adminSync)
	mux.HandleFunc("GET /api/admin/settings", s.getSettings)
	mux.HandleFunc("PUT /api/admin/settings", s.putSettings)
	mux.HandleFunc("POST /api/admin/test/xtream", s.testXtream)
	mux.HandleFunc("POST /api/admin/test/source", s.testSource)
	mux.HandleFunc("GET /api/admin/sources", s.adminSources)
	mux.HandleFunc("POST /api/admin/sources", s.createSource)
	mux.HandleFunc("PUT /api/admin/sources/{sid}", s.updateSource)
	mux.HandleFunc("DELETE /api/admin/sources/{sid}", s.deleteSource)
	mux.HandleFunc("POST /api/admin/sources/{sid}/move", s.moveSource)
	mux.HandleFunc("POST /api/admin/test/xtream/categories", s.categoriesPreview)
	mux.HandleFunc("GET /api/admin/categories", s.categories)
	mux.HandleFunc("POST /api/admin/test/tmdb", s.testTMDB)
	mux.HandleFunc("GET /api/admin/users", s.listUsers)
	mux.HandleFunc("POST /api/admin/users", s.createUser)
	mux.HandleFunc("PUT /api/admin/users/{uid}", s.updateUser)
	mux.HandleFunc("DELETE /api/admin/users/{uid}", s.deleteUser)
	mux.HandleFunc("GET /api/admin/backup", s.backup)
	mux.HandleFunc("POST /api/admin/restore", s.restore)
	mux.HandleFunc("GET /api/admin/activity", s.activityList)
	mux.HandleFunc("GET /api/admin/history", s.historyList)
	mux.HandleFunc("GET /api/admin/top", s.topWatched)
	mux.HandleFunc("POST /api/profiles/{pid}/credits-events", s.creditsEvent)
	mux.HandleFunc("GET /api/admin/credits", s.creditsAdmin)
	mux.HandleFunc("PUT /api/admin/credits/settings", s.creditsSaveSettings)
	mux.HandleFunc("POST /api/admin/credits/{id}", s.creditsLearnNow)
	mux.HandleFunc("DELETE /api/admin/credits/{id}", s.creditsForget)
	mux.HandleFunc("DELETE /api/admin/activity/{id}", s.activityStop)
	mux.HandleFunc("GET /api/admin/invites", s.invites)
	mux.HandleFunc("POST /api/admin/invites", s.createInvite)
	mux.HandleFunc("DELETE /api/admin/invites/{id}", s.deleteInvite)
	mux.HandleFunc("GET /api/invite/{token}", s.inviteStatus)
	mux.HandleFunc("POST /api/invite/{token}", s.redeemInvite)
	mux.HandleFunc("GET /api/home", s.home)
	mux.HandleFunc("GET /api/genres", s.genres)
	mux.HandleFunc("GET /api/browse", s.browse)
	mux.HandleFunc("GET /api/facets", s.facets)
	mux.HandleFunc("GET /api/titles", s.titles)
	mux.HandleFunc("GET /api/titles/{id}", s.title)
	mux.HandleFunc("GET /api/titles/{id}/similar", s.similar)
	mux.HandleFunc("GET /api/titles/{id}/play", s.playInfo)
	mux.HandleFunc("GET /api/titles/{id}/tech", s.tech)
	mux.HandleFunc("GET /api/titles/{id}/stream", s.hlsable(s.stream, false))
	mux.HandleFunc("GET /api/titles/{id}/episodes", s.episodes)
	mux.HandleFunc("GET /api/titles/{id}/episodes/{eid}/play", s.episodePlay)
	mux.HandleFunc("GET /api/titles/{id}/episodes/{eid}/stream", s.hlsable(s.episodeStream, false))
	mux.HandleFunc("GET /api/titles/{id}/episodes/{eid}/image", s.episodeImage)
	mux.HandleFunc("GET /api/titles/{id}/poster", s.poster)
	mux.HandleFunc("GET /api/titles/{id}/episodes/{eid}/tracks", s.episodeTracks)
	mux.HandleFunc("GET /api/titles/{id}/tracks", s.movieTracks)
	mux.HandleFunc("GET /api/titles/{id}/subtitles", s.subtitles)
	mux.HandleFunc("GET /api/seek-start", s.seekStart)
	mux.HandleFunc("GET /api/titles/{id}/episodes/{eid}/subtitles", s.subtitles)
	mux.HandleFunc("GET /api/titles/{id}/sources", s.sources)
	mux.HandleFunc("GET /api/search", s.search)
	mux.HandleFunc("GET /api/person", s.person)
	mux.HandleFunc("GET /api/collections/{id}", s.collection)
	mux.HandleFunc("GET /api/apps/tv", s.tvAppUpdate)
	mux.HandleFunc("GET /api/profiles", s.profiles)
	mux.HandleFunc("POST /api/profiles", s.createProfile)
	mux.HandleFunc("PUT /api/profiles/{pid}", s.updateProfile)
	mux.HandleFunc("DELETE /api/profiles/{pid}", s.deleteProfile)
	mux.HandleFunc("GET /api/profiles/{pid}/list", s.myList)
	mux.HandleFunc("GET /api/profiles/{pid}/list/ids", s.myListIDs)
	mux.HandleFunc("PUT /api/profiles/{pid}/list/{id}", s.setInList(true))
	mux.HandleFunc("DELETE /api/profiles/{pid}/list/{id}", s.setInList(false))
	mux.HandleFunc("GET /api/profiles/{pid}/continue", s.continueWatching)
	mux.HandleFunc("GET /api/profiles/{pid}/new-episodes", s.newEpisodes)
	mux.HandleFunc("GET /api/profiles/{pid}/recommendations", s.recommendations)
	mux.HandleFunc("GET /api/profiles/{pid}/progress/{id}", s.titleProgress)
	mux.HandleFunc("PUT /api/profiles/{pid}/progress/{id}", s.saveProgress)
	mux.HandleFunc("DELETE /api/profiles/{pid}/progress/{id}", s.forgetProgress)
	mux.HandleFunc("GET /api/profiles/{pid}/watched", s.watchedIDs)
	mux.HandleFunc("PUT /api/profiles/{pid}/watched/{id}", s.setWatched(true))
	mux.HandleFunc("DELETE /api/profiles/{pid}/watched/{id}", s.setWatched(false))
	mux.HandleFunc("GET /api/live", s.live)
	mux.HandleFunc("GET /api/live/schedule", s.schedule)
	mux.HandleFunc("GET /api/live/{id}/logo", s.channelLogo)
	mux.HandleFunc("GET /api/live/{id}/stream", s.hlsable(s.liveStream, true))
	mux.HandleFunc("GET /api/live/{id}/replay", s.hlsable(s.replayStream, false))
	mux.HandleFunc("GET /api/hls/{sid}/{file}", s.hlsFile)
	mux.HandleFunc("GET /api/play-token", s.playTokenHandler)
	mux.HandleFunc("GET /api/patterns", s.patternList)
	mux.HandleFunc("GET /api/patterns/{id}/play", s.patternPlay)
	mux.HandleFunc("GET /api/patterns/{id}/tracks", s.patternTracks)
	mux.HandleFunc("GET /api/patterns/{id}/stream", s.hlsable(s.patternStream, false))
	mux.HandleFunc("DELETE /api/hls/{sid}", s.hlsStop)
	mux.HandleFunc("GET /api/live/{id}/guide", s.channelGuide)
	mux.HandleFunc("GET /api/profiles/{pid}/live-resume", s.liveResume)
	mux.HandleFunc("GET /api/profiles/{pid}/channels/favorites", s.channelFavorites)
	mux.HandleFunc("PUT /api/profiles/{pid}/channels/favorites/{id}", s.setChannelFavorite(true))
	mux.HandleFunc("DELETE /api/profiles/{pid}/channels/favorites/{id}", s.setChannelFavorite(false))
	mux.HandleFunc("GET /kinoria-tv.apk", s.tvApp)
	// Xtream Codes output for third-party players: outside /api, signed in by app password.
	mux.HandleFunc("GET /player_api.php", s.playerAPI)
	mux.HandleFunc("GET /get.php", s.xtreamM3U)
	mux.HandleFunc("GET /xmltv.php", s.xtreamXMLTV)
	mux.HandleFunc("GET /movie/{user}/{pass}/{file}", s.xtreamStream("movie"))
	mux.HandleFunc("GET /series/{user}/{pass}/{file}", s.xtreamStream("series"))
	mux.HandleFunc("GET /live/{user}/{pass}/{file}", s.xtreamStream("live"))
	mux.HandleFunc("GET /images/{user}/{pass}/{rest...}", s.xtreamImages)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.Handle("/", spa(web))
	return securityHeaders(versioned(compress(translated(s.withAuth(mux))))), s
}

type row struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Type  string        `json:"type,omitempty"`
	Items []store.Title `json:"items"`
}

type rowDef struct {
	id, title string
	f         store.Filter
	order     string
}

func top10(id, title, kind string) rowDef {
	return rowDef{id: id, title: title, f: store.Filter{Kind: kind}, order: "trending"}
}

// home builds the home page (empty view), a Movies/Series page (kind) optionally filtered by genre, or the new releases (view=new).
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	kind, genre, view := q.Get("kind"), q.Get("genre"), q.Get("view")
	if kind != "movie" && kind != "series" {
		kind = ""
	}
	// During a TMDb enrichment, rows are recomputed every 2,000 completed titles and at the end: rankings
	// (TMDb ratings, images) fill out progressively instead of waiting for the cache to expire.
	es := s.app.EnrichStatus(ctx)
	key := view + "|" + kind + "|" + genre + "|" + strconv.Itoa(es.Pending/2000) + "|" + strconv.FormatBool(es.Running)

	rows, ok := s.cachedRows(key)
	if !ok {
		defs, err := s.rowDefs(ctx, view, kind, genre)
		if err != nil {
			fail(w, err)
			return
		}
		for _, d := range defs {
			var items []store.Title
			var err error
			typ := ""
			if d.order == "trending" {
				typ = "top10"
				items, err = s.st.Trending(ctx, d.f, 10)
			} else {
				items, err = s.st.List(ctx, d.f, d.order, rowSize)
			}
			if err != nil {
				fail(w, err)
				return
			}
			if len(items) >= 4 {
				light(items)
				s.markNew(ctx, items)
				rows = append(rows, row{ID: d.id, Title: d.title, Type: typ, Items: items})
			}
		}
		s.storeRows(key, rows)
	}
	featured, err := s.featured(ctx, kind, genre)
	if err != nil {
		fail(w, err)
		return
	}
	if featured != nil {
		s.markNew(ctx, []store.Title{*featured})
	}
	// Restricted account: filtered rows (the cache is shared by all accounts), rows that are too short removed.
	if v := s.viewer(r); v.restricted() {
		kept := make([]row, 0, len(rows))
		for _, rw := range rows {
			if items := v.filter(rw.Items); len(items) >= 4 {
				rw.Items = items
				kept = append(kept, rw)
			}
		}
		rows = kept
		if !v.allows(featured) {
			featured = nil
			for _, rw := range rows {
				if rw.Type != "top10" && len(rw.Items) > 0 {
					f := rw.Items[0]
					featured = &f
					break
				}
			}
		}
	}
	if rows == nil {
		rows = []row{}
	}
	if lang(r) == "en" {
		// Rows from the shared cache: titles translated on a copy.
		rows = slices.Clone(rows)
		for i := range rows {
			rows[i].Title = tr(r, rows[i].Title)
		}
	}
	writeJSON(w, map[string]any{"featured": featured, "rows": rows})
}

func (s *Server) rowDefs(ctx context.Context, view, kind, genre string) ([]rowDef, error) {
	year := time.Now().Year()
	movie, series := store.Filter{Kind: "movie"}, store.Filter{Kind: "series"}
	switch {
	case view == "new":
		return []rowDef{
			{"new-movies", "Nouveaux films", movie, "added"},
			{"new-series", "Nouvelles séries", series, "added"},
			{"recent-movies", "Films sortis récemment", store.Filter{Kind: "movie", MinYear: year - 1}, "rating"},
			{"recent-series", "Séries récentes", store.Filter{Kind: "series", MinYear: year - 1}, "rating"},
		}, nil
	case genre != "":
		f := func(min, max int) store.Filter {
			return store.Filter{Kind: kind, Genre: genre, MinYear: min, MaxYear: max}
		}
		return []rowDef{
			{"top", "Les mieux notés", f(0, 0), "rating"},
			{"added", "Ajoutés récemment", f(0, 0), "added"},
			{"recent", "Sortis ces dernières années", f(year-3, 0), "rating"},
			{"2010s", "Années 2010", f(2010, 2019), "rating"},
			{"2000s", "Années 2000", f(2000, 2009), "rating"},
			{"90s", "Années 90", f(1990, 1999), "rating"},
			{"classics", "Classiques", f(0, 1989), "rating"},
		}, nil
	case kind != "":
		label := map[string]string{"movie": "Films", "series": "Séries"}[kind]
		defs := []rowDef{
			{"added", label + " ajoutés récemment", store.Filter{Kind: kind}, "added"},
			top10("top10", "Top 10 des "+strings.ToLower(label), kind),
			{"top", "Les mieux notés", store.Filter{Kind: kind}, "rating"},
			{"recent", "Sortis récemment", store.Filter{Kind: kind, MinYear: year - 1}, "rating"},
		}
		if kind == "series" {
			defs[0].title = "Séries ajoutées récemment"
			defs[2].title = "Les mieux notées"
		}
		gs, err := s.st.TopGenres(ctx, kind, 10)
		if err != nil {
			return nil, err
		}
		for _, g := range gs {
			defs = append(defs, rowDef{"g-" + g.Name, g.Name, store.Filter{Kind: kind, Genre: g.Name}, "rating"})
		}
		return defs, nil
	}
	defs := []rowDef{
		{"new-movies", "Nouveaux films", movie, "added"},
		top10("top10-movies", "Top 10 des films", "movie"),
		{"top-movies", "Films les mieux notés", movie, "rating"},
		{"new-series", "Nouvelles séries", series, "added"},
		top10("top10-series", "Top 10 des séries", "series"),
		{"top-series", "Séries les mieux notées", series, "rating"},
	}
	mg, err := s.st.TopGenres(ctx, "movie", 5)
	if err != nil {
		return nil, err
	}
	sg, err := s.st.TopGenres(ctx, "series", 5)
	if err != nil {
		return nil, err
	}
	for i := 0; i < max(len(mg), len(sg)); i++ {
		if i < len(mg) {
			defs = append(defs, rowDef{"mg-" + mg[i].Name, "Films · " + mg[i].Name, store.Filter{Kind: "movie", Genre: mg[i].Name}, "rating"})
		}
		if i < len(sg) {
			defs = append(defs, rowDef{"sg-" + sg[i].Name, "Séries · " + sg[i].Name, store.Filter{Kind: "series", Genre: sg[i].Name}, "rating"})
		}
	}
	return defs, nil
}

// memo keeps a response computed by fn (genres, filters) for cacheTTL, or until the next sync: the key includes
// the end time of the last sync, which thus renews all kept responses.
func (s *Server) memo(key string, fn func() (any, error)) (any, error) {
	key = strconv.FormatInt(s.app.Syncer.Status().Finished.Unix(), 10) + "|" + key
	s.mu.Lock()
	if s.memos == nil {
		s.memos = map[string]memoEntry{}
	}
	if e, ok := s.memos[key]; ok && time.Since(e.at) < cacheTTL {
		s.mu.Unlock()
		return e.v, nil
	}
	s.mu.Unlock()
	v, err := fn()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	// Expired responses dropped: the key changes at every sync, and a third-party player's catalogue weighs tens of MB.
	maps.DeleteFunc(s.memos, func(_ string, e memoEntry) bool { return time.Since(e.at) > cacheTTL })
	if len(s.memos) > maxCached { // rare filters: start from scratch
		s.memos = map[string]memoEntry{}
	}
	s.memos[key] = memoEntry{v: v, at: time.Now()}
	s.mu.Unlock()
	return v, nil
}

// light trims the titles of a row or grid: no cast, no directors, no overview (useless for thumbnails and
// the hover preview; the details page reloads them).
func light(items []store.Title) {
	for i := range items {
		items[i].Cast, items[i].Directors, items[i].Description = nil, nil, ""
	}
}

func (s *Server) cachedRows(key string) ([]row, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cache[key]
	if !ok || time.Since(c.at) > cacheTTL {
		return nil, false
	}
	return c.rows, true
}

// invalidateRows clears the rows cache (catalog changed: source removed…).
func (s *Server) invalidateRows() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cache = map[string]cached{}
}

func (s *Server) storeRows(key string, rows []row) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Expired rows dropped: during an enrichment the key changes every 2,000 titles, and the old ones stayed in
	// memory until restart.
	for k, c := range s.cache {
		if time.Since(c.at) > cacheTTL {
			delete(s.cache, k)
		}
	}
	if len(s.cache) > maxCached { // the genre is free text
		s.cache = map[string]cached{}
	}
	s.cache[key] = cached{rows: rows, at: time.Now()}
}

func (s *Server) genres(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if kind != "movie" && kind != "series" {
		http.Error(w, "kind=movie|series requis", http.StatusBadRequest)
		return
	}
	gs, err := s.memo("genres|"+kind, func() (any, error) { return s.st.TopGenres(r.Context(), kind, 40) })
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, gs)
}

func (s *Server) titles(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	for _, p := range strings.Split(r.URL.Query().Get("ids"), ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil {
			ids = append(ids, id)
		}
		if len(ids) == 200 {
			break
		}
	}
	ts, err := s.st.GetMany(r.Context(), ids)
	s.titlesJSON(w, r, ts, err)
}

func (s *Server) getTitle(w http.ResponseWriter, r *http.Request) *store.Title {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id invalide", http.StatusBadRequest)
		return nil
	}
	t, err := s.st.Get(r.Context(), id)
	if err != nil {
		fail(w, err)
		return nil
	}
	if t == nil || !s.viewer(r).allows(t) {
		// Title unknown or denied to this account: same response, without revealing that it exists.
		http.NotFound(w, r)
		return nil
	}
	return t
}

func (s *Server) title(w http.ResponseWriter, r *http.Request) {
	if t := s.getTitle(w, r); t != nil {
		one := []store.Title{*t}
		s.markNew(r.Context(), one)
		writeJSON(w, one[0])
	}
}

func (s *Server) similar(w http.ResponseWriter, r *http.Request) {
	t := s.getTitle(w, r)
	if t == nil {
		return
	}
	items, err := s.st.Similar(r.Context(), t, 12)
	s.titlesJSON(w, r, items, err)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	items, err := s.st.Search(r.Context(), r.URL.Query().Get("q"), 60)
	s.titlesJSON(w, r, items, err)
}

// Version, Commit and Built: server version (1.0.0 for a release, edge-<commit> for main, "dev" locally),
// commit and build date, set when building the image (-ldflags "-X kinoria/internal/api.…").
var (
	Version = "dev"
	Commit  = ""
	Built   = ""
)

// about: GET /api/about — server version, for the "About" page.
func (s *Server) about(w http.ResponseWriter, r *http.Request) {
	c := Commit
	if len(c) > 7 {
		c = c[:7] // short commit
	}
	writeJSON(w, map[string]string{"version": Version, "commit": c, "built": Built})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.st.Ping(r.Context()); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

// spa serves the embedded front end and returns index.html for client-side routes.
func spa(web fs.FS) http.Handler {
	// Manifest of the installable app: type missing from Go's table and from the Alpine image.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if _, err := fs.Stat(web, p); err == nil {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(p, "assets/") {
				http.NotFound(w, r) // script of an older version of the page: the page loads itself again (stale.ts)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, web, "index.html")
	})
}

// featuredSet: banner candidate titles for a page, kept like the rows.
type featuredSet struct {
	withLogo, others []int64
	at               time.Time
}

// featured picks the banner title at random (preferably a title with a logo) among candidates kept in memory,
// instead of sorting the table at random each time the home page is shown.
func (s *Server) featured(ctx context.Context, kind, genre string) (*store.Title, error) {
	key := kind + "|" + genre
	s.mu.Lock()
	set, ok := s.featuredIDs[key]
	s.mu.Unlock()
	if !ok || time.Since(set.at) > cacheTTL {
		withLogo, others, err := s.st.FeaturedIDs(ctx, store.Filter{Kind: kind, Genre: genre})
		if err != nil {
			return nil, err
		}
		set = featuredSet{withLogo: withLogo, others: others, at: time.Now()}
		s.mu.Lock()
		maps.DeleteFunc(s.featuredIDs, func(_ string, f featuredSet) bool { return time.Since(f.at) > cacheTTL })
		if s.featuredIDs == nil || len(s.featuredIDs) > maxCached {
			s.featuredIDs = map[string]featuredSet{}
		}
		s.featuredIDs[key] = set
		s.mu.Unlock()
	}
	pool := set.withLogo
	if len(pool) == 0 {
		pool = set.others
	}
	if len(pool) == 0 {
		return nil, nil
	}
	return s.st.Get(ctx, pool[rand.IntN(len(pool))]) // #nosec G404 -- display pick, no security stake
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("encode json", "err", err)
	}
}

func fail(w http.ResponseWriter, err error) {
	// Request abandoned by the browser (page change): nothing to report, nobody is waiting for the response.
	if errors.Is(err, context.Canceled) {
		return
	}
	slog.Error("api", "err", err)
	http.Error(w, "erreur interne", http.StatusInternalServerError)
}

const newFor = 7 * 24 * time.Hour

// markNew flags titles added less than 7 days ago, except for the first catalog import.
func (s *Server) markNew(ctx context.Context, items []store.Title) {
	s.mu.Lock()
	start := s.start
	s.mu.Unlock()
	if start == 0 {
		v, err := s.st.CatalogStart(ctx)
		if err != nil || v == 0 {
			return
		}
		s.mu.Lock()
		s.start = v
		s.mu.Unlock()
		start = v
	}
	limit := time.Now().Add(-newFor).Unix()
	for i := range items {
		a := items[i].AddedAt
		items[i].New = a > start+86400 && a > limit
	}
}

func (s *Server) titlesJSON(w http.ResponseWriter, r *http.Request, items []store.Title, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	items = s.viewer(r).filter(items)
	s.markNew(r.Context(), items)
	writeJSON(w, items)
}

func (s *Server) person(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		http.Error(w, "name requis", http.StatusBadRequest)
		return
	}
	items, err := s.st.Person(r.Context(), name, 100)
	s.titlesJSON(w, r, items, err)
}

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

// detectHardware checks once at startup whether the GPU allows transcoding (result logged and shown in the administration).
func (s *Server) detectHardware() {
	device := play.DefaultDevice
	hw := play.DetectHW(context.Background(), device)
	if hw.Available {
		slog.Info("hardware transcoding available", "device", hw.Device)
	} else {
		slog.Warn("hardware transcoding unavailable", "reason", hw.Message)
	}
	s.hw.Store(&hw)
}

// hardware returns the detection result (unavailable until it is finished).
func (s *Server) hardware() play.HW {
	if hw := s.hw.Load(); hw != nil {
		return *hw
	}
	return play.HW{Device: play.DefaultDevice, Message: "détection en cours"}
}
