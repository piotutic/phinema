package library

import (
	"context"
	"io"
	"time"
)

// PaceSubtitles wraps the stream a run reads (the run named by the
// stream URL's subtitles= parameter) so that its reads wait while the run
// is too far ahead of its players, and so that the run learns whether its
// input reached the end of the file. ctx is the reading request's, size the
// file's.
func (l *Library) PaceSubtitles(ctx context.Context, run string, r io.ReadSeeker, size int64) (io.ReadSeeker, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, runs := range l.live {
		for _, lr := range runs {
			if lr.id == run {
				return &pacedRun{ReadSeeker: r, l: l, r: lr, ctx: ctx, size: size}, nil
			}
		}
	}
	return nil, ErrNotFound
}

// livePace is how often a held read looks again.
const livePace = 250 * time.Millisecond

// pacedRun is a run's input: reads wait while the run is ahead. It also
// notes on the run a read that reaches the end of the file, and a read that
// fails while the request is still wanted (ffmpeg drops requests when it
// seeks; reads then fail for that reason alone).
type pacedRun struct {
	io.ReadSeeker
	l    *Library
	r    *liveRun
	ctx  context.Context
	size int64
	pos  int64
}

func (p *pacedRun) Seek(off int64, whence int) (int64, error) {
	pos, err := p.ReadSeeker.Seek(off, whence)
	if err == nil {
		p.pos = pos
	}
	return pos, err
}

func (p *pacedRun) Read(b []byte) (int, error) {
	for {
		p.l.mu.Lock()
		ahead := p.r.ahead()
		p.l.mu.Unlock()
		if !ahead {
			break
		}
		t := time.NewTimer(livePace)
		select {
		case <-p.ctx.Done():
			t.Stop()
			return 0, p.ctx.Err()
		case <-p.r.ctx.Done():
			t.Stop()
			return 0, p.r.ctx.Err()
		case <-t.C:
		}
	}
	n, err := p.ReadSeeker.Read(b)
	p.pos += int64(n)
	failed := err != nil && err != io.EOF && p.ctx.Err() == nil && p.r.ctx.Err() == nil
	end := p.pos >= p.size && (err == nil || err == io.EOF)
	if failed || end {
		p.l.mu.Lock()
		p.r.readErr = p.r.readErr || failed
		p.r.readEnd = p.r.readEnd || end
		p.l.mu.Unlock()
	}
	return n, err
}
