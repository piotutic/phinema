package library

import (
	"slices"
	"strings"

	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/store"
)

// ParserVersion is the version of the file name parser. Raise it whenever
// the parser reads names differently: on start, the files of every torrent
// read by an older version are read again (see heal).
const ParserVersion = 1

// heal reads the file names of every torrent read by an older parser again,
// and moves the items whose reading changed to the titles they now belong
// to. Titles left without items are deleted. Items keep their ids, so their
// progress, pins, thumbnails and media stay theirs. What the user decided is
// kept (see userSet). It returns how many items changed.
func (l *Library) heal() (int, error) {
	torrents, err := l.store.Torrents()
	if err != nil {
		return 0, err
	}
	items, err := l.store.Items()
	if err != nil {
		return 0, err
	}
	titles, err := l.store.Titles()
	if err != nil {
		return 0, err
	}
	byID := map[int64]store.Title{}
	for _, t := range titles {
		byID[t.ID] = t
	}
	byTorrent := map[string][]store.Item{}
	for _, it := range items {
		byTorrent[it.InfoHash] = append(byTorrent[it.InfoHash], it)
	}

	changed := 0
	for _, t := range torrents {
		if t.ParsedWith >= ParserVersion {
			continue
		}
		its := byTorrent[t.InfoHash]
		slices.SortFunc(its, func(a, b store.Item) int { return a.FileIndex - b.FileIndex })
		paths := make([]string, len(its))
		for i, it := range its {
			paths[i] = it.Path
		}
		parsed := ParseFiles(paths, t.Name, l.knownShow)
		var update []store.Item
		for i, it := range its {
			p := parsed[i]
			if userSet(it, byID[it.TitleID], t.Name) || sameReading(it, p) {
				continue
			}
			it.Title, it.Year, it.Kind = p.Title, p.Year, p.Kind
			it.Season, it.Episode, it.EpisodeEnd = p.Season, p.Episode, p.EpisodeEnd
			update = append(update, it)
		}
		gone, err := l.store.Reparse(t.InfoHash, update, ParserVersion, metadata.Normalize, now())
		if err != nil {
			return changed, err
		}
		l.meta.Forget(gone...)
		changed += len(update)
	}
	return changed, nil
}

// userSet reports whether the user decided what an item is, so that a new
// reading of its file name must leave it alone: they named it or chose its
// episode, matched its title by hand, or renamed its title. An item named
// before that was recorded is recognised by a name that is not in its path.
func userSet(it store.Item, t store.Title, torrentName string) bool {
	if it.UserSet || t.Match == store.MatchManual {
		return true
	}
	name := metadata.Normalize(it.Title)
	if t.ID != 0 && metadata.Normalize(t.LocalTitle) != name {
		return true
	}
	return !strings.Contains(metadata.Normalize(it.Path+" "+torrentName), name)
}

// sameReading reports whether an item already holds what was parsed.
func sameReading(it store.Item, p Parsed) bool {
	eq := func(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	return it.Title == p.Title && it.Kind == p.Kind && eq(it.Year, p.Year) &&
		eq(it.Season, p.Season) && eq(it.Episode, p.Episode) && eq(it.EpisodeEnd, p.EpisodeEnd)
}
