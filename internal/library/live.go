package library

// Embedded text subtitles are extracted while they are watched.
//
// A player showing an embedded text track asks for it every few seconds,
// saying where it is playing (Subtitle with a Cursor). The first ask starts
// a run: one ffmpeg process (media.Extraction) that reads the item's file
// through the loopback stream, from a little before that position, and
// writes every embedded text track of the item to its own growing file.
// Each ask gets the cues written since the one before, so a player has the
// cues where it plays soon after that part of the file is downloaded, and
// more as the run reads on.
//
// One run per item serves every track and every player of it. A new run
// replaces it when a player asks from a position it does not cover: before
// where it started, or well past where it has read (a seek far ahead). The
// new run starts with an input seek, which in Matroska and MP4 files goes
// through the file's index, so cues for the new position come without
// reading what lies between. A run nobody has asked about for liveIdle is
// stopped, which kills ffmpeg, and its files are deleted.
//
// A run from the start that reads to the end has extracted everything: its
// files become the item's subtitle files, and from then on the tracks are
// served whole, like subtitle files in the torrent, and kept when the
// torrent's data is evicted.
//
// A run reads through the stream as the player does, so it shares the
// pieces the player fetches, and the torrent's bandwidth. It is not paced:
// while a player keeps asking, it reads on as fast as the torrent allows,
// and its open stream protects the torrent from eviction.

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/store"
)

// liveIdle is how long a run goes on after the last ask; players ask every
// few seconds while they show its tracks. A variable for tests.
var liveIdle = 30 * time.Second

const (
	// liveBefore is how many seconds before the asked position a run
	// starts, for the cue showing there.
	liveBefore = 10.0
	// liveAhead is how far past where a run has read a player may be before
	// a new run starts there. Closer than this, the run catches up sooner
	// than a new one would be under way.
	liveAhead = 90.0
)

// liveRun is an item's extraction run.
type liveRun struct {
	id   string // never reused, so a cursor cannot mix two runs' files
	x    *media.Extraction
	outs map[int]string // stream index to the file being written
	ctx  context.Context
	stop context.CancelFunc
	done chan struct{} // closed once the run has ended and been cleaned up

	// Guarded by Library.mu.
	seen     time.Time // the last ask
	complete bool      // its files have become the item's subtitle files
}

// covers says whether the run answers a player at position at.
func (r *liveRun) covers(at float64) bool {
	if r.ctx.Err() != nil || at < r.x.From {
		return false
	}
	select {
	case <-r.x.Done():
		// It read to the end, or it failed, which is reported rather
		// than tried again at once.
		return true
	default:
		return at <= r.x.Reached()+liveAhead
	}
}

// failed reports a run that ended with an error of its own.
func (r *liveRun) failed() bool {
	select {
	case <-r.x.Done():
		return r.x.Err() != nil && r.ctx.Err() == nil
	default:
		return false
	}
}

// liveCues answers an ask for an embedded text track that has not been
// extracted whole, starting or replacing the item's run as needed.
func (l *Library) liveCues(it store.Item, info media.Info, stream int, c Cursor) (SubtitleText, error) {
	at := max(c.At, 0)
	if info.Duration > 0 {
		at = min(at, info.Duration)
	}
	url, err := l.streamURL(it, false)
	if err != nil {
		return SubtitleText{}, err
	}
	if err := os.MkdirAll(l.itemDir(it.ID), 0o755); err != nil {
		return SubtitleText{}, err
	}

	l.mu.Lock()
	r := l.live[it.ID]
	if r == nil || !r.covers(at) {
		if r != nil {
			r.stop()
		}
		if r, err = l.startLive(it, info, url, max(at-liveBefore, 0)); err != nil {
			l.mu.Unlock()
			return SubtitleText{}, err
		}
	}
	r.seen = time.Now()
	complete := r.complete
	l.mu.Unlock()

	if complete {
		return SubtitleText{File: l.subtitleFile(it.ID, "e"+strconv.Itoa(stream))}, nil
	}
	if r.failed() {
		return SubtitleText{}, fmt.Errorf("%w: the subtitles could not be extracted", ErrUnavailable)
	}
	finished := false
	select {
	case <-r.x.Done():
		finished = r.x.Err() == nil
	default:
	}
	from := c.From
	if c.Run != r.id {
		from = 0
	}
	// A run from the start that has just finished may have moved its
	// files already; the next ask gets the whole track.
	cues, next, err := media.ReadCues(r.outs[stream], from, finished)
	if err != nil {
		return SubtitleText{}, err
	}
	return SubtitleText{Cues: cues, Run: r.id, Next: next, Reached: r.x.Reached()}, nil
}

// startLive starts a run of an item's extraction from the given second;
// l.mu is held.
func (l *Library) startLive(it store.Item, info media.Info, url string, from float64) (*liveRun, error) {
	tracks := textTracks(info)
	id := strconv.FormatInt(time.Now().UnixNano(), 36)
	outs := map[int]string{}
	for _, s := range tracks {
		outs[s.Index] = l.subtitleFile(it.ID, "e"+strconv.Itoa(s.Index)) + "." + id + ".part"
	}
	clock := tracks[0].Index
	if info.Video != nil {
		clock = info.Video.Index
	}
	ctx, cancel := context.WithCancel(l.ctx)
	x, err := l.tools.Extract(ctx, url, from, clock, outs)
	if err != nil {
		cancel()
		if err == media.ErrUnavailable {
			return nil, fmt.Errorf("%w: subtitles need ffmpeg, which is not installed", ErrUnavailable)
		}
		return nil, err
	}
	r := &liveRun{id: id, x: x, outs: outs, ctx: ctx, stop: cancel, done: make(chan struct{})}
	l.live[it.ID] = r
	l.wg.Add(1)
	go l.watchLive(it.ID, r)
	return r, nil
}

// watchLive follows a run: it stops it when nobody has asked for it for a
// while, keeps its files when it has extracted everything, and deletes
// them otherwise.
func (l *Library) watchLive(item int64, r *liveRun) {
	defer l.wg.Done()
	defer close(r.done)
	tick := time.NewTicker(liveIdle / 3)
	defer tick.Stop()
	exited := r.x.Done()
	for {
		select {
		case <-exited:
			exited = nil
			switch err := r.x.Err(); {
			case err == nil && r.x.From == 0:
				l.keepLive(item, r)
				r.stop()
			case err != nil && r.ctx.Err() == nil:
				l.log.Warn("subtitle extraction failed", "item", item, "error", err)
			}
		case <-tick.C:
			l.mu.Lock()
			idle := time.Since(r.seen) > liveIdle
			l.mu.Unlock()
			if idle {
				r.stop()
			}
		case <-r.ctx.Done():
			<-r.x.Done()
			l.mu.Lock()
			if l.live[item] == r {
				delete(l.live, item)
			}
			l.mu.Unlock()
			for _, f := range r.outs {
				os.Remove(f) // already gone when they were kept
			}
			return
		}
	}
}

// keepLive makes the files of a run that extracted everything the item's
// subtitle files.
func (l *Library) keepLive(item int64, r *liveRun) {
	for stream, f := range r.outs {
		if err := os.Rename(f, l.subtitleFile(item, "e"+strconv.Itoa(stream))); err != nil {
			l.log.Warn("could not keep extracted subtitles", "item", item, "error", err)
			return
		}
	}
	l.mu.Lock()
	r.complete = true
	l.mu.Unlock()
	if err := l.store.SetSubtitlesExtracted(item, now()); err != nil {
		l.log.Warn("could not record extracted subtitles", "item", item, "error", mapErr(err))
	}
	l.dropIfDeleted(item)
	l.log.Info("subtitles extracted", "item", item, "tracks", len(r.outs))
}

// extractionState reports the extraction of an item's embedded text
// subtitles; m is its stored media row and duration its length in seconds.
func (l *Library) extractionState(it store.Item, m store.Media, duration float64) *Extraction {
	if m.SubtitlesAt != 0 {
		return &Extraction{State: ExtractReady, Progress: 1}
	}
	l.mu.Lock()
	r := l.live[it.ID]
	l.mu.Unlock()
	switch {
	case r == nil:
		return &Extraction{State: ExtractNone}
	case r.failed():
		return &Extraction{State: ExtractFailed, Error: "the subtitles could not be extracted"}
	}
	state := &Extraction{State: ExtractRunning}
	if duration > 0 {
		state.Progress = round4(min(r.x.Reached()/duration, 1))
	}
	return state
}
