package library

import (
	"context"
	"io"
	"time"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/media"
)

// How much of a file is kept downloaded in front of whoever reads it: this
// much playing time where the file's length is known, within the byte
// bounds, so a low bit rate still gets a useful buffer and a high one does
// not fill the cache. A dip in download speed shorter than the buffer is
// never seen by the viewer.
const (
	bufferAhead  = 5 * time.Minute
	minAhead     = 64 << 20
	maxAhead     = 1 << 30
	defaultAhead = 128 << 20 // before the file has been probed
)

// aheadBytes is the buffer for a file of size bytes that plays for
// duration seconds; either may be unknown (0).
func aheadBytes(size int64, duration float64) int64 {
	if size <= 0 || duration <= 0 {
		return defaultAhead
	}
	return int64(min(maxAhead, max(minAhead, float64(size)/duration*bufferAhead.Seconds())))
}

type fileKey struct {
	infoHash string
	index    int
}

// ahead returns the buffer for one file of a torrent. It is worked out
// from the stored probe, and remembered once there is one: every range
// request of a player comes through here.
func (l *Library) ahead(infoHash string, index int) int64 {
	key := fileKey{infoHash, index}
	l.mu.Lock()
	n, ok := l.aheads[key]
	l.mu.Unlock()
	if ok {
		return n
	}
	items, err := l.store.Items()
	if err != nil {
		return defaultAhead
	}
	for _, it := range items {
		if it.InfoHash != infoHash || it.FileIndex != index {
			continue
		}
		m, err := l.store.Media(it.ID)
		if err != nil {
			break
		}
		info, err := media.Parse(m.Probe, it.Path)
		if err != nil {
			break
		}
		n = aheadBytes(it.Size, info.Duration)
		l.mu.Lock()
		l.aheads[key] = n
		l.mu.Unlock()
		return n
	}
	return defaultAhead
}

// Stream is a seekable reader over one file of a torrent. Close it when
// done.
type Stream struct {
	io.ReadSeekCloser
	// Name is the file's path in the torrent.
	Name string
	Size int64
}

// Open returns a stream over one file. Its reads wait for the pieces under
// the read position, and end when ctx is done; the torrent is loaded into
// the engine first if it was evicted or has not been used since startup.
//
// With cached, the stream reads only what is downloaded already and never
// asks peers: a read that reaches the rest fails. It does not load an
// unloaded torrent, and ctx is not used.
func (l *Library) Open(ctx context.Context, infoHash string, index int, cached bool) (*Stream, error) {
	var s *engine.Stream
	var err error
	if cached {
		s, err = l.engine.OpenCached(infoHash, index)
	} else {
		s, err = l.open(ctx, infoHash, index, l.ahead(infoHash, index))
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &Stream{ReadSeekCloser: s, Name: s.Name, Size: s.Size}, nil
}

// open opens a file for Open, loading its torrent into the engine first
// when need be. ahead is the buffer kept in front of the reader.
func (l *Library) open(ctx context.Context, infoHash string, index int, ahead int64) (*engine.Stream, error) {
	if !l.engine.Loaded(infoHash) {
		t, err := l.store.Torrent(infoHash)
		if err != nil {
			return nil, err
		}
		if t.MetaInfo == nil {
			return nil, engine.ErrNotReady
		}
		if _, err := l.engine.AddTorrentFile(t.MetaInfo); err != nil {
			return nil, err
		}
	}
	return l.engine.Open(ctx, infoHash, index, ahead)
}
