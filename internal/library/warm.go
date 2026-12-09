package library

import (
	"context"
	"errors"
	"io"
	"sort"
	"time"

	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
)

// Warming keeps what is likely to be played next ready to start: its torrent
// loaded and among its peers, its media info read, and the first minutes of
// the file on disk. Pressing play on a warm item finds nothing to wait for.
//
// What is warm: the title whose page is open, what is being watched and the
// episodes after it, and the newest titles nobody has started (see
// warmTargets). One file at a time, so a warm-up never takes more of the
// line than one stream would.

const (
	// warmLength is the playing time downloaded at the start of a file (or
	// from where it was left), within warmMin and warmMax bytes.
	warmLength = 3 * time.Minute
	warmMin    = 16 << 20
	warmMax    = 256 << 20
	// warmUnprobed is what is downloaded of a file whose length in time is
	// not known.
	warmUnprobed = 48 << 20
	// warmEdge is how much of each end of a file is fetched first: a
	// container keeps its index at one end or the other, and both a probe
	// and a player read it before anything else.
	warmEdge = 4 << 20
	// warmBefore is how far before the resume position a warm-up starts,
	// since a player resumes at the keyframe before it.
	warmBefore = 15.0
	// warmTimeout bounds one file's warm-up, so a torrent without peers
	// does not hold up the others; warmRetry is how long it is then left.
	warmTimeout = 5 * time.Minute
	warmRetry   = 15 * time.Minute
	// warmPause is the rest between rounds. Players report progress every
	// few seconds, and each report asks for a round.
	warmPause = 20 * time.Second
	// warmShows is how many titles being watched have their next episodes
	// warmed; warmRecent is how long ago a title may have been watched last.
	warmShows  = 3
	warmRecent = 30 * 24 * time.Hour
	// finished is the share of a video past which it counts as watched.
	finished = 0.95
)

// warmTarget is a file to warm from at seconds into it.
type warmTarget struct {
	item store.Item
	at   float64
}

// resumeAt is where playing an item would start: where it was left, or 0
// when it was not started or is finished.
func resumeAt(it store.Item) float64 {
	p := it.Progress
	if p == nil || p.Duration <= 0 || p.Position/p.Duration > finished {
		return 0
	}
	return p.Position
}

func watched(it store.Item) bool {
	p := it.Progress
	return p != nil && p.Duration > 0 && p.Position/p.Duration > finished
}

// warmTargets lists what to warm, most urgent first, n being the Preload
// setting: for each of the titles watched most recently, the item last
// watched (unless finished) and the n episodes after it; then the n newest
// titles nobody has started, each from its first file.
func warmTargets(items []store.Item, n int, now int64) []warmTarget {
	if n <= 0 {
		return nil
	}
	byID := map[int64]store.Item{}
	// group is what an item is watched as: its title, or itself when it has none.
	group := func(it store.Item) int64 {
		if it.TitleID != 0 {
			return it.TitleID
		}
		return -it.ID
	}
	started := map[int64]bool{}
	var recent []store.Item
	for _, it := range items {
		byID[it.ID] = it
		if it.Progress != nil {
			started[group(it)] = true
			recent = append(recent, it)
		}
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].Progress.UpdatedAt > recent[j].Progress.UpdatedAt })

	var out []warmTarget
	seen := map[int64]bool{}
	add := func(it store.Item) {
		if !seen[it.ID] {
			seen[it.ID] = true
			out = append(out, warmTarget{it, resumeAt(it)})
		}
	}

	next := nextEpisodes(items)
	shows := map[int64]bool{}
	for _, it := range recent {
		if len(shows) == warmShows || it.Progress.UpdatedAt < now-int64(warmRecent.Seconds()) {
			break
		}
		if shows[group(it)] {
			continue // an episode watched before the title's latest
		}
		shows[group(it)] = true
		if !watched(it) {
			add(it)
		}
		for id, k := next[it.ID], 0; id != 0 && k < n; id, k = next[id], k+1 {
			add(byID[id])
		}
	}

	// The first file of each title nobody has started, newest titles first.
	first := map[int64]store.Item{}
	for _, it := range items {
		g := group(it)
		if started[g] {
			continue
		}
		if cur, ok := first[g]; !ok || before(it, cur) {
			first[g] = it
		}
	}
	added := map[int64]int64{}
	for _, it := range items {
		added[group(it)] = max(added[group(it)], it.AddedAt)
	}
	fresh := make([]store.Item, 0, len(first))
	for _, it := range first {
		fresh = append(fresh, it)
	}
	sort.Slice(fresh, func(i, j int) bool {
		ai, aj := added[group(fresh[i])], added[group(fresh[j])]
		if ai != aj {
			return ai > aj
		}
		return fresh[i].ID < fresh[j].ID
	})
	for _, it := range fresh[:min(n, len(fresh))] {
		add(it)
	}
	return out
}

// before reports whether a comes before b in a title: by season and
// episode, files without them (a film's) by age.
func before(a, b store.Item) bool {
	num := func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	}
	if sa, sb := num(a.Season), num(b.Season); sa != sb {
		return sa < sb
	}
	if ea, eb := num(a.Episode), num(b.Episode); ea != eb {
		return ea < eb
	}
	return a.ID < b.ID
}

// titleTarget is what Play on a title's page would start: the item watched
// last, from where it was left; once that is finished, the episode after
// it; for a title nobody started, its first file.
func titleTarget(items []store.Item, titleID int64) (warmTarget, bool) {
	var last, first *store.Item
	for i := range items {
		it := &items[i]
		if it.TitleID != titleID {
			continue
		}
		if first == nil || before(*it, *first) {
			first = it
		}
		if it.Progress != nil && (last == nil || it.Progress.UpdatedAt > last.Progress.UpdatedAt) {
			last = it
		}
	}
	switch {
	case first == nil:
		return warmTarget{}, false
	case last == nil:
		return warmTarget{*first, 0}, true
	case watched(*last):
		if id := nextEpisodes(items)[last.ID]; id != 0 {
			for _, it := range items {
				if it.ID == id {
					return warmTarget{it, resumeAt(it)}, true
				}
			}
		}
	}
	return warmTarget{*last, resumeAt(*last)}, true
}

// warmRange is the part of a file of size bytes and duration seconds to
// download so that it plays from at seconds without waiting.
func warmRange(size int64, duration, at float64) (start, end int64) {
	if size <= 0 {
		return 0, 0
	}
	if duration <= 0 {
		return 0, min(size, warmUnprobed)
	}
	rate := float64(size) / duration // bytes per second
	start = min(size, int64(max(0, at-warmBefore)*rate))
	n := int64(min(warmMax, max(warmMin, warmLength.Seconds()*rate)))
	return start, min(size, start+n)
}

// wakeWarm asks for a round of warming, after the rest between rounds. It
// never blocks: a round already asked for covers this one.
func (l *Library) wakeWarm() {
	select {
	case l.warmWake <- struct{}{}:
	default:
	}
}

// warmNow asks for a round at once: something new may be played next.
func (l *Library) warmNow() {
	l.wakeWarm()
	select {
	case l.warmSoon <- struct{}{}:
	default:
	}
}

// warmTitle puts a title ahead of everything else to warm, now: its page
// is open, so its Play button is the likeliest thing to be pressed next.
func (l *Library) warmTitle(id int64) {
	l.mu.Lock()
	changed := l.warmFirst != id
	l.warmFirst = id
	stop := l.warmStop
	l.mu.Unlock()
	if !changed {
		return // the page polls; its title is already at the front
	}
	if stop != nil {
		stop() // whatever is being warmed can wait; it is picked up again
	}
	l.warmNow()
}

// warmLoop runs a round of warming whenever one is asked for, with a rest
// in between that a new torrent or an opened title page cuts short.
func (l *Library) warmLoop() {
	defer l.wg.Done()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-l.warmWake:
		}
		l.warmRound()
		rest := time.NewTimer(warmPause)
		select {
		case <-l.ctx.Done():
			rest.Stop()
			return
		case <-l.warmSoon:
			rest.Stop()
		case <-rest.C:
		}
	}
}

// warmRound warms each target in turn, deleting the oldest downloads when
// the cache is full (see makeRoom). It stops when another round is asked
// for, since that one starts from a fresh list, when a title page is opened
// in the middle of a warm-up, and when the cache has no room to give.
func (l *Library) warmRound() {
	n := settings.Get(l.settings, settings.Preload)
	if n <= 0 {
		return
	}
	items, err := l.store.Items()
	if err != nil {
		l.log.Warn("warming: read items", "error", err)
		return
	}
	l.mu.Lock()
	title := l.warmFirst
	l.mu.Unlock()
	targets := warmTargets(items, n, now())
	if t, ok := titleTarget(items, title); ok && title != 0 {
		targets = append([]warmTarget{t}, targets...)
	}
	keep := map[string]bool{}
	for _, t := range targets {
		keep[t.item.InfoHash] = true
	}
	l.mu.Lock()
	l.warmKeep = keep
	l.mu.Unlock()
	for i, t := range targets {
		if l.ctx.Err() != nil || (i > 0 && len(l.warmWake) > 0) {
			return
		}
		l.mu.Lock()
		failed, ok := l.warmFailed[t.item.ID]
		l.mu.Unlock()
		if ok && timeNow().Sub(failed) < warmRetry {
			continue
		}
		ctx, cancel := context.WithTimeout(l.ctx, warmTimeout)
		l.mu.Lock()
		l.warmStop = cancel
		l.mu.Unlock()
		err := l.warm(ctx, t)
		interrupted := ctx.Err() == context.Canceled
		cancel()
		if interrupted || errors.Is(err, errNoRoom) {
			// Shutting down, a title page was opened (see warmTitle), or the
			// cache is full of what must stay: the next target would not fit either.
			return
		}
		if err != nil {
			l.log.Debug("could not get a video ready ahead of time", "item", t.item.ID, "error", err)
			l.mu.Lock()
			l.warmFailed[t.item.ID] = timeNow()
			l.mu.Unlock()
		}
	}
}

// warm makes one file ready to play from t.at: both of its ends, its media
// info, then the minutes after t.at.
func (l *Library) warm(ctx context.Context, t warmTarget) error {
	it := t.item
	edge := min(it.Size, warmEdge)
	if err := l.fetch(ctx, it, 0, edge); err != nil {
		return err
	}
	if err := l.fetch(ctx, it, it.Size-edge, it.Size); err != nil {
		return err
	}
	var duration float64
	if l.tools.Available() {
		// A file that cannot be probed still gets its start downloaded.
		if m, err := l.probe(ctx, it); err == nil {
			if info, err := media.Parse(m.Probe, it.Path); err == nil {
				duration = info.Duration
			}
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	start, end := warmRange(it.Size, duration, t.at)
	if l.has(it, start, end) {
		return nil
	}
	if !l.makeRoom(end - start) {
		return errNoRoom
	}
	return l.fetch(ctx, it, start, end)
}

// errNoRoom says a warm-up does not fit in the cache, even after everything
// that may be deleted for it has been.
var errNoRoom = errors.New("the cache has no room")

// has reports whether bytes start to end of an item's file are on disk.
func (l *Library) has(it store.Item, start, end int64) bool {
	_, have, err := l.engine.FileRanges(it.InfoHash, it.FileIndex)
	return err == nil && covered(have, start, end)
}

// fetch downloads bytes start to end of an item's file, unless they are on
// disk already. It reads them as a player would, without a buffer past end.
func (l *Library) fetch(ctx context.Context, it store.Item, start, end int64) error {
	if start >= end || l.has(it, start, end) {
		return nil
	}
	s, err := l.open(ctx, it.InfoHash, it.FileIndex, 0)
	if err != nil {
		return err
	}
	defer s.Close()
	if _, err := s.Seek(start, io.SeekStart); err != nil {
		return err
	}
	_, err = io.CopyN(io.Discard, s, end-start)
	return err
}
