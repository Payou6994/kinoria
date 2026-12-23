// Package xtream is a client for the Xtream Codes API (player_api.php), used by most internet TV providers
// and player apps. Credentials travel in the addresses: they never leave this package
// (masked in errors and logs) and are never sent to the browser.
package xtream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // provider timezones for archive addresses, whatever the system has

	"kinoria/internal/source"
)

// ErrAuth: the server rejects the credentials (or the account is disabled / expired).
var ErrAuth = errors.New("identifiants Xtream refusés ou compte inactif")

// Config describes an Xtream account.
type Config struct {
	URL       string // server address, e.g. http://fournisseur.tld:8080
	Username  string
	Password  string
	UserAgent string        // optional; some providers filter on the User-Agent
	Delay     time.Duration // minimum delay between two API calls (default: 300 ms)
}

type Client struct {
	base      string
	user      string
	pass      string
	userAgent string
	api       *http.Client
	stream    *http.Client
	images    *http.Client // images served by the provider itself
	gate      *gate

	tzMu sync.Mutex
	tz   *time.Location // the provider's timezone (server_info), for archive addresses
}

func New(c Config) *Client {
	delay := c.Delay
	if delay <= 0 {
		delay = 300 * time.Millisecond
	}
	ua := strings.TrimSpace(c.UserAgent)
	if ua == "" {
		ua = "Kinoria"
	}
	// Three clients for the same rule (source.ProviderTransport): the provider does not send the server to its own network.
	t := source.ProviderTransport(c.URL)
	return &Client{
		base:      strings.TrimRight(strings.TrimSpace(c.URL), "/"),
		user:      c.Username,
		pass:      c.Password,
		userAgent: ua,
		api:       &http.Client{Transport: t, Timeout: 90 * time.Second}, // the full movie list can weigh several tens of MB
		stream:    source.ProviderClient(c.URL),                          // no global timeout (a movie lasts hours), bounded wait for headers
		images:    &http.Client{Transport: t, Timeout: 20 * time.Second},
		gate:      newGate(delay),
	}
}

// queryPart: address parameters (streaming server token, credentials).
var queryPart = regexp.MustCompile(`\?[^\s"']+`)

// redact masks credentials and address parameters (tokens) in a text (address, error message).
func (c *Client) redact(s string) string {
	s = queryPart.ReplaceAllString(s, "?***")
	for _, secret := range []string{c.pass, url.QueryEscape(c.pass), url.PathEscape(c.pass), c.user, url.QueryEscape(c.user), url.PathEscape(c.user)} {
		if len(secret) >= 2 {
			s = strings.ReplaceAll(s, secret, "***")
		}
	}
	return s
}

func (c *Client) apiURL(action string, params url.Values) string {
	q := url.Values{"username": {c.user}, "password": {c.pass}}
	if action != "" {
		q.Set("action", action)
	}
	for k, v := range params {
		q[k] = v
	}
	return c.base + "/player_api.php?" + q.Encode()
}

// maxAnswer: largest catalogue answer read (the longest movie lists weigh several tens of MB).
const maxAnswer = 512 << 20

// call queries player_api.php and decodes the response into out. Retries after a temporary refusal (429, 503).
func (c *Client) call(ctx context.Context, action string, params url.Values, out any) error {
	const attempts = 4
	var last error
	for i := 0; i < attempts; i++ {
		if err := c.gate.wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiURL(action, params), nil)
		if err != nil {
			return errors.New(c.redact(err.Error()))
		}
		req.Header.Set("User-Agent", c.userAgent)
		req.Header.Set("Accept", "application/json")
		resp, err := c.api.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = fmt.Errorf("xtream %s : %s", actionName(action), c.redact(err.Error()))
			_ = c.gate.sleep(ctx, c.gate.refused(nil))
			continue
		}
		switch {
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
			resp.Body.Close()
			last = fmt.Errorf("xtream %s : le serveur demande de ralentir (HTTP %d)", actionName(action), resp.StatusCode)
			if err := c.gate.sleep(ctx, c.gate.refused(resp)); err != nil {
				return err
			}
			continue
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			resp.Body.Close()
			return ErrAuth
		case resp.StatusCode >= 300:
			resp.Body.Close()
			return fmt.Errorf("xtream %s : HTTP %d", actionName(action), resp.StatusCode)
		}
		body, err := io.ReadAll(source.Capped(resp.Body, maxAnswer))
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("xtream %s : %s", actionName(action), c.redact(err.Error()))
		}
		c.gate.ok()
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(body, out); err != nil {
			// Some panels answer [] or an HTML page when there is nothing: empty response, no error for an array.
			trim := strings.TrimSpace(string(body))
			if trim == "" || trim == "[]" || trim == "{}" || trim == "null" {
				return nil
			}
			return fmt.Errorf("xtream %s : réponse illisible", actionName(action))
		}
		return nil
	}
	return last
}

func actionName(a string) string {
	if a == "" {
		return "connexion"
	}
	return a
}

// --- Account ---

// Account describes the state of the account (user_info) and of the server (server_info).
type Account struct {
	Status         string    `json:"status"`
	Expires        time.Time `json:"expires,omitempty"`
	ActiveCons     int       `json:"activeConnections"`
	MaxConnections int       `json:"maxConnections"`
	Trial          bool      `json:"trial"`
	Formats        []string  `json:"formats,omitempty"`
	ServerTimezone string    `json:"serverTimezone,omitempty"`
}

type accountResponse struct {
	UserInfo struct {
		Auth           Int          `json:"auth"`
		Status         String       `json:"status"`
		ExpDate        Time         `json:"exp_date"`
		ActiveCons     Int          `json:"active_cons"`
		MaxConnections Int          `json:"max_connections"`
		IsTrial        Int          `json:"is_trial"`
		Formats        List[String] `json:"allowed_output_formats"`
	} `json:"user_info"`
	ServerInfo struct {
		Timezone String `json:"timezone"`
	} `json:"server_info"`
}

// Account checks the credentials and returns the account state.
func (c *Client) Account(ctx context.Context) (Account, error) {
	var r accountResponse
	if err := c.call(ctx, "", nil, &r); err != nil {
		return Account{}, err
	}
	u := r.UserInfo
	if u.Auth == 0 {
		return Account{}, ErrAuth
	}
	a := Account{
		Status:         string(u.Status),
		Expires:        u.ExpDate.Time,
		ActiveCons:     int(u.ActiveCons),
		MaxConnections: int(u.MaxConnections),
		Trial:          u.IsTrial != 0,
		ServerTimezone: string(r.ServerInfo.Timezone),
	}
	for _, f := range u.Formats {
		a.Formats = append(a.Formats, string(f))
	}
	if s := strings.ToLower(a.Status); s != "" && s != "active" {
		return a, fmt.Errorf("%w (statut : %s)", ErrAuth, a.Status)
	}
	return a, nil
}

// --- Categories ---

type Category struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ParentID string `json:"parentId,omitempty"`
}

type rawCategory struct {
	ID       String `json:"category_id"`
	Name     String `json:"category_name"`
	ParentID String `json:"parent_id"`
}

func (c *Client) categories(ctx context.Context, action string) ([]Category, error) {
	var raw List[rawCategory]
	if err := c.call(ctx, action, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]Category, 0, len(raw))
	for _, r := range raw {
		if r.ID == "" {
			continue
		}
		parent := string(r.ParentID)
		if parent == "0" {
			parent = ""
		}
		out = append(out, Category{ID: string(r.ID), Name: strings.TrimSpace(string(r.Name)), ParentID: parent})
	}
	return out, nil
}

func (c *Client) VODCategories(ctx context.Context) ([]Category, error) {
	return c.categories(ctx, "get_vod_categories")
}

func (c *Client) SeriesCategories(ctx context.Context) ([]Category, error) {
	return c.categories(ctx, "get_series_categories")
}

// --- Movies ---

// Movie is an entry of get_vod_streams.
type Movie struct {
	StreamID    int64
	Name        string
	Icon        string
	Rating      float64
	Added       time.Time
	CategoryID  string
	CategoryIDs []string
	Container   string
	TMDBID      string
	IMDBID      string
	Year        int
	Plot        string
	Genre       string
}

type rawMovie struct {
	StreamID    Int          `json:"stream_id"`
	Name        String       `json:"name"`
	Title       String       `json:"title"`
	Icon        String       `json:"stream_icon"`
	Rating      Float        `json:"rating"`
	Added       Time         `json:"added"`
	CategoryID  String       `json:"category_id"`
	CategoryIDs List[String] `json:"category_ids"`
	Container   String       `json:"container_extension"`
	TMDB        ID           `json:"tmdb"`
	TMDBID      ID           `json:"tmdb_id"`
	IMDBID      ID           `json:"imdb_id"`
	Year        String       `json:"year"`
	ReleaseDate String       `json:"release_date"`
	Plot        String       `json:"plot"`
	Genre       String       `json:"genre"`
}

func (r rawMovie) movie() Movie {
	m := Movie{
		StreamID:   int64(r.StreamID),
		Name:       firstNonEmpty(string(r.Name), string(r.Title)),
		Icon:       string(r.Icon),
		Rating:     float64(r.Rating),
		Added:      r.Added.Time,
		CategoryID: string(r.CategoryID),
		Container:  containerOf(string(r.Container)),
		TMDBID:     firstNonEmpty(string(r.TMDB), string(r.TMDBID)),
		IMDBID:     string(r.IMDBID),
		Year:       yearOf(string(r.Year), string(r.ReleaseDate)),
		Plot:       string(r.Plot),
		Genre:      string(r.Genre),
	}
	for _, id := range r.CategoryIDs {
		if id != "" {
			m.CategoryIDs = append(m.CategoryIDs, string(id))
		}
	}
	if len(m.CategoryIDs) == 0 && m.CategoryID != "" {
		m.CategoryIDs = []string{m.CategoryID}
	}
	return m
}

// Movies returns all movies (empty categoryID) or those of one category.
func (c *Client) Movies(ctx context.Context, categoryID string) ([]Movie, error) {
	var params url.Values
	if categoryID != "" {
		params = url.Values{"category_id": {categoryID}}
	}
	var raw List[rawMovie]
	if err := c.call(ctx, "get_vod_streams", params, &raw); err != nil {
		return nil, err
	}
	out := make([]Movie, 0, len(raw))
	for _, r := range raw {
		if m := r.movie(); m.StreamID != 0 {
			out = append(out, m)
		}
	}
	return out, nil
}

// MovieInfo is the result of get_vod_info: detailed record and technical characteristics.
type MovieInfo struct {
	Movie    Movie
	Plot     string
	Cast     string
	Director string
	Backdrop string
	Duration int // seconds
	Tech     source.Tech
}

type rawStreamInfo struct {
	CodecName     String            `json:"codec_name"`
	Width         Int               `json:"width"`
	Height        Int               `json:"height"`
	ColorTransfer String            `json:"color_transfer"`
	RFrameRate    String            `json:"r_frame_rate"`
	Profile       String            `json:"profile"`
	CodecTag      String            `json:"codec_tag_string"`
	Channels      Int               `json:"channels"`
	SideData      List[rawSideData] `json:"side_data_list"`
	Tags          struct {
		Language String `json:"language"`
		Title    String `json:"title"`
	} `json:"tags"`
}

// rawSideData: side data of a track (ffprobe); "DOVI configuration record" signals Dolby Vision.
type rawSideData struct {
	Type String `json:"side_data_type"`
}

type rawVODInfoFields struct {
	Name         String              `json:"name"`
	Plot         String              `json:"plot"`
	Description  String              `json:"description"`
	Cast         String              `json:"cast"`
	Actors       String              `json:"actors"`
	Director     String              `json:"director"`
	Genre        String              `json:"genre"`
	ReleaseDate  String              `json:"releasedate"`
	ReleaseDate2 String              `json:"release_date"`
	Rating       Float               `json:"rating"`
	TMDB         ID                  `json:"tmdb_id"`
	TMDB2        ID                  `json:"tmdb"`
	IMDB         ID                  `json:"imdb_id"`
	Cover        String              `json:"movie_image"`
	CoverBig     String              `json:"cover_big"`
	Backdrop     List[String]        `json:"backdrop_path"`
	DurationSecs Duration            `json:"duration_secs"`
	Duration     Duration            `json:"duration"`
	Bitrate      Int                 `json:"bitrate"`
	Video        List[rawStreamInfo] `json:"video"`
	Audio        List[rawStreamInfo] `json:"audio"`
}

type rawVODInfo struct {
	Info      Obj[rawVODInfoFields] `json:"info"`
	MovieData Obj[rawMovie]         `json:"movie_data"`
}

// MovieInfo calls get_vod_info. Provider call: on demand only, and to be cached.
func (c *Client) MovieInfo(ctx context.Context, streamID int64) (MovieInfo, error) {
	var r rawVODInfo
	if err := c.call(ctx, "get_vod_info", url.Values{"vod_id": {strconv.FormatInt(streamID, 10)}}, &r); err != nil {
		return MovieInfo{}, err
	}
	in := r.Info.V
	m := r.MovieData.V.movie()
	if m.StreamID == 0 {
		m.StreamID = streamID
	}
	if m.Name == "" {
		m.Name = string(in.Name)
	}
	if m.TMDBID == "" {
		m.TMDBID = firstNonEmpty(string(in.TMDB), string(in.TMDB2))
	}
	if m.IMDBID == "" {
		m.IMDBID = string(in.IMDB)
	}
	if m.Year == 0 {
		m.Year = yearOf(string(in.ReleaseDate), string(in.ReleaseDate2))
	}
	if m.Genre == "" {
		m.Genre = string(in.Genre)
	}
	if m.Icon == "" {
		m.Icon = firstNonEmpty(string(in.Cover), string(in.CoverBig))
	}
	if m.Rating == 0 {
		m.Rating = float64(in.Rating)
	}
	info := MovieInfo{
		Movie:    m,
		Plot:     firstNonEmpty(string(in.Plot), string(in.Description)),
		Cast:     firstNonEmpty(string(in.Cast), string(in.Actors)),
		Director: string(in.Director),
		Duration: int(in.DurationSecs),
	}
	if info.Duration == 0 {
		info.Duration = int(in.Duration)
	}
	if len(in.Backdrop) > 0 {
		info.Backdrop = string(in.Backdrop[0])
	}
	info.Tech = techOf(m.Container, int(in.Bitrate), info.Duration, in.Video, in.Audio)
	return info, nil
}

func techOf(container string, bitrate, duration int, video, audio []rawStreamInfo) source.Tech {
	t := source.Tech{Container: container, Bitrate: bitrate, Duration: duration}
	for _, v := range video {
		codec := strings.ToLower(string(v.CodecName))
		if codec == "" || source.CoverCodecs[codec] {
			continue // cover art reported instead of the video
		}
		t.VideoCodec = codec
		t.Width, t.Height = int(v.Width), int(v.Height)
		switch string(v.ColorTransfer) {
		case "smpte2084":
			t.HDR = "HDR10"
		case "arib-std-b67":
			t.HDR = "HLG"
		}
		for _, sd := range v.SideData {
			switch kind := strings.ToLower(string(sd.Type)); {
			case strings.Contains(kind, "dovi"):
				t.HDR = "Dolby Vision"
			case strings.Contains(kind, "2094-40") && t.HDR != "Dolby Vision":
				t.HDR = "HDR10+"
			}
		}
		if strings.Contains(strings.ToLower(string(v.CodecTag)+string(v.Profile)), "dolby") ||
			strings.Contains(strings.ToLower(string(v.CodecTag)), "dvh") {
			t.HDR = "Dolby Vision"
		}
		t.FrameRate = frameRate(string(v.RFrameRate))
		break
	}
	if len(audio) > 0 {
		t.AudioCodec = strings.ToLower(string(audio[0].CodecName))
		t.Channels = int(audio[0].Channels)
		t.AudioProfile = strings.TrimSpace(string(audio[0].Profile))
	}
	for _, a := range audio {
		lang := strings.ToLower(strings.TrimSpace(string(a.Tags.Language)))
		if lang == "und" {
			lang = ""
		}
		t.Audio = append(t.Audio, source.AudioTrack{
			Codec: strings.ToLower(string(a.CodecName)), Profile: strings.TrimSpace(string(a.Profile)), Channels: int(a.Channels),
			Lang: lang, Title: strings.TrimSpace(string(a.Tags.Title)),
		})
	}
	return t
}

// frameRate converts "24000/1001" to "23,976".
func frameRate(s string) string {
	num, den, ok := strings.Cut(s, "/")
	n, err1 := strconv.ParseFloat(num, 64)
	d, err2 := strconv.ParseFloat(den, 64)
	if !ok || err1 != nil || err2 != nil || d == 0 || n == 0 {
		return ""
	}
	return strings.Replace(strings.TrimRight(strings.TrimRight(strconv.FormatFloat(n/d, 'f', 3, 64), "0"), "."), ".", ",", 1)
}

// --- Series ---

// Series is an entry of get_series.
type Series struct {
	SeriesID     int64
	Name         string
	Cover        string
	Plot         string
	Genre        string
	Rating       float64
	Year         int
	LastModified time.Time
	CategoryID   string
	CategoryIDs  []string
	TMDBID       string
	IMDBID       string
	Backdrop     string
}

type rawSeries struct {
	SeriesID     Int          `json:"series_id"`
	Name         String       `json:"name"`
	Title        String       `json:"title"`
	Cover        String       `json:"cover"`
	Plot         String       `json:"plot"`
	Genre        String       `json:"genre"`
	Rating       Float        `json:"rating"`
	ReleaseDate  String       `json:"releaseDate"`
	ReleaseDate2 String       `json:"release_date"`
	Year         String       `json:"year"`
	LastModified Time         `json:"last_modified"`
	CategoryID   String       `json:"category_id"`
	CategoryIDs  List[String] `json:"category_ids"`
	TMDB         ID           `json:"tmdb"`
	TMDBID       ID           `json:"tmdb_id"`
	IMDBID       ID           `json:"imdb_id"`
	Backdrop     List[String] `json:"backdrop_path"`
}

func (r rawSeries) series() Series {
	s := Series{
		SeriesID:     int64(r.SeriesID),
		Name:         firstNonEmpty(string(r.Name), string(r.Title)),
		Cover:        string(r.Cover),
		Plot:         string(r.Plot),
		Genre:        string(r.Genre),
		Rating:       float64(r.Rating),
		Year:         yearOf(string(r.Year), string(r.ReleaseDate), string(r.ReleaseDate2)),
		LastModified: r.LastModified.Time,
		CategoryID:   string(r.CategoryID),
		TMDBID:       firstNonEmpty(string(r.TMDB), string(r.TMDBID)),
		IMDBID:       string(r.IMDBID),
	}
	for _, id := range r.CategoryIDs {
		if id != "" {
			s.CategoryIDs = append(s.CategoryIDs, string(id))
		}
	}
	if len(s.CategoryIDs) == 0 && s.CategoryID != "" {
		s.CategoryIDs = []string{s.CategoryID}
	}
	if len(r.Backdrop) > 0 {
		s.Backdrop = string(r.Backdrop[0])
	}
	return s
}

// SeriesList returns all series (empty categoryID) or those of one category.
func (c *Client) SeriesList(ctx context.Context, categoryID string) ([]Series, error) {
	var params url.Values
	if categoryID != "" {
		params = url.Values{"category_id": {categoryID}}
	}
	var raw List[rawSeries]
	if err := c.call(ctx, "get_series", params, &raw); err != nil {
		return nil, err
	}
	out := make([]Series, 0, len(raw))
	for _, r := range raw {
		if s := r.series(); s.SeriesID != 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

// Episode is an episode of get_series_info.
type Episode struct {
	ID        int64
	Season    int
	Number    int
	Title     string
	Plot      string
	Duration  int
	Image     string
	AirDate   string
	Rating    float64
	Container string
	Tech      source.Tech
}

type rawEpisode struct {
	ID         Int    `json:"id"`
	EpisodeNum Int    `json:"episode_num"`
	Season     Int    `json:"season"`
	Title      String `json:"title"`
	Container  String `json:"container_extension"`
	Info       struct {
		Name         String              `json:"name"`
		Plot         String              `json:"plot"`
		Overview     String              `json:"overview"`
		DurationSecs Duration            `json:"duration_secs"`
		Duration     Duration            `json:"duration"`
		Image        String              `json:"movie_image"`
		AirDate      String              `json:"air_date"`
		ReleaseDate  String              `json:"releasedate"`
		Rating       Float               `json:"rating"`
		Bitrate      Int                 `json:"bitrate"`
		Video        List[rawStreamInfo] `json:"video"`
		Audio        List[rawStreamInfo] `json:"audio"`
	} `json:"info"`
}

// rawEpisodes accepts episodes grouped by season ({"1": [...]}), a list of lists ([[...], [...]]) or a plain list.
type rawEpisodes []rawEpisode

func (e *rawEpisodes) UnmarshalJSON(b []byte) error {
	*e = nil
	var bySeason map[string]List[rawEpisode]
	if json.Unmarshal(b, &bySeason) == nil {
		for k, list := range bySeason {
			season, _ := strconv.Atoi(k)
			for _, ep := range list {
				if ep.Season == 0 {
					ep.Season = Int(season)
				}
				*e = append(*e, ep)
			}
		}
		return nil
	}
	var nested []List[rawEpisode]
	if json.Unmarshal(b, &nested) == nil {
		for _, list := range nested {
			*e = append(*e, list...)
		}
		return nil
	}
	return nil
}

type rawSeriesInfo struct {
	Info     Obj[rawSeries] `json:"info"`
	Episodes rawEpisodes    `json:"episodes"`
}

// SeriesInfo is the result of get_series_info.
type SeriesInfo struct {
	Series   Series
	Episodes []Episode // sorted by season then number
}

// SeriesInfo calls get_series_info. Provider call: on demand only, and to be cached.
func (c *Client) SeriesInfo(ctx context.Context, seriesID int64) (SeriesInfo, error) {
	var r rawSeriesInfo
	if err := c.call(ctx, "get_series_info", url.Values{"series_id": {strconv.FormatInt(seriesID, 10)}}, &r); err != nil {
		return SeriesInfo{}, err
	}
	out := SeriesInfo{Series: r.Info.V.series()}
	if out.Series.SeriesID == 0 {
		out.Series.SeriesID = seriesID
	}
	for _, e := range r.Episodes {
		if e.ID == 0 {
			continue
		}
		ep := Episode{
			ID:        int64(e.ID),
			Season:    int(e.Season),
			Number:    int(e.EpisodeNum),
			Title:     firstNonEmpty(string(e.Title), string(e.Info.Name)),
			Plot:      firstNonEmpty(string(e.Info.Plot), string(e.Info.Overview)),
			Duration:  int(e.Info.DurationSecs),
			Image:     string(e.Info.Image),
			AirDate:   firstNonEmpty(string(e.Info.AirDate), string(e.Info.ReleaseDate)),
			Rating:    float64(e.Info.Rating),
			Container: containerOf(string(e.Container)),
		}
		if ep.Duration == 0 {
			ep.Duration = int(e.Info.Duration)
		}
		ep.Tech = techOf(ep.Container, int(e.Info.Bitrate), ep.Duration, e.Info.Video, e.Info.Audio)
		out.Episodes = append(out.Episodes, ep)
	}
	sortEpisodes(out.Episodes)
	return out, nil
}

// --- Playback ---

// StreamURL builds the playback address of a movie ("movie"), an episode ("series") or a channel ("live"). It contains the
// credentials: internal use only (local relay), never sent to the browser nor logged.
func (c *Client) StreamURL(kind string, id int64, container string) string {
	path := "movie"
	switch kind {
	case "episode", "series":
		path = "series"
	case "live":
		path = "live"
	}
	return fmt.Sprintf("%s/%s/%s/%s/%d.%s", c.base, path, url.PathEscape(c.user), url.PathEscape(c.pass), id, containerOf(container))
}

// ErrBusy is returned when the provider refuses the stream because no connection is free.
var ErrBusy = source.ErrBusy

// Open opens a stream, relaying the Range header. Redirects (streaming servers) are followed.
func (c *Client) Open(ctx context.Context, kind string, id int64, container, rangeHeader string) (*http.Response, error) {
	return c.openURL(ctx, c.StreamURL(kind, id, container), rangeHeader)
}

// busyRetries: delays before requesting again a stream the provider refuses for lack of a free connection. Right after
// a change of movie or channel, it still counts the connection that just closed and frees it within a few
// seconds; a connection really in use elsewhere is still refused after these attempts.
var busyRetries = []time.Duration{2 * time.Second, 4 * time.Second}

// openURL opens a stream address (built address, or final address after a redirect to a streaming
// server), retrying for a moment if the provider answers "connections busy".
func (c *Client) openURL(ctx context.Context, u, rangeHeader string) (*http.Response, error) {
	resp, err := c.openOnce(ctx, u, rangeHeader)
	for _, wait := range busyRetries {
		if !errors.Is(err, ErrBusy) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		resp, err = c.openOnce(ctx, u, rangeHeader)
	}
	return resp, err
}

func (c *Client) openOnce(ctx context.Context, u, rangeHeader string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, errors.New(c.redact(err.Error()))
	}
	req.Header.Set("User-Agent", c.userAgent)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := c.stream.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err() // playback abandoned: nothing to report
		}
		return nil, errors.New(c.redact(err.Error()))
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable ||
		resp.StatusCode == 458 || resp.StatusCode == 509:
		// 458 / 509: codes used by some panels for "maximum number of connections reached".
		resp.Body.Close()
		return nil, ErrBusy
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		resp.Body.Close()
		return nil, ErrAuth
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		return resp, nil // past the end of the file: the player recovers with the size it carries
	case resp.StatusCode >= 300:
		resp.Body.Close()
		return nil, source.Unavailable{Msg: fmt.Sprintf("lecture Xtream : HTTP %d", resp.StatusCode)}
	}
	return resp, nil
}

// --- Utilities ---

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

func containerOf(ext string) string {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if ext == "" {
		return "mp4"
	}
	return ext
}

// yearOf extracts a plausible year from the first field that contains one ("2016", "2016-03-10", "10/03/2016").
func yearOf(v ...string) int {
	for _, s := range v {
		s = strings.TrimSpace(s)
		for i := 0; i+4 <= len(s); i++ {
			if y, err := strconv.Atoi(s[i : i+4]); err == nil && y >= 1890 && y <= 2100 {
				if (i == 0 || s[i-1] < '0' || s[i-1] > '9') && (i+4 == len(s) || s[i+4] < '0' || s[i+4] > '9') {
					return y
				}
			}
		}
	}
	return 0
}

func sortEpisodes(eps []Episode) {
	sort.Slice(eps, func(i, j int) bool {
		if eps[i].Season != eps[j].Season {
			return eps[i].Season < eps[j].Season
		}
		if eps[i].Number != eps[j].Number {
			return eps[i].Number < eps[j].Number
		}
		return eps[i].ID < eps[j].ID
	})
}

// location returns the provider's timezone (server_info.timezone), read once; the server's own otherwise. Archive
// addresses give the start in that timezone.
func (c *Client) location(ctx context.Context) *time.Location {
	c.tzMu.Lock()
	defer c.tzMu.Unlock()
	if c.tz != nil {
		return c.tz
	}
	loc := time.Local
	if acc, err := c.Account(ctx); err == nil && acc.ServerTimezone != "" {
		if l, err := time.LoadLocation(acc.ServerTimezone); err == nil {
			loc = l
		}
	}
	c.tz = loc
	return loc
}

// TimeshiftURL is the address of a channel's archive (catch-up): minutes from start, in the provider's timezone.
func (c *Client) TimeshiftURL(ctx context.Context, id int64, start time.Time, minutes int) string {
	return fmt.Sprintf("%s/timeshift/%s/%s/%d/%s/%d.ts", c.base, url.PathEscape(c.user), url.PathEscape(c.pass), max(minutes, 1),
		start.In(c.location(ctx)).Format("2006-01-02:15-04"), id)
}
