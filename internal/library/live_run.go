package library

import (
	"context"
	"time"

	"github.com/piotutic/phinema/internal/media"
)

// liveRun is one extraction run of an item.
type liveRun struct {
	id   string // never reused, so a cursor cannot mix two runs' files
	x    *media.Extraction
	outs map[int]string // stream index to the file being written
	ctx  context.Context
	stop context.CancelFunc
	done chan struct{} // closed once the run has ended and been cleaned up

	// Guarded by Library.mu.
	seen     time.Time          // the last ask
	players  map[string]liveAsk // each player's last ask
	sizes    map[int]int64      // each file's size at the last look (see media.ReadCues)
	complete bool               // its files have become the item's subtitle files
	// readEnd and readErr are what its input saw (see pacedRun): a read
	// that reached the end of the file, and a read that failed.
	readEnd, readErr bool
}

// liveAsk is a player's last ask of a run.
type liveAsk struct {
	at   float64
	seen time.Time
}

// present forgets the players that have not asked for the run lately, a
// third of liveIdle (players that left, or reloaded under a new name), and
// returns the others; l.mu is held.
func (r *liveRun) present(now time.Time) map[string]liveAsk {
	for p, a := range r.players {
		if now.Sub(a.seen) > liveIdle/3 {
			delete(r.players, p)
		}
	}
	return r.players
}

// ahead says whether the run has read more than liveWindow past the
// furthest position its present players asked from; l.mu is held.
func (r *liveRun) ahead() bool {
	furthest := r.x.From
	for _, a := range r.present(time.Now()) {
		furthest = max(furthest, a.at)
	}
	return r.x.Reached() > furthest+liveWindow
}

// covers says whether the run answers a player at position at; l.mu is
// held.
func (r *liveRun) covers(at float64) bool {
	if r.ctx.Err() != nil || at < r.x.From {
		return false
	}
	select {
	case <-r.x.Done():
		if r.x.Err() != nil || r.readWhole() {
			// It failed, which is reported rather than tried again at
			// once, or it read on to the end of the file.
			return true
		}
		// Its input ended early (ffmpeg takes that for the end): it has
		// nothing past where it read, and a new run starts there.
		return at <= r.x.Reached()
	default:
		return at <= r.x.Reached()+liveAhead
	}
}

// readWhole says whether the run's input reached the end of the file
// without a failed read; l.mu is held.
func (r *liveRun) readWhole() bool {
	return r.readEnd && !r.readErr
}

// sharedWith says whether a player other than player asked for the run in
// the last liveShared; l.mu is held.
func (r *liveRun) sharedWith(player string, now time.Time) bool {
	for p, a := range r.present(now) {
		if p != player && now.Sub(a.seen) < liveShared {
			return true
		}
	}
	return false
}

// failed reports a run whose ffmpeg ended with an error without being
// stopped. A run whose ffmpeg ended cleanly has not failed, even if its
// input ended early; it is only not kept (see watchLive).
func (r *liveRun) failed() bool {
	select {
	case <-r.x.Done():
		return r.ctx.Err() == nil && r.x.Err() != nil
	default:
		return false
	}
}
