package library

import (
	"errors"
	"fmt"
	"strings"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/store"
)

// Item is a library item with its live download state.
type Item struct {
	store.Item
	Cached int64
	Peers  int
	// Next is the next episode of the same show (see nextEpisodes); 0 when
	// there is none.
	Next int64
	// Health is how quickly it would start playing (see health), and
	// Seeders the seeders it counted, -1 when unknown. SwarmAt and Speed
	// are its torrent's last tracker check and last download speed.
	Health  string
	Seeders int
	SwarmAt int64
	Speed   int64
}

// Snapshot returns every item with live download state, and the torrents
// still waiting for metadata.
func (l *Library) Snapshot() ([]Item, []Pending, error) {
	stored, err := l.store.Items()
	if err != nil {
		return nil, nil, mapErr(err)
	}
	torrents, err := l.store.Torrents()
	if err != nil {
		return nil, nil, mapErr(err)
	}
	stats := l.engine.Stats()

	next := nextEpisodes(stored)
	byHash := byInfoHash(torrents)
	items := make([]Item, 0, len(stored))
	for _, it := range stored {
		items = append(items, withStats(it, stats, next, byHash))
	}
	pending := []Pending{}
	for _, t := range torrents {
		if t.MetaInfo == nil {
			pending = append(pending, Pending{
				InfoHash: t.InfoHash, Name: t.Name, Peers: stats[t.InfoHash].Peers, AddedAt: t.AddedAt,
			})
		}
	}
	return items, pending, nil
}

// Item returns one item with live download state.
func (l *Library) Item(id int64) (Item, error) {
	it, err := l.store.Item(id)
	if err != nil {
		return Item{}, mapErr(err)
	}
	all, err := l.store.Items()
	if err != nil {
		return Item{}, mapErr(err)
	}
	torrents, err := l.torrentsOf([]store.Item{it})
	if err != nil {
		return Item{}, mapErr(err)
	}
	return withStats(it, l.engine.Stats(), nextEpisodes(all), torrents), nil
}

// torrentsOf reads the torrents of its, keyed by info hash, one read per
// torrent rather than every torrent with its metainfo. A torrent not found
// is the zero Torrent, so its items read as never checked.
func (l *Library) torrentsOf(its []store.Item) (map[string]store.Torrent, error) {
	out := map[string]store.Torrent{}
	for _, it := range its {
		if _, ok := out[it.InfoHash]; ok {
			continue
		}
		t, err := l.store.Torrent(it.InfoHash)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		out[it.InfoHash] = t
	}
	return out, nil
}

// byInfoHash keys torrents by info hash, for withStats.
func byInfoHash(torrents []store.Torrent) map[string]store.Torrent {
	out := make(map[string]store.Torrent, len(torrents))
	for _, t := range torrents {
		out[t.InfoHash] = t
	}
	return out
}

func withStats(it store.Item, stats map[string]engine.Stats, next map[int64]int64, torrents map[string]store.Torrent) Item {
	out := Item{Item: it, Next: next[it.ID]}
	s, ok := stats[it.InfoHash]
	if ok {
		out.Peers = s.Peers
		if it.FileIndex < len(s.FileCompleted) {
			out.Cached = s.FileCompleted[it.FileIndex]
		}
	}
	t := torrents[it.InfoHash]
	out.SwarmAt, out.Speed = t.SwarmAt, t.Speed
	// A torrent that is not loaded has no stats, and so no seeder connected.
	out.Health, out.Seeders = health(out.Cached, it.Size, t, s.Seeders)
	return out
}

// ItemPatch holds the item fields a user may change; nil leaves one as it is.
type ItemPatch struct {
	Title  *string
	Pinned *bool
	// EpisodeOf makes the item an episode of a show in the library.
	EpisodeOf *EpisodeOf
}

// The highest season and episode a file can be placed at.
const (
	maxSeason  = 999
	maxEpisode = 9999
)

// EpisodeOf places a file in a show: TitleID is the show's title, Season
// may be 0 for specials, and Episode starts at 1.
type EpisodeOf struct {
	TitleID         int64
	Season, Episode int
}

// UpdateItem changes whether an item is kept, renames it, or makes it an
// episode of a show. A file's name says which title it belongs to, so a
// renamed item moves to the title of that name (and its year, for a movie),
// which is created and looked up when there is none; the title it leaves is
// deleted when it was its last item. The same goes for the title an item
// leaves for a show.
func (l *Library) UpdateItem(id int64, patch ItemPatch) (Item, error) {
	if patch.Title != nil && patch.EpisodeOf != nil {
		return Item{}, fmt.Errorf("%w: rename a file or make it an episode, not both", ErrInvalid)
	}
	if e := patch.EpisodeOf; e != nil {
		if e.Season < 0 || e.Season > maxSeason || e.Episode < 1 || e.Episode > maxEpisode {
			return Item{}, fmt.Errorf("%w: season must be from 0 to %d and episode from 1 to %d", ErrInvalid, maxSeason, maxEpisode)
		}
		show, err := l.store.Title(e.TitleID)
		if err != nil {
			return Item{}, mapErr(err)
		}
		if show.Kind != store.Show {
			return Item{}, fmt.Errorf("%w: %q is not a show", ErrInvalid, show.Title)
		}
		gone, err := l.store.SetEpisode(id, e.TitleID, e.Season, e.Episode, now())
		if err != nil {
			return Item{}, mapErr(err)
		}
		l.meta.Forget(gone...)
		l.meta.Wake()
	}
	if patch.Title != nil {
		title := strings.TrimSpace(*patch.Title)
		if title == "" {
			return Item{}, fmt.Errorf("%w: title cannot be empty", ErrInvalid)
		}
		gone, err := l.store.RetitleItem(id, title, metadata.Normalize, now())
		if err != nil {
			return Item{}, mapErr(err)
		}
		l.meta.Forget(gone...)
		l.meta.Wake()
	}
	if patch.Pinned != nil {
		if err := l.store.SetPinned(id, *patch.Pinned); err != nil {
			return Item{}, mapErr(err)
		}
	}
	return l.Item(id)
}

// DeleteItem removes an item. When it was the last item of its torrent, the
// torrent and its cached data are removed too, and when it was the last of
// its title, the title and its images.
func (l *Library) DeleteItem(id int64) error {
	infoHash, remaining, gone, err := l.store.DeleteItem(id)
	if err != nil {
		return mapErr(err)
	}
	l.removeThumb(id)
	l.forgetMedia(id)
	l.meta.Forget(gone...)
	if remaining == 0 {
		return l.DeleteTorrent(infoHash)
	}
	return nil
}

// SetProgress records how far an item has been watched.
func (l *Library) SetProgress(id int64, position, duration float64) error {
	if !(duration > 0) || position < 0 || position > duration+1 {
		return fmt.Errorf("%w: position and duration must be positive numbers", ErrInvalid)
	}
	it, err := l.store.Item(id)
	if err != nil {
		return mapErr(err)
	}
	err = l.store.SetProgress(id, store.Progress{Position: position, Duration: duration, UpdatedAt: now()})
	if err != nil {
		return mapErr(err)
	}
	if it.ThumbAt == 0 && position >= min(thumbAfter, duration/2) {
		l.makeThumb(it, position)
	}
	// Someone is watching: the episodes after this one are next.
	l.wakeWarm()
	return nil
}
