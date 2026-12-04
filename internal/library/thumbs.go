package library

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/piotutic/phinema/internal/store"
)

// ThumbPath returns the thumbnail file for an item, if one has been made.
func (l *Library) ThumbPath(id int64) (string, error) {
	it, err := l.store.Item(id)
	if err != nil {
		return "", mapErr(err)
	}
	if it.ThumbAt == 0 {
		return "", ErrNotFound
	}
	return l.thumbFile(id), nil
}

func (l *Library) thumbFile(id int64) string {
	return filepath.Join(l.thumbDir, strconv.FormatInt(id, 10)+".jpg")
}

func (l *Library) removeThumb(id int64) {
	_ = os.Remove(l.thumbFile(id))
}

// makeThumb grabs one frame at the given position in the background. The
// viewer has just watched that part, so its data is already in the cache.
func (l *Library) makeThumb(it store.Item, position float64) {
	l.mu.Lock()
	base := l.loopback
	busy := l.thumbing[it.ID]
	ok := l.tools.ThumbnailsAvailable()
	if ok && base != "" && !busy {
		l.thumbing[it.ID] = true
	}
	l.mu.Unlock()
	if !ok || base == "" || busy {
		return
	}

	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		defer func() {
			l.mu.Lock()
			delete(l.thumbing, it.ID)
			l.mu.Unlock()
		}()
		src := fmt.Sprintf("%s/stream/%s/%d", base, it.InfoHash, it.FileIndex)
		if err := l.tools.Thumbnail(l.ctx, src, position, l.thumbFile(it.ID)); err != nil {
			l.log.Warn("thumbnail failed", "item", it.ID, "error", err)
			return
		}
		if err := l.store.SetThumb(it.ID, now()); err != nil {
			l.log.Warn("thumbnail not recorded", "item", it.ID, "error", err)
		}
	}()
}
