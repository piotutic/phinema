package testutil

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Credentials the fake TMDB accepts: a v3 API key, and a v4 read access
// token (shaped like a JWT, as real ones are).
const (
	TMDBKey   = "fake-v3-api-key"
	TMDBToken = "eyJhbGciOiJub25lIn0.eyJzdWIiOiJwaGluZW1hLXRlc3QifQ.c2lnbmF0dXJl"
)

// Ids of the entries the fake TMDB knows.
const (
	TMDBBigBuckBunny = 1001
	TMDBSintel       = 1002
	TMDBTearsOfSteel = 1003
	TMDBSintelExtras = 1004
	TMDBPioneerOne   = 2001
)

type fakeMovie struct {
	id                    int
	title, date, overview string
	poster, backdrop      string
	runtime               int
	genres                []string
	cast                  [][3]string // name, character, profile path
	adult                 bool
}

// The fixtures: free films and a free show. Overviews are our own words.
var fakeMovies = []fakeMovie{
	{id: TMDBSintelExtras, title: "Sintel: Behind the Dragon", date: "2011-02-01",
		overview: "A short documentary about the making of an open movie.", poster: "/sintelextras.jpg"},
	{id: TMDBBigBuckBunny, title: "Big Buck Bunny", date: "2008-04-10",
		overview: "A large, gentle rabbit takes playful revenge on three bullying rodents.",
		poster:   "/bbbposter.jpg", backdrop: "/bbbbackdrop.jpg", runtime: 10, genres: []string{"Animation", "Comedy"},
		cast: [][3]string{{"Voice Artist One", "Bunny", "/castbunny.jpg"}, {"Voice Artist Two", "Squirrel", ""}}},
	{id: TMDBSintel, title: "Sintel", date: "2010-09-27",
		overview: "A young woman searches the wilderness for the baby dragon she once raised.",
		poster:   "/sintelposter.jpg", backdrop: "/sintelbackdrop.jpg", runtime: 15, genres: []string{"Animation", "Fantasy"},
		cast: [][3]string{{"Voice Artist Three", "Sintel", "/castsintel.jpg"}}},
	{id: 1999, title: "Sintel Adult Parody", date: "2012-01-01", adult: true, poster: "/adult.jpg"},
	// Its image paths are not TMDB paths; a client must not fetch them.
	{id: TMDBTearsOfSteel, title: "Tears of Steel", date: "2012-09-26",
		overview: "In a future Amsterdam, scientists try to undo a past mistake with robots and memories.",
		poster:   "http://images.example.com/steel.jpg", backdrop: "/../../etc/passwd.jpg", runtime: 12,
		genres: []string{"Science Fiction"}},
}

var fakeShow = struct {
	id                   int
	name, date, overview string
	poster, backdrop     string
	episodes             [][2]string // name, overview of season 1
}{
	id: TMDBPioneerOne, name: "Pioneer One", date: "2010-06-16",
	overview: "An object falls from the sky over Canada and a federal agent is sent to find out what it is.",
	poster:   "/pioneerposter.jpg", backdrop: "/pioneerbackdrop.jpg",
	episodes: [][2]string{
		{"Arrival", "Agents reach the crash site and find more than debris."},
		{"Quarantine", "The stranger is held while the agencies argue over him."},
		{"Questions", "The interviews begin and the answers raise more doubts."},
	},
}

// FakeTMDB is a stand-in for the TMDB API and image host, built on
// httptest. It counts every request it gets.
type FakeTMDB struct {
	// APIBase and ImageBase are the URLs to hand a client.
	APIBase, ImageBase string

	mu       sync.Mutex
	requests []string
	status   int
	jpeg     []byte
}

// NewFakeTMDB starts a fake TMDB that lives as long as the test.
func NewFakeTMDB(t *testing.T) *FakeTMDB {
	t.Helper()
	f := &FakeTMDB{jpeg: tinyJPEG()}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.APIBase, f.ImageBase = srv.URL+"/3", srv.URL+"/t/p"
	return f
}

// Requests returns the path and query of every request so far.
func (f *FakeTMDB) Requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

// Count returns how many requests had a path starting with prefix.
func (f *FakeTMDB) Count(prefix string) int {
	n := 0
	for _, r := range f.Requests() {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	return n
}

// FailWith makes every API request answer with status; 0 restores answers.
func (f *FakeTMDB) FailWith(status int) {
	f.mu.Lock()
	f.status = status
	f.mu.Unlock()
}

func (f *FakeTMDB) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.URL.RequestURI())
	status := f.status
	f.mu.Unlock()

	if size, file, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/t/p/"), "/"); ok && strings.HasPrefix(r.URL.Path, "/t/p/") {
		f.serveImage(w, size, "/"+file)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+TMDBToken && r.URL.Query().Get("api_key") != TMDBKey {
		fail(w, http.StatusUnauthorized, 7, "Invalid API key: You must be granted a valid key.")
		return
	}
	if status != 0 {
		fail(w, status, 0, "fake failure")
		return
	}
	q := r.URL.Query()
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/3"), "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "search" && parts[1] == "movie":
		var results []any
		for _, m := range fakeMovies {
			if matches(m.title, q.Get("query")) && yearIs(m.date, q.Get("primary_release_year")) {
				results = append(results, map[string]any{
					"id": m.id, "adult": m.adult, "title": m.title, "original_title": m.title,
					"release_date": m.date, "overview": m.overview, "poster_path": nullable(m.poster),
				})
			}
		}
		page(w, results)
	case len(parts) == 2 && parts[0] == "search" && parts[1] == "tv":
		var results []any
		if matches(fakeShow.name, q.Get("query")) && yearIs(fakeShow.date, q.Get("first_air_date_year")) {
			results = append(results, map[string]any{
				"id": fakeShow.id, "adult": false, "name": fakeShow.name, "original_name": fakeShow.name,
				"first_air_date": fakeShow.date, "overview": fakeShow.overview, "poster_path": fakeShow.poster,
			})
		}
		page(w, results)
	case len(parts) == 2 && parts[0] == "movie":
		for _, m := range fakeMovies {
			if strconv.Itoa(m.id) == parts[1] && strings.Contains(q.Get("append_to_response"), "credits") {
				var cast []any
				for i, c := range m.cast {
					cast = append(cast, map[string]any{"name": c[0], "character": c[1], "profile_path": nullable(c[2]), "order": i})
				}
				var genres []any
				for i, g := range m.genres {
					genres = append(genres, map[string]any{"id": i + 1, "name": g})
				}
				writeJSONBody(w, map[string]any{
					"id": m.id, "adult": m.adult, "title": localised(m.title, q.Get("language")),
					"release_date": m.date, "overview": localised(m.overview, q.Get("language")),
					"runtime": m.runtime, "genres": genres, "vote_average": 7.25, "vote_count": 100,
					"poster_path": nullable(m.poster), "backdrop_path": nullable(m.backdrop),
					"credits": map[string]any{"cast": cast},
				})
				return
			}
		}
		fail(w, http.StatusNotFound, 34, "The resource you requested could not be found.")
	case len(parts) == 2 && parts[0] == "tv" && parts[1] == strconv.Itoa(fakeShow.id):
		writeJSONBody(w, map[string]any{
			"id": fakeShow.id, "adult": false, "name": localised(fakeShow.name, q.Get("language")),
			"first_air_date": fakeShow.date, "overview": localised(fakeShow.overview, q.Get("language")),
			"episode_run_time": []int{35}, "genres": []any{map[string]any{"id": 1, "name": "Drama"}},
			"vote_average": 6.5, "vote_count": 40, "poster_path": fakeShow.poster, "backdrop_path": fakeShow.backdrop,
			"seasons": []any{map[string]any{"season_number": 0}, map[string]any{"season_number": 1}},
			"aggregate_credits": map[string]any{"cast": []any{map[string]any{
				"name": "Actor One", "profile_path": "/castagent.jpg", "order": 0,
				"roles": []any{map[string]any{"character": "Agent", "episode_count": 3}},
			}}},
		})
	case len(parts) == 4 && parts[0] == "tv" && parts[1] == strconv.Itoa(fakeShow.id) && parts[2] == "season" && parts[3] == "1":
		var eps []any
		for i, e := range fakeShow.episodes {
			eps = append(eps, map[string]any{
				"season_number": 1, "episode_number": i + 1, "name": localised(e[0], q.Get("language")),
				"overview": e[1], "air_date": fmt.Sprintf("2010-06-%02d", 16+7*i), "runtime": 35,
				"still_path": fmt.Sprintf("/pioneerstill%d.jpg", i+1),
			})
		}
		writeJSONBody(w, map[string]any{"season_number": 1, "episodes": eps})
	default:
		fail(w, http.StatusNotFound, 34, "The resource you requested could not be found.")
	}
}

func (f *FakeTMDB) serveImage(w http.ResponseWriter, size, file string) {
	if strings.HasPrefix(file, "/broken") {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>not an image</html>"))
		return
	}
	known := file == fakeShow.poster || file == fakeShow.backdrop || strings.HasPrefix(file, "/pioneerstill") ||
		file == "/castagent.jpg"
	for _, m := range fakeMovies {
		known = known || file == m.poster || file == m.backdrop
		for _, c := range m.cast {
			known = known || file == c[2]
		}
	}
	if !known || size == "" {
		fail(w, http.StatusNotFound, 34, "The resource you requested could not be found.")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(f.jpeg)
}

// localised marks text fetched in another language than English, so tests
// can see which language a field was fetched in.
func localised(s, lang string) string {
	if lang == "" || lang == "en-US" {
		return s
	}
	return "[" + lang + "] " + s
}

func matches(title, query string) bool {
	return query != "" && strings.Contains(strings.ToLower(title), strings.ToLower(query))
}

func yearIs(date, year string) bool {
	return year == "" || strings.HasPrefix(date, year+"-")
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func page(w http.ResponseWriter, results []any) {
	if results == nil {
		results = []any{}
	}
	writeJSONBody(w, map[string]any{"page": 1, "results": results, "total_pages": 1, "total_results": len(results)})
}

func fail(w http.ResponseWriter, status, code int, msg string) {
	w.Header().Set("Content-Type", "application/json;charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"success": false, "status_code": code, "status_message": msg})
}

func writeJSONBody(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json;charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

// tinyJPEG makes a small valid JPEG.
func tinyJPEG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 4, 6))
	for x := range 4 {
		for y := range 6 {
			img.Set(x, y, color.RGBA{uint8(40 * x), uint8(30 * y), 120, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		panic(err)
	}
	return buf.Bytes()
}
