package library

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/store"
)

// Title is a title as the library shows it: a film or a show, with what is
// known of it and counts from its items. It leaves out the store's
// bookkeeping of lookups.
type Title struct {
	ID   int64
	Kind string
	// LocalTitle and LocalYear are parsed from file names, or set by the user.
	LocalTitle string
	LocalYear  *int
	Title      string
	Year       *int
	Overview   string
	// Runtime is in minutes; for a show, a typical episode's.
	Runtime *int
	// Genres are film genres: a show's combined ones are split (see
	// metadata.Genres). Never nil.
	Genres []string
	// Rating is the provider's average vote, from 0 to 10.
	Rating *float64
	// Poster and Backdrop are the provider's image paths, such as
	// "/abc.jpg"; "" means there is no image on disk.
	Poster     string
	Backdrop   string
	Provider   string
	ProviderID *int64
	Match      string
	ItemCount  int
	// AddedAt is when the title's newest item was added.
	AddedAt int64
	// SeasonCount, EpisodeCount and AvailableCount are a show's seasons and
	// episodes known from the provider or from files, and the episodes with
	// a file; nil for a film.
	SeasonCount, EpisodeCount, AvailableCount *int
}

func toTitle(t store.Title) Title {
	out := Title{
		ID: t.ID, Kind: t.Kind, LocalTitle: t.LocalTitle, LocalYear: t.LocalYear, Title: t.Title, Year: t.Year,
		Overview: t.Overview, Runtime: t.Runtime, Genres: metadata.Genres(t.Genres), Rating: t.Rating,
		Poster: t.Poster, Backdrop: t.Backdrop, Provider: t.Provider, ProviderID: t.ProviderID, Match: t.Match,
		ItemCount: t.ItemCount, AddedAt: t.AddedAt,
	}
	if t.Kind == store.Show {
		out.SeasonCount, out.EpisodeCount, out.AvailableCount = &t.SeasonCount, &t.EpisodeCount, &t.AvailableCount
	}
	return out
}

// TitleDetail is a title with its cast, its items and, for a show, its
// seasons.
type TitleDetail struct {
	Title
	Cast  []store.Credit
	Items []Item
	// Seasons is nil for a film.
	Seasons []Season
}

// Season is one season of a show, its episodes in order.
type Season struct {
	Season   int
	Episodes []Episode
}

// Episode is an episode of a show: one the provider knows, or one only a
// file does (with just its numbers), and the items that hold it.
type Episode struct {
	store.Episode
	// ItemIDs are the items of the episode, in the order of the title's
	// items. Never nil.
	ItemIDs []int64
}

// seasons groups every episode the provider knows, plus any file of an
// episode it does not, by season. A file of several episodes is listed under
// each of them.
func seasons(known []store.Episode, items []Item) []Season {
	type key struct{ season, episode int }
	eps := map[key]*Episode{}
	for _, e := range known {
		eps[key{e.Season, e.Episode}] = &Episode{Episode: e, ItemIDs: []int64{}}
	}
	for _, it := range items {
		if it.Season == nil || it.Episode == nil {
			continue
		}
		last := *it.Episode
		if it.EpisodeEnd != nil {
			last = max(last, *it.EpisodeEnd)
		}
		for n := *it.Episode; n <= last; n++ {
			k := key{*it.Season, n}
			if eps[k] == nil {
				eps[k] = &Episode{Episode: store.Episode{Season: k.season, Episode: k.episode}, ItemIDs: []int64{}}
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
	out := []Season{}
	for _, k := range keys {
		if n := len(out); n == 0 || out[n-1].Season != k.season {
			out = append(out, Season{Season: k.season, Episodes: []Episode{}})
		}
		last := &out[len(out)-1]
		last.Episodes = append(last.Episodes, *eps[k])
	}
	return out
}

// TitlePatch is a correction of a title's name and year; what is left out
// stays as it is.
type TitlePatch struct {
	Title *string
	// SetYear says the year changes to Year, which may be nil to clear it.
	SetYear bool
	Year    *int
}

// DeleteTitle removes a title with all its items: each torrent left without
// items goes with its cached data (see DeleteItem), and the title goes with
// its last item.
func (l *Library) DeleteTitle(id int64) error {
	if _, err := l.store.Title(id); err != nil {
		return mapErr(err)
	}
	items, err := l.store.Items()
	if err != nil {
		return mapErr(err)
	}
	for _, it := range items {
		if it.TitleID != id {
			continue
		}
		if err := l.DeleteItem(it.ID); err != nil && !errors.Is(err, ErrNotFound) {
			return mapErr(err)
		}
	}
	return nil
}

// Titles returns every title with its counts.
func (l *Library) Titles() ([]Title, error) {
	titles, err := l.store.Titles()
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]Title, 0, len(titles))
	for _, t := range titles {
		out = append(out, toTitle(t))
	}
	return out, nil
}

// Title returns one title in full, and has what its Play button would
// start made ready ahead of time (see warm.go).
func (l *Library) Title(id int64) (TitleDetail, error) {
	t, err := l.store.Title(id)
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	d := TitleDetail{Title: toTitle(t), Items: []Item{}}
	if d.Cast, err = l.store.Credits(id); err != nil {
		return TitleDetail{}, mapErr(err)
	}
	episodes, err := l.store.Episodes(id)
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	items, err := l.store.Items()
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	var own []store.Item
	for _, it := range items {
		if it.TitleID == id {
			own = append(own, it)
		}
	}
	torrents, err := l.torrentsOf(own)
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	stats := l.engine.Stats()
	next := nextEpisodes(items)
	for _, it := range own {
		d.Items = append(d.Items, withStats(it, stats, next, torrents))
	}
	if t.Kind == store.Show {
		d.Seasons = seasons(episodes, d.Items)
	}
	// Its page is open: have what Play would start ready, and the health of
	// its items from recent seeder counts.
	l.warmTitle(id)
	asked := map[string]bool{}
	for _, it := range d.Items {
		if !asked[it.InfoHash] {
			asked[it.InfoHash] = true
			l.askSwarm(it.InfoHash)
		}
	}
	return d, nil
}

// UpdateTitle corrects a title's name and year, which drops its match so it
// is looked up again under the new name. What the patch leaves out keeps
// its value. When a title of that name and year already exists, the two
// are merged. It returns the title the items now belong to.
func (l *Library) UpdateTitle(id int64, patch TitlePatch) (TitleDetail, error) {
	cur, err := l.store.Title(id)
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	name, year := cur.LocalTitle, cur.LocalYear
	if patch.Title != nil {
		name = *patch.Title
	}
	if patch.SetYear {
		year = patch.Year
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return TitleDetail{}, fmt.Errorf("%w: title cannot be empty", ErrInvalid)
	}
	if year != nil && (*year < 1870 || *year > 2200) {
		return TitleDetail{}, fmt.Errorf("%w: year must be from 1870 to 2200", ErrInvalid)
	}
	target, err := l.store.RenameTitle(id, name, metadata.Normalize(name), year, now())
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	// Either the title is gone (merged) or its metadata was dropped: its
	// images are no longer used.
	l.meta.Forget(id)
	l.meta.Wake()
	return l.Title(target)
}

// ImagePath returns the file of one of a title's images: its poster or
// backdrop, the still of episode b of season a, or the photo of cast member a.
func (l *Library) ImagePath(titleID int64, role string, a, b int) (string, error) {
	var path string
	switch role {
	case metadata.Poster, metadata.Backdrop:
		t, err := l.store.Title(titleID)
		if err != nil {
			return "", mapErr(err)
		}
		path = t.Poster
		if role == metadata.Backdrop {
			path = t.Backdrop
		}
	case metadata.Still:
		eps, err := l.store.Episodes(titleID)
		if err != nil {
			return "", mapErr(err)
		}
		for _, e := range eps {
			if e.Season == a && e.Episode == b {
				path = e.Still
			}
		}
	case metadata.Profile:
		cast, err := l.store.Credits(titleID)
		if err != nil {
			return "", mapErr(err)
		}
		for _, c := range cast {
			if c.Position == a {
				path = c.Photo
			}
		}
	}
	if path == "" {
		return "", ErrNotFound
	}
	file, err := l.meta.ImageFile(titleID, role, path)
	if err != nil {
		return "", ErrNotFound
	}
	return file, nil
}
