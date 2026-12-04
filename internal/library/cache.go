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
// or recent playback are left alone. Evicted items stay in the library and
// download again when played. It returns the info hashes it evicted.
func (l *Library) evict() []string {
	l.evictMu.Lock()
	defer l.evictMu.Unlock()

	limit := l.cacheLimit()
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
	}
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
		candidates = append(candidates, candidate{infoHash, s.Completed, watched})
	}
	sort.Slice(candidates, func(i, j int) bool {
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
