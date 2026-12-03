package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/piotutic/phinema/internal/library"
	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/store"
)

// titleJSON is a title as listed in the library. The counts are for shows
// only.
type titleJSON struct {
	ID         int64    `json:"id"`
	Kind       string   `json:"kind"`
	Title      string   `json:"title"`
	Year       *int     `json:"year"`
	LocalTitle string   `json:"localTitle"`
	LocalYear  *int     `json:"localYear"`
	Overview   string   `json:"overview"`
	Runtime    *int     `json:"runtime"`
	Genres     []string `json:"genres"`
	Rating     *float64 `json:"rating"`
	PosterURL  *string  `json:"posterUrl"`
	Backdrop   *string  `json:"backdropUrl"`
	Match      string   `json:"match"`
	Provider   string   `json:"provider"`
	ProviderID *int64   `json:"providerId"`
	ItemCount  int      `json:"itemCount"`
	AddedAt    int64    `json:"addedAt"`
	Seasons    *int     `json:"seasonCount,omitempty"`
	Episodes   *int     `json:"episodeCount,omitempty"`
	Available  *int     `json:"availableEpisodeCount,omitempty"`
}

type castJSON struct {
	Name      string  `json:"name"`
	Character string  `json:"character"`
	PhotoURL  *string `json:"photoUrl"`
}

type episodeJSON struct {
	Episode  int     `json:"episode"`
	Name     string  `json:"name"`
	Overview string  `json:"overview"`
	AirDate  *string `json:"airDate"`
	Runtime  *int    `json:"runtime"`
	StillURL *string `json:"stillUrl"`
	ItemIDs  []int64 `json:"itemIds"`
}

type seasonJSON struct {
	Season   int           `json:"season"`
	Episodes []episodeJSON `json:"episodes"`
}

type titleDetailJSON struct {
	titleJSON
	Cast    []castJSON   `json:"cast"`
	Items   []itemJSON   `json:"items"`
	Seasons []seasonJSON `json:"seasons,omitempty"`
}

type candidateJSON struct {
	ProviderID    int64   `json:"providerId"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"originalTitle"`
	Year          *int    `json:"year"`
	Overview      string  `json:"overview"`
	PosterURL     *string `json:"posterUrl"`
}

// imageURL is the URL of a downloaded image. It carries the provider's file
// name as a version, so a new image gets a new URL and the old one can be
// cached for good.
func imageURL(base, providerPath string) *string {
	if providerPath == "" {
		return nil
	}
	name := strings.TrimPrefix(providerPath, "/")
	u := base + "?v=" + strings.TrimSuffix(name, path.Ext(name))
	return &u
}

func toTitleJSON(t store.Title) titleJSON {
	base := fmt.Sprintf("/api/titles/%d/", t.ID)
	out := titleJSON{
		ID: t.ID, Kind: t.Kind, Title: t.Title, Year: t.Year, LocalTitle: t.LocalTitle, LocalYear: t.LocalYear,
		Overview: t.Overview, Runtime: t.Runtime, Genres: t.Genres, Rating: t.Rating,
		PosterURL: imageURL(base+metadata.Poster, t.Poster), Backdrop: imageURL(base+metadata.Backdrop, t.Backdrop),
		Match: t.Match, Provider: t.Provider, ProviderID: t.ProviderID,
		ItemCount: t.ItemCount, AddedAt: t.AddedAt,
	}
	if out.Genres == nil {
		out.Genres = []string{}
	}
	if t.Kind == store.Show {
		out.Seasons, out.Episodes, out.Available = &t.SeasonCount, &t.EpisodeCount, &t.AvailableCount
	}
	return out
}

func toTitleDetailJSON(d library.TitleDetail) titleDetailJSON {
	out := titleDetailJSON{
		titleJSON: toTitleJSON(d.Title),
		Cast:      make([]castJSON, 0, len(d.Cast)),
		Items:     make([]itemJSON, 0, len(d.Items)),
	}
	for _, c := range d.Cast {
		out.Cast = append(out.Cast, castJSON{
			Name: c.Name, Character: c.Role,
			PhotoURL: imageURL(fmt.Sprintf("/api/titles/%d/cast/%d/photo", d.ID, c.Position), c.Photo),
		})
	}
	for _, it := range d.Items {
		out.Items = append(out.Items, toItemJSON(it))
	}
	if d.Kind != store.Show {
		return out
	}

	// Every episode the provider knows, plus any file of an episode it does
	// not, grouped by season.
	type key struct{ season, episode int }
	eps := map[key]*episodeJSON{}
	for _, e := range d.Episodes {
		ej := &episodeJSON{
			Episode: e.Episode, Name: e.Name, Overview: e.Overview, Runtime: e.Runtime, ItemIDs: []int64{},
			StillURL: imageURL(fmt.Sprintf("/api/titles/%d/seasons/%d/episodes/%d/still", d.ID, e.Season, e.Episode), e.Still),
		}
		if e.AirDate != "" {
			ej.AirDate = &e.AirDate
		}
		eps[key{e.Season, e.Episode}] = ej
	}
	for _, it := range d.Items {
		if it.Season == nil || it.Episode == nil {
			continue
		}
		// A file of several episodes is listed under each of them.
		last := *it.Episode
		if it.EpisodeEnd != nil {
			last = max(last, *it.EpisodeEnd)
		}
		for n := *it.Episode; n <= last; n++ {
			k := key{*it.Season, n}
			if eps[k] == nil {
				eps[k] = &episodeJSON{Episode: k.episode, ItemIDs: []int64{}}
			}
			eps[k].ItemIDs = append(eps[k].ItemIDs, it.ID)
		}
	}
	keys := slices.SortedFunc(maps.Keys(eps), func(a, b key) int {
		if a.season != b.season {
			return a.season - b.season
		}
		return a.episode - b.episode
	})
	out.Seasons = []seasonJSON{}
	for _, k := range keys {
		if n := len(out.Seasons); n == 0 || out.Seasons[n-1].Season != k.season {
			out.Seasons = append(out.Seasons, seasonJSON{Season: k.season, Episodes: []episodeJSON{}})
		}
		last := &out.Seasons[len(out.Seasons)-1]
		last.Episodes = append(last.Episodes, *eps[k])
	}
	return out
}

func (s *Server) writeTitle(w http.ResponseWriter, status int, id int64) {
	d, err := s.lib.Title(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, status, toTitleDetailJSON(d))
}

func (s *Server) getTitle(w http.ResponseWriter, r *http.Request) {
	if id, ok := itemID(w, r); ok {
		s.writeTitle(w, http.StatusOK, id)
	}
}

// patchTitle takes {"title": "...", "year": 2010}; either may be left out,
// and a null year clears it.
func (s *Server) patchTitle(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	var req struct {
		Title *string         `json:"title"`
		Year  json.RawMessage `json:"year"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	cur, err := s.lib.Title(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	name, year := cur.LocalTitle, cur.LocalYear
	if req.Title != nil {
		name = *req.Title
	}
	if len(req.Year) > 0 {
		year = nil
		if string(req.Year) != "null" {
			var y int
			if json.Unmarshal(req.Year, &y) != nil {
				writeError(w, http.StatusBadRequest, "year must be a whole number or null")
				return
			}
			year = &y
		}
	}
	d, err := s.lib.UpdateTitle(id, name, year)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toTitleDetailJSON(d))
}

// deleteTitle removes a title with all its files and their cached data.
func (s *Server) deleteTitle(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	if err := s.lib.DeleteTitle(id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// getMatches lists provider entries for a manual fix: ?q= defaults to the
// title's local name, ?year= narrows the search.
func (s *Server) getMatches(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	var year *int
	if y := r.URL.Query().Get("year"); y != "" {
		n, err := strconv.Atoi(y)
		if err != nil {
			writeError(w, http.StatusBadRequest, "year must be a whole number")
			return
		}
		year = &n
	}
	cands, err := s.meta.Search(r.Context(), id, r.URL.Query().Get("q"), year)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := struct {
		Candidates []candidateJSON `json:"candidates"`
	}{Candidates: make([]candidateJSON, 0, len(cands))}
	for _, c := range cands {
		cj := candidateJSON{
			ProviderID: c.ID, Title: c.Title, OriginalTitle: c.OriginalTitle, Year: c.Year, Overview: c.Overview,
		}
		if c.Poster != "" {
			u := fmt.Sprintf("/api/titles/%d/matches/%d/poster", id, c.ID)
			cj.PosterURL = &u
		}
		out.Candidates = append(out.Candidates, cj)
	}
	writeJSON(w, http.StatusOK, out)
}

// getCandidatePoster passes on the small poster of an entry listed by
// getMatches, so the browser never contacts the provider.
func (s *Server) getCandidatePoster(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	providerID, err := strconv.ParseInt(r.PathValue("providerId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	data, err := s.meta.CandidatePoster(r.Context(), id, providerID)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Write(data)
}

// putMatch takes {"providerId": 123} and matches the title to that entry.
func (s *Server) putMatch(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	var req struct {
		ProviderID int64 `json:"providerId"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.ProviderID <= 0 {
		writeError(w, http.StatusBadRequest, "providerId must be a positive number")
		return
	}
	if err := s.meta.Match(id, req.ProviderID); err != nil {
		s.fail(w, err)
		return
	}
	s.writeTitle(w, http.StatusOK, id)
}

func (s *Server) deleteMatch(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	if err := s.meta.Unmatch(id); err != nil {
		s.fail(w, err)
		return
	}
	s.writeTitle(w, http.StatusOK, id)
}

// refreshTitle queues a title to be fetched again; it answers at once.
func (s *Server) refreshTitle(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	if err := s.meta.Refresh(id); err != nil {
		s.fail(w, err)
		return
	}
	s.writeTitle(w, http.StatusAccepted, id)
}

// titleImage serves a downloaded image. The path values a and b are the
// season and episode of a still, or the cast position of a photo.
func (s *Server) titleImage(role string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := itemID(w, r)
		if !ok {
			return
		}
		var nums [2]int
		for i, name := range []string{"a", "b"} {
			if v := r.PathValue(name); v != "" {
				n, err := strconv.Atoi(v)
				if err != nil {
					writeError(w, http.StatusNotFound, "not found")
					return
				}
				nums[i] = n
			}
		}
		file, err := s.lib.ImagePath(id, role, nums[0], nums[1])
		if err != nil {
			s.fail(w, err)
			return
		}
		if _, err := os.Stat(file); err != nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		// The URL carries a version, so the image behind it never changes.
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Set("Content-Type", contentTypeOfImage(file))
		http.ServeFile(w, r, file)
	}
}

func contentTypeOfImage(file string) string {
	if strings.HasSuffix(file, ".png") {
		return "image/png"
	}
	return "image/jpeg"
}
