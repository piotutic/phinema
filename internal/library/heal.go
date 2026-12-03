package library

import (
	"slices"
	"strconv"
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
// kept (see userSet and renumbered). It returns how many items changed.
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

	due := 0
	for _, t := range torrents {
		if t.ParsedWith < ParserVersion {
			due += len(byTorrent[t.InfoHash])
		}
	}
	// Without a copy of the library as it was, nothing is changed: the old
	// readings still work, and the next start tries again.
	if due > 0 {
		file, err := ensureBackup(l.store, "pre-reparse-"+strconv.Itoa(ParserVersion))
		if err != nil {
			l.log.Warn("file names not read again: the database could not be backed up first", "error", err)
			l.setNotice(backupNotice)
			return 0, nil
		}
		l.log.Info("reading file names again; the database was backed up first", "backup", file)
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
		var update, renumber []store.Item
		for i, it := range its {
			p := parsed[i]
			if sameReading(it, p) {
				continue
			}
			if !userSet(it, byID[it.TitleID], t.Name) {
				it.Title, it.Year, it.Kind = p.Title, p.Year, p.Kind
				it.Season, it.Episode, it.EpisodeEnd = p.Season, p.Episode, p.EpisodeEnd
				update = append(update, it)
				continue
			}
			if n, ok := renumbered(it, p); ok {
				renumber = append(renumber, n)
			}
		}
		gone, err := l.store.Reparse(t.InfoHash, update, renumber, ParserVersion, metadata.Normalize, now())
		if err != nil {
			return changed, err
		}
		l.meta.Forget(gone...)
		changed += len(update) + len(renumber)
	}
	// A run that stopped between deleting titles and their images left the
	// images behind.
	if titles, err = l.store.Titles(); err == nil {
		keep := map[int64]bool{}
		for _, t := range titles {
			keep[t.ID] = true
		}
		l.meta.ForgetOthers(keep)
	}
	// The backup guarded this reading; the next one makes its own.
	if due > 0 {
		if err := l.store.ForgetBackup(); err != nil {
			return changed, err
		}
	}
	return changed, nil
}

// backupNotice tells the owner why files keep their older readings; the
// server log has the error.
const backupNotice = "Library not updated: the database could not be backed up. See the server log."

// ensureBackup is the backup heal needs first; tests make it fail.
var ensureBackup = (*store.Store).EnsureBackup

// userSet reports whether the user decided what an item is, so that a new
// reading of its file name must not move it to another title: they named it
// or chose its episode, matched its title by hand or unmatched it, or renamed
// its title. An item named before that was recorded is recognised by a name
// that is not in its path.
func userSet(it store.Item, t store.Title, torrentName string) bool {
	if it.UserSet || t.Match == store.MatchManual || t.Match == store.MatchOff {
		return true
	}
	name := metadata.Normalize(it.Title)
	if t.ID != 0 && metadata.Normalize(t.LocalTitle) != name {
		return true
	}
	return !strings.Contains(metadata.Normalize(it.Path+" "+torrentName), name)
}

// renumbered returns an item the user decided with the episode numbers of a
// new reading, when that reading is of the same kind and name, so the item
// stays in its title. An episode the user placed keeps its season and
// episode, and only takes the last episode of a reading that agrees on them.
func renumbered(it store.Item, p Parsed) (store.Item, bool) {
	if it.Kind != p.Kind || metadata.Normalize(it.Title) != metadata.Normalize(p.Title) {
		return it, false
	}
	n := it
	if it.UserSet {
		if !eqInt(it.Season, p.Season) || !eqInt(it.Episode, p.Episode) {
			return it, false
		}
		n.EpisodeEnd = p.EpisodeEnd
	} else {
		n.Season, n.Episode, n.EpisodeEnd = p.Season, p.Episode, p.EpisodeEnd
	}
	same := eqInt(n.Season, it.Season) && eqInt(n.Episode, it.Episode) && eqInt(n.EpisodeEnd, it.EpisodeEnd)
	return n, !same
}

func eqInt(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// sameReading reports whether an item already holds what was parsed.
func sameReading(it store.Item, p Parsed) bool {
	return it.Title == p.Title && it.Kind == p.Kind && eqInt(it.Year, p.Year) &&
		eqInt(it.Season, p.Season) && eqInt(it.Episode, p.Episode) && eqInt(it.EpisodeEnd, p.EpisodeEnd)
}
