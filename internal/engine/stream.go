package engine

import (
	"context"
	"errors"
	"io"
	"path"
	"sync"

	"github.com/anacrolix/torrent"
)

// Stream is a seekable reader over one file of a torrent. Reads block until
// the pieces under the read position have been downloaded.
type Stream struct {
	io.ReadSeeker
	Name string
	Size int64

	close func() error
}

// Close releases the reader.
func (s *Stream) Close() error {
	return s.close()
}

// firstAhead is the window a reader starts with. Right after opening or
// seeking, the pieces under the read position are all that matter, and a
// large window would spread the peers over pieces playback needs much later.
const firstAhead = 8 << 20

// window is how far past the read position a reader fetches once it has
// read `read` bytes in a row: small at first, growing to ahead as reading
// goes on.
func window(read, ahead int64) int64 {
	return max(0, min(ahead, firstAhead+4*max(0, read)))
}

// Open returns a reader for one file. Only the pieces the reader touches,
// and up to ahead bytes past them, are downloaded; other files in the
// torrent are not fetched. ahead is the buffer kept in front of a reader
// that reads on steadily (see window); 0 fetches only what is read. Reads
// are cancelled when ctx is done.
func (e *Engine) Open(ctx context.Context, infoHash string, index int, ahead int64) (*Stream, error) {
	f, err := e.file(infoHash, index)
	if err != nil {
		return nil, err
	}
	r := f.NewReader()
	r.SetContext(ctx)
	r.SetResponsive()
	r.SetReadaheadFunc(func(c torrent.ReadaheadContext) int64 {
		return window(c.CurrentPos-c.ContiguousReadStartPos, ahead)
	})
	return e.stream(infoHash, f, r, r.Close), nil
}

// errNotCached is returned by a reader from OpenCached that reaches data
// which has not been downloaded.
var errNotCached = errors.New("data not downloaded")

// OpenCached returns a reader over the part of one file that is already
// downloaded. It never asks peers for anything: a read that reaches a piece
// that is not complete fails with errNotCached.
func (e *Engine) OpenCached(infoHash string, index int) (*Stream, error) {
	f, err := e.file(infoHash, index)
	if err != nil {
		return nil, err
	}
	r := &cachedReader{
		t: f.Torrent(), offset: f.Offset(), size: f.Length(), pieceLen: f.Torrent().Info().PieceLength,
	}
	return e.stream(infoHash, f, r, func() error { return nil }), nil
}

// stream wraps a reader so that it counts as an open stream until closed,
// which protects its torrent from eviction.
func (e *Engine) stream(infoHash string, f *torrent.File, r io.ReadSeeker, closeReader func() error) *Stream {
	e.mu.Lock()
	e.readers[infoHash]++
	e.mu.Unlock()

	var once sync.Once
	return &Stream{
		ReadSeeker: r,
		Name:       path.Base(f.DisplayPath()),
		Size:       f.Length(),
		close: func() (err error) {
			once.Do(func() {
				err = closeReader()
				e.mu.Lock()
				if e.readers[infoHash]--; e.readers[infoHash] <= 0 {
					delete(e.readers, infoHash)
				}
				e.mu.Unlock()
			})
			return err
		},
	}
}

// cachedReader reads one file straight from piece storage, one complete
// piece at a time. Unlike a torrent reader it never changes piece
// priorities, so it cannot cause a download.
type cachedReader struct {
	t                      *torrent.Torrent
	offset, size, pieceLen int64 // the file's place in the torrent
	pos                    int64
}

func (r *cachedReader) Read(p []byte) (int, error) {
	if r.pos >= r.size {
		return 0, io.EOF
	}
	abs := r.offset + r.pos
	piece := int(abs / r.pieceLen)
	if !r.t.PieceState(piece).Complete {
		return 0, errNotCached
	}
	within := abs - int64(piece)*r.pieceLen
	n := min(int64(len(p)), r.pieceLen-within, r.size-r.pos)
	got, err := r.t.Piece(piece).Storage().ReadAt(p[:n], within)
	r.pos += int64(got)
	if err == io.EOF && got > 0 {
		err = nil
	}
	return got, err
}

func (r *cachedReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += r.pos
	case io.SeekEnd:
		offset += r.size
	default:
		return 0, errors.New("invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("negative position")
	}
	r.pos = offset
	return offset, nil
}
