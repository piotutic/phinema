package library

import (
	"sort"

	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
)

// cacheLimit returns the cache size limit in bytes.
func (l *Library) cacheLimit() int64 {
	return int64(settings.Get(l.settings, settings.CacheLimitGB) * float64(bytesPerGB))
}

// bytesPerGB is the unit of the cache limit setting; tests shrink it.
var bytesPerGB int64 = 1 << 30

// evict brings the cache back under its limit by deleting the data of the
// least recently watched torrents. Torrents with a kept item, an open stream
// or recent playback are left alone, and what is being kept ready to play
// goes last. Evicted items stay in the library and download again when
// played. It returns the info hashes it evicted.
func (l *Library) evict() []string {
	return l.evictFor(0)
}

// makeRoom deletes the least recently watched torrents until need more
// bytes fit under the cache limit, and reports whether they do. The cache
// is there to be used: an old download gives way to what is likely to be
// played next, unless one of its items is kept. What is being kept ready
// is not deleted for it, or two warm-ups would take turns deleting each
// other.
func (l *Library) makeRoom(need int64) bool {
	l.evictFor(need)
	var used int64
	for _, s := range l.engine.Stats() {
		used += s.Completed
	}
	return used+need <= l.cacheLimit()
}

// evictFor is evict with room for need more bytes left under the limit.
// With need, the torrents being kept ready are not candidates.
func (l *Library) evictFor(need int64) []string {
	l.evictMu.Lock()
	defer l.evictMu.Unlock()

	limit := l.cacheLimit() - need
	stats := l.engine.Stats()
	var used int64
	for _, s := range stats {
		used += s.Completed
	}
	if used <= limit {
		return nil
	}

	items, err := l.store.Items()
	if err != nil {
		l.log.Error("eviction: read items", "error", err)
		return nil
	}
	torrents, err := l.store.Torrents()
	if err != nil {
		l.log.Error("eviction: read torrents", "error", err)
		return nil
	}

	type candidate struct {
		infoHash    string
		size        int64
		lastWatched int64
		warm        bool
	}
	l.mu.Lock()
	warm := l.warmKeep
	l.mu.Unlock()
	pinned := map[string]bool{}
	lastWatched := map[string]int64{}
	for _, t := range torrents {
		lastWatched[t.InfoHash] = t.AddedAt
	}
	for _, it := range items {
		if it.Pinned {
			pinned[it.InfoHash] = true
		}
		if it.Progress != nil && it.Progress.UpdatedAt > lastWatched[it.InfoHash] {
			lastWatched[it.InfoHash] = it.Progress.UpdatedAt
		}
	}

	cutoff := timeNow().Add(-recentlyWatched).Unix()
	var candidates []candidate
	for infoHash, s := range stats {
		watched, known := lastWatched[infoHash]
		if !known || s.Completed == 0 || pinned[infoHash] || l.engine.Streaming(infoHash) {
			continue
		}
		if watched > cutoff && hasProgress(items, infoHash) {
			continue
		}
		if need > 0 && warm[infoHash] {
			continue
		}
		candidates = append(candidates, candidate{infoHash, s.Completed, watched, warm[infoHash]})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].warm != candidates[j].warm {
			return candidates[j].warm
		}
		if candidates[i].lastWatched != candidates[j].lastWatched {
			return candidates[i].lastWatched < candidates[j].lastWatched
		}
		return candidates[i].infoHash < candidates[j].infoHash
	})

	var evicted []string
	for _, c := range candidates {
		if used <= limit {
			break
		}
		if err := l.engine.Purge(c.infoHash); err != nil {
			l.log.Error("eviction failed", "infoHash", c.infoHash, "error", err)
			continue
		}
		used -= c.size
		evicted = append(evicted, c.infoHash)
		for _, it := range items {
			if it.InfoHash == c.infoHash {
				l.removePreviews(it.ID)
			}
		}
		l.log.Info("evicted from cache", "infoHash", c.infoHash, "bytes", c.size)
	}
	return evicted
}

func hasProgress(items []store.Item, infoHash string) bool {
	for _, it := range items {
		if it.InfoHash == infoHash && it.Progress != nil {
			return true
		}
	}
	return false
}
