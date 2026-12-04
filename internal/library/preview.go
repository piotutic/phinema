package library

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/piotutic/phinema/internal/media"
)

const (
	// PreviewInterval is the spacing of preview frames in seconds: a request
	// for any time gets the frame at the start of its interval.
	PreviewInterval = 10
	// previewWidth is the width of preview frames in pixels.
	previewWidth = 320
)

// ErrBusy is returned when too many preview frames are being made at once.
var ErrBusy = errors.New("busy")

type previewKey struct {
	item   int64
	bucket int
}

// Preview returns a small JPEG frame from near second t of an item, for the
// seek bar. It never causes a download: when the data around t is not in
// the cache, or the item has not been probed, it returns ErrNotFound at
// once. Frames are kept until the item's data is evicted or the item is
// deleted.
func (l *Library) Preview(ctx context.Context, id int64, t float64) (string, error) {
	if !l.tools.Available() {
		return "", fmt.Errorf("%w: previews need ffmpeg and ffprobe, which are not installed", ErrUnavailable)
	}
	it, err := l.store.Item(id)
	if err != nil {
		return "", mapErr(err)
	}
	m, err := l.store.Media(id)
	if err != nil {
		return "", mapErr(err)
	}
	info, err := media.Parse(m.Probe, it.Path)
	if err != nil || info.Duration <= 0 || math.IsNaN(t) {
		return "", ErrNotFound
	}
	t = max(0, min(t, info.Duration-1))
	bucket := int(t) / PreviewInterval * PreviewInterval
	file := filepath.Join(l.previewDir(id), strconv.Itoa(bucket)+".jpg")
	if _, err := os.Stat(file); err == nil {
		return file, nil
	}

	size, ranges, err := l.engine.FileRanges(it.InfoHash, it.FileIndex)
	if err != nil {
		return "", ErrNotFound // not loaded, so nothing is cached
	}
	// Where second t is in the file, assuming a constant bit rate. Real files
	// vary their bit rate with the picture and keep headers and an index at
	// one end or both, so the guess can be off by a few percent of the file,
	// more for files whose bit rate swings widely. It only decides whether to
	// try: ffmpeg reads through a stream that serves downloaded data only,
	// so a wrong guess costs a failed ffmpeg run, never a download.
	perSecond := float64(size) / info.Duration
	pos := int64(float64(bucket) * perSecond)
	margin := max(int64(4*perSecond), 512<<10)
	if !covered(ranges, max(0, pos-margin), min(size, pos+margin)) {
		return "", ErrNotFound
	}
	key := previewKey{id, bucket}
	have := rangeBytes(ranges)
	l.mu.Lock()
	failedAt, failed := l.noPreview[key]
	l.mu.Unlock()
	if failed && failedAt == have {
		return "", ErrNotFound // failed before, and nothing new has arrived
	}

	url, err := l.streamURL(it, true)
	if err != nil {
		return "", mapErr(err)
	}
	err = l.previews.do(ctx, &l.wg, file, func() error {
		if err := os.MkdirAll(l.previewDir(id), 0o755); err != nil {
			return err
		}
		err := l.tools.Frame(l.ctx, url, float64(bucket), previewWidth, file)
		if err == nil {
			l.dropIfDeleted(id)
		}
		return err
	})
	switch {
	case err == nil:
		return file, nil
	case errors.Is(err, media.ErrBusy):
		return "", fmt.Errorf("%w: too many preview requests at once", ErrBusy)
	case ctx.Err() != nil:
		return "", ctx.Err() // the caller gave up; the frame may still be made
	}
	l.mu.Lock()
	l.noPreview[key] = have
	l.mu.Unlock()
	return "", ErrNotFound
}

func (l *Library) previewDir(id int64) string {
	return filepath.Join(l.itemDir(id), "previews")
}

// removePreviews deletes an item's preview frames, after its data was
// evicted.
func (l *Library) removePreviews(id int64) {
	os.RemoveAll(l.previewDir(id))
	l.mu.Lock()
	for k := range l.noPreview {
		if k.item == id {
			delete(l.noPreview, k)
		}
	}
	l.mu.Unlock()
}
