package library

import (
	"context"
	"io"

	"github.com/piotutic/phinema/internal/engine"
)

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
		s, err = l.open(ctx, infoHash, index)
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &Stream{ReadSeekCloser: s, Name: s.Name, Size: s.Size}, nil
}

// open opens a file for Open, loading its torrent into the engine first
// when need be.
func (l *Library) open(ctx context.Context, infoHash string, index int) (*engine.Stream, error) {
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
	return l.engine.Open(ctx, infoHash, index)
}
