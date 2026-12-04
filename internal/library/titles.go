package library

import (
	"maps"
	"slices"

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
