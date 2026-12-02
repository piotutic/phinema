package metadata

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/piotutic/phinema/internal/store"
)

// The TMDB hosts. Phinema fetches only from these.
const (
	APIBase   = "https://api.themoviedb.org/3"
	ImageBase = "https://image.tmdb.org/t/p"
)

// TMDB image sizes Phinema downloads, from the sizes TMDB's configuration
// lists for each kind of image.
const (
	PosterSize    = "w500"
	BackdropSize  = "w1280"
	StillSize     = "w300"
	ProfileSize   = "w185"
	ThumbnailSize = "w185" // candidate posters in the fix-match list
)

const (
	maxJSON  = 4 << 20
	maxImage = 10 << 20
	// maxCast is how many cast members are kept per title.
	maxCast = 20
	// TMDB allows around 40 requests a second; stay well under it.
	requestsPerSecond = 10
	maxConcurrent     = 4
	maxRetries        = 3
	maxRetryWait      = 30 * time.Second
)

// imagePathRe is what an image path in a TMDB response looks like. Only such
// paths are appended to ImageBase; nothing else from a response is fetched.
var imagePathRe = regexp.MustCompile(`^/[A-Za-z0-9]{1,64}\.(jpg|png)$`)

// validImagePath reports whether p looks like a TMDB image path.
func validImagePath(p string) bool {
	return imagePathRe.MatchString(p)
}

var imageSizes = map[string]bool{PosterSize: true, BackdropSize: true, StillSize: true, ProfileSize: true}

// TMDBOptions configures a TMDB client.
type TMDBOptions struct {
	// Key returns the current credential: a v3 API key or a v4 read access
	// token. While it returns "", every call fails with ErrDisabled without a
	// request.
	Key func() string
	// Version goes into the User-Agent.
	Version string
	// APIBase and ImageBase replace the TMDB hosts in tests.
	APIBase, ImageBase string
	// Retry is the first wait after a 429 or 5xx answer; it doubles on each
	// retry. Tests shorten it.
	Retry time.Duration
}

// TMDB is a client for The Movie Database: polite (rate limited, bounded
// concurrency, backoff on 429 and 5xx) and careful with what it fetches.
type TMDB struct {
	key       func() string
	userAgent string
	api       string
	images    string
	retry     time.Duration
	http      *http.Client
	limiter   *rate.Limiter
	slots     chan struct{}
}

// NewTMDB builds a TMDB client.
func NewTMDB(o TMDBOptions) *TMDB {
	return &TMDB{
		key:       o.Key,
		userAgent: "Phinema/" + cmp.Or(o.Version, "dev"),
		api:       strings.TrimRight(cmp.Or(o.APIBase, APIBase), "/"),
		images:    strings.TrimRight(cmp.Or(o.ImageBase, ImageBase), "/"),
		retry:     cmp.Or(o.Retry, time.Second),
		http: &http.Client{
			Timeout: 30 * time.Second,
			// Answers are used as they come; a redirect could point anywhere.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		limiter: rate.NewLimiter(requestsPerSecond, requestsPerSecond),
		slots:   make(chan struct{}, maxConcurrent),
	}
}

// Search implements Provider.
func (c *TMDB) Search(ctx context.Context, kind, query string, year *int, lang string) ([]Candidate, error) {
	q := url.Values{"query": {query}, "include_adult": {"false"}, "language": {lang}}
	path, yearParam := "/search/movie", "primary_release_year"
	if kind == store.Show {
		path, yearParam = "/search/tv", "first_air_date_year"
	}
	if year != nil {
		q.Set(yearParam, strconv.Itoa(*year))
	}
	var res struct {
		Results []struct {
			ID            int64  `json:"id"`
			Adult         bool   `json:"adult"`
			Title         string `json:"title"`
			Name          string `json:"name"`
			OriginalTitle string `json:"original_title"`
			OriginalName  string `json:"original_name"`
			ReleaseDate   string `json:"release_date"`
			FirstAirDate  string `json:"first_air_date"`
			Overview      string `json:"overview"`
			PosterPath    string `json:"poster_path"`
		} `json:"results"`
	}
	if err := c.getJSON(ctx, path, q, &res); err != nil {
		return nil, err
	}
	out := []Candidate{}
	for _, r := range res.Results {
		if r.Adult || r.ID <= 0 {
			continue
		}
		out = append(out, Candidate{
			ID:            r.ID,
			Title:         cmp.Or(r.Title, r.Name),
			OriginalTitle: cmp.Or(r.OriginalTitle, r.OriginalName),
			Year:          yearOf(cmp.Or(r.ReleaseDate, r.FirstAirDate)),
			Overview:      r.Overview,
			Poster:        imagePath(r.PosterPath),
		})
	}
	return out, nil
}

type tmdbGenre struct {
	Name string `json:"name"`
}

type tmdbCast struct {
	Name        string `json:"name"`
	Adult       bool   `json:"adult"`
	Character   string `json:"character"`
	ProfilePath string `json:"profile_path"`
	Order       int    `json:"order"`
	Roles       []struct {
		Character string `json:"character"`
	} `json:"roles"`
}

// Details implements Provider. Movies come with their credits, shows with
// the cast of all their seasons.
func (c *TMDB) Details(ctx context.Context, kind string, id int64, lang string) (Details, error) {
	var res struct {
		ID           int64       `json:"id"`
		Adult        bool        `json:"adult"`
		Title        string      `json:"title"`
		Name         string      `json:"name"`
		ReleaseDate  string      `json:"release_date"`
		FirstAirDate string      `json:"first_air_date"`
		Overview     string      `json:"overview"`
		Runtime      int         `json:"runtime"`
		RunTimes     []int       `json:"episode_run_time"`
		Genres       []tmdbGenre `json:"genres"`
		VoteAverage  float64     `json:"vote_average"`
		VoteCount    int         `json:"vote_count"`
		PosterPath   string      `json:"poster_path"`
		BackdropPath string      `json:"backdrop_path"`
		Seasons      []struct {
			SeasonNumber int `json:"season_number"`
		} `json:"seasons"`
		Credits          struct{ Cast []tmdbCast } `json:"credits"`
		AggregateCredits struct{ Cast []tmdbCast } `json:"aggregate_credits"`
	}
	path, extra := fmt.Sprintf("/movie/%d", id), "credits"
	if kind == store.Show {
		path, extra = fmt.Sprintf("/tv/%d", id), "aggregate_credits"
	}
	q := url.Values{"language": {lang}, "append_to_response": {extra}}
	if err := c.getJSON(ctx, path, q, &res); err != nil {
		return Details{}, err
	}
	if res.Adult || res.ID != id {
		return Details{}, ErrNotFound
	}
	d := Details{Metadata: store.Metadata{
		Provider:   "tmdb",
		ProviderID: res.ID,
		Language:   lang,
		Title:      cmp.Or(res.Title, res.Name),
		Year:       yearOf(cmp.Or(res.ReleaseDate, res.FirstAirDate)),
		Overview:   res.Overview,
		Poster:     imagePath(res.PosterPath),
		Backdrop:   imagePath(res.BackdropPath),
	}}
	if res.Runtime > 0 {
		d.Runtime = &res.Runtime
	} else if len(res.RunTimes) > 0 && res.RunTimes[0] > 0 {
		d.Runtime = &res.RunTimes[0]
	}
	for _, g := range res.Genres {
		d.Genres = append(d.Genres, g.Name)
	}
	if res.VoteCount > 0 {
		d.Rating = &res.VoteAverage
	}
	for _, s := range res.Seasons {
		d.Seasons = append(d.Seasons, s.SeasonNumber)
	}
	cast := slices.Concat(res.Credits.Cast, res.AggregateCredits.Cast)
	slices.SortStableFunc(cast, func(a, b tmdbCast) int { return a.Order - b.Order })
	for _, p := range cast {
		if len(d.Cast) == maxCast {
			break
		}
		if p.Adult || p.Name == "" {
			continue
		}
		role := p.Character
		if len(p.Roles) > 0 {
			role = p.Roles[0].Character
		}
		d.Cast = append(d.Cast, store.Credit{Name: p.Name, Role: role, Photo: imagePath(p.ProfilePath)})
	}
	return d, nil
}

// Season implements Provider.
func (c *TMDB) Season(ctx context.Context, showID int64, season int, lang string) ([]store.Episode, error) {
	var res struct {
		Episodes []struct {
			SeasonNumber  int    `json:"season_number"`
			EpisodeNumber int    `json:"episode_number"`
			Name          string `json:"name"`
			Overview      string `json:"overview"`
			AirDate       string `json:"air_date"`
			Runtime       int    `json:"runtime"`
			StillPath     string `json:"still_path"`
		} `json:"episodes"`
	}
	path := fmt.Sprintf("/tv/%d/season/%d", showID, season)
	if err := c.getJSON(ctx, path, url.Values{"language": {lang}}, &res); err != nil {
		return nil, err
	}
	out := []store.Episode{}
	for _, e := range res.Episodes {
		if e.SeasonNumber != season || e.EpisodeNumber < 0 {
			continue
		}
		ep := store.Episode{
			Season: season, Episode: e.EpisodeNumber, Name: e.Name, Overview: e.Overview,
			Still: imagePath(e.StillPath),
		}
		if yearOf(e.AirDate) != nil {
			ep.AirDate = e.AirDate[:10]
		}
		if e.Runtime > 0 {
			ep.Runtime = &e.Runtime
		}
		out = append(out, ep)
	}
	return out, nil
}

// Image implements Provider. The path must look like a TMDB image path and
// the answer must be a JPEG or PNG image.
func (c *TMDB) Image(ctx context.Context, size, path string) ([]byte, error) {
	if !validImagePath(path) || !imageSizes[size] {
		return nil, fmt.Errorf("%w: not a TMDB image path", ErrNotFound)
	}
	if c.key() == "" {
		return nil, ErrDisabled
	}
	body, ctype, err := c.get(ctx, c.images+"/"+size+path, nil, maxImage)
	if err != nil {
		return nil, err
	}
	sniffed := http.DetectContentType(body)
	if (ctype != "image/jpeg" && ctype != "image/png") || sniffed != ctype {
		return nil, failed(false, "TMDB image %s is not a JPEG or PNG (%s)", path, ctype)
	}
	return body, nil
}

func (c *TMDB) getJSON(ctx context.Context, path string, q url.Values, v any) error {
	key := strings.TrimSpace(c.key())
	if key == "" {
		return ErrDisabled
	}
	header := http.Header{}
	if isAccessToken(key) {
		header.Set("Authorization", "Bearer "+key)
	} else {
		q.Set("api_key", key)
	}
	body, ctype, err := c.get(ctx, c.api+path+"?"+q.Encode(), header, maxJSON)
	if err != nil {
		return err
	}
	if ctype != "application/json" {
		return failed(false, "TMDB answered %s instead of JSON", ctype)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return failed(false, "TMDB answer: %v", err)
	}
	return nil
}

// isAccessToken tells a v4 read access token (a JWT) from a v3 API key.
func isAccessToken(key string) bool {
	return strings.HasPrefix(key, "eyJ") && strings.Count(key, ".") == 2
}

// get fetches a URL, waiting its turn and retrying on 429, 5xx and network
// errors. It returns the body and its media type.
func (c *TMDB) get(ctx context.Context, u string, header http.Header, limit int64) ([]byte, string, error) {
	wait := c.retry
	for attempt := 0; ; attempt++ {
		body, ctype, retryAfter, err := c.once(ctx, u, header, limit)
		var pe *providerError
		if err == nil || !errors.As(err, &pe) || !pe.temporary || attempt == maxRetries || ctx.Err() != nil {
			return body, ctype, err
		}
		pause := min(max(wait, retryAfter), maxRetryWait)
		wait *= 2
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(pause):
		}
	}
}

// providerError is a failure on TMDB's side or on the way there, rather
// than in Phinema. A temporary one is worth retrying.
type providerError struct {
	msg       string
	temporary bool
}

func (e *providerError) Error() string { return e.msg }

func failed(temporary bool, format string, args ...any) error {
	return &providerError{fmt.Sprintf(format, args...), temporary}
}

// IsProviderError reports whether err is a failure of TMDB (an error answer,
// a refused key, an unreachable host) rather than of Phinema.
func IsProviderError(err error) bool {
	var pe *providerError
	return errors.As(err, &pe) || errors.Is(err, ErrUnauthorized)
}

func (c *TMDB) once(ctx context.Context, u string, header http.Header, limit int64) ([]byte, string, time.Duration, error) {
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, "", 0, err
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, "", 0, ctx.Err()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", 0, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("User-Agent", c.userAgent)
	res, err := c.http.Do(req)
	if err != nil {
		// The URL may carry the API key; report only the cause.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		if ctx.Err() != nil {
			return nil, "", 0, ctx.Err()
		}
		return nil, "", 0, failed(true, "TMDB request failed: %v", err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
		var after time.Duration
		if secs, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && secs > 0 {
			after = time.Duration(secs) * time.Second
		}
		return nil, "", after, failed(true, "TMDB answered %d", res.StatusCode)
	case res.StatusCode == http.StatusUnauthorized:
		return nil, "", 0, ErrUnauthorized
	case res.StatusCode == http.StatusNotFound:
		return nil, "", 0, ErrNotFound
	case res.StatusCode != http.StatusOK:
		return nil, "", 0, failed(false, "TMDB answered %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, "", 0, failed(true, "TMDB answer cut short: %v", err)
	}
	if int64(len(body)) > limit {
		return nil, "", 0, failed(false, "TMDB answer larger than %d bytes", limit)
	}
	ctype, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	return body, ctype, 0, nil
}

// imagePath keeps an image path from a response only when it looks like one.
func imagePath(p string) string {
	if validImagePath(p) {
		return p
	}
	return ""
}

// yearOf reads the year of a YYYY-MM-DD date.
func yearOf(date string) *int {
	if len(date) < 10 || date[4] != '-' {
		return nil
	}
	y, err := strconv.Atoi(date[:4])
	if err != nil || y < 1800 {
		return nil
	}
	return &y
}
