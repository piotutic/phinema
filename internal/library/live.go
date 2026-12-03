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
// A run serves every track and every player of an item whose position it
// covers: from where it started to a little past where it has read. A
// player that asks from outside every run gets a new run there, which
// replaces the run it was following unless another player asked for that
// one moments ago; an item has at most liveRuns runs, and the one asked for
// least recently makes way, unless every run is in use: the player then
// waits its turn, answered from the nearest run. A new run starts with an input seek, which in
// Matroska and MP4 files goes through the file's index, so cues for the new
// position come without reading what lies between. A run nobody has asked
// about for liveIdle is stopped, which kills ffmpeg, and its files are
// deleted.
//
// A run from the start that reads to the end has extracted everything: its
// files become the item's subtitle files, and from then on the tracks are
// served whole, like subtitle files in the torrent, and kept when the
// torrent's data is evicted.
//
// A run reads through the stream as the player does, so it shares the
// pieces the player fetches. It is paced to its players, as conversions are
// (see PaceSubtitles): its reads wait while it has read more than
// liveWindow past the furthest of them, so it never downloads much more
// than playback will, and a player that jumps past it gets a new run
// rather than one reading the gap. Its open stream protects the torrent
// from eviction.

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/store"
)

// liveIdle is how long a run goes on after the last ask; players ask every
// few seconds while they show its tracks. A variable for tests.
var liveIdle = 30 * time.Second

// liveWindow is how many seconds of video past the furthest of its players
// a run may read before its reads wait: enough that cues are always there
// before they are due, even after a short skip forward, and little enough
// that a paused or slow player does not have the rest of the file
// downloaded for it. A variable for tests.
var liveWindow = 180.0

const (
	// liveBefore is how many seconds before the asked position a run
	// starts, for the cue showing there.
	liveBefore = 10.0
	// liveAhead is how far past where a run has read a player may be before
	// a new run starts there: a run that has fallen this far behind is
	// reading what the player skipped.
	liveAhead = 30.0
	// liveRuns is how many runs an item may have at once, for players far
	// apart in the same video.
	liveRuns = 3
)

// liveShared is how recently a run must have been asked for to count as in
// use: it is then not replaced when another of its players moves away, nor
// stopped to make way for a new region. A variable for tests.
var liveShared = 5 * time.Second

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

// StopSubtitles stops every extraction run and refuses new ones. The server
// calls it before it closes its connections: closing a run's stream first
// would end the run as if the file had ended.
func (l *Library) StopSubtitles() {
	l.mu.Lock()
	l.liveOff = true
	var runs []*liveRun
	for _, rs := range l.live {
		runs = append(runs, rs...)
	}
	l.mu.Unlock()
	stopRuns(runs)
}

// stopRuns stops runs and waits until they are cleaned up.
func stopRuns(runs []*liveRun) {
	for _, r := range runs {
		r.stop()
	}
	for _, r := range runs {
		<-r.done
	}
}

// liveCues answers an ask for an embedded text track that has not been
// extracted whole, starting a run as needed.
func (l *Library) liveCues(it store.Item, info media.Info, stream int, c Cursor) (SubtitleText, error) {
	at := max(c.At, 0)
	if info.Duration > 0 {
		at = min(at, info.Duration)
	}
	url, err := l.streamURL(it, false)
	if err != nil {
		return SubtitleText{}, err
	}

	l.mu.Lock()
	r, borrowed, err := l.liveRunFor(it, info, url, at, c)
	if err != nil {
		l.mu.Unlock()
		return SubtitleText{}, err
	}
	if !borrowed {
		// A borrowed run is not this player's: its ask neither keeps the
		// run in use nor paces it.
		now := time.Now()
		r.seen = now
		r.players[c.Player] = liveAsk{at: at, seen: now}
	}
	complete, whole := r.complete, r.readWhole()
	l.mu.Unlock()

	if complete {
		return SubtitleText{File: l.subtitleFile(it.ID, "e"+strconv.Itoa(stream))}, nil
	}
	if r.failed() {
		return SubtitleText{}, fmt.Errorf("%w: the subtitles could not be extracted", ErrUnavailable)
	}
	finished := false
	state := LiveRunning
	select {
	case <-r.x.Done():
		// Not failed. Done only if its input read on to the end of the
		// file: one that ended early leaves the rest to a new run, which
		// the player gets by asking on from past where this one read.
		finished = true
		if whole {
			state = LiveDone
		}
	default:
		if !r.x.Started() {
			state = LiveQueued
		}
	}
	if borrowed {
		state = LiveQueued
	}
	from := c.From
	if c.Run != r.id {
		from = 0
	}
	// A run from the start that has just finished may have moved its
	// files already; the next ask gets the whole track.
	l.mu.Lock()
	settled, ok := r.sizes[stream]
	l.mu.Unlock()
	if !ok {
		settled = -1
	}
	cues, next, size, err := media.ReadCues(r.outs[stream], from, finished, settled)
	if err != nil {
		return SubtitleText{}, err
	}
	l.mu.Lock()
	r.sizes[stream] = size
	l.mu.Unlock()
	return SubtitleText{Cues: cues, Run: r.id, Next: next, Reached: r.x.Reached(), State: state}, nil
}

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

// liveRunFor returns the run that answers an ask from position at, starting
// one when none covers it. borrowed says the run does not cover the
// position: every run the item may have is in use, and the player waits
// for one of them to end. l.mu is held.
func (l *Library) liveRunFor(it store.Item, info media.Info, url string, at float64, c Cursor) (r *liveRun, borrowed bool, err error) {
	if l.liveOff {
		return nil, false, fmt.Errorf("%w: the server is shutting down", ErrUnavailable)
	}
	var best *liveRun
	for _, r := range l.live[it.ID] {
		if !r.covers(at) {
			continue
		}
		// The run the player follows, or else the one that started
		// closest before it.
		if r.id == c.Run {
			return r, false, nil
		}
		if best == nil || r.x.From > best.x.From {
			best = r
		}
	}
	if best != nil {
		return best, false, nil
	}

	// Checked under the lock, which forgetMedia takes after the item is
	// deleted: a run is never started for an item that is gone.
	if _, err := l.store.Item(it.ID); err != nil {
		return nil, false, mapErr(err)
	}
	if err := os.MkdirAll(l.itemDir(it.ID), 0o755); err != nil {
		return nil, false, err
	}
	now := time.Now()
	runs := l.live[it.ID]
	for _, r := range runs {
		if r.id == c.Run && !r.sharedWith(c.Player, now) {
			l.dropLive(it.ID, r)
		}
	}
	if runs = l.live[it.ID]; len(runs) >= liveRuns {
		// Make way by stopping the run asked for least recently, but only
		// one nobody is using. When all are in use, the player is answered
		// from the run nearest its position, as waiting its turn.
		var oldest, nearest *liveRun
		for _, r := range runs {
			if now.Sub(r.seen) >= liveShared && (oldest == nil || r.seen.Before(oldest.seen)) {
				oldest = r
			}
			if nearest == nil || distance(r, at) < distance(nearest, at) {
				nearest = r
			}
		}
		if oldest == nil {
			return nearest, true, nil
		}
		l.dropLive(it.ID, oldest)
	}
	r, err = l.startLive(it, info, url, max(at-liveBefore, 0))
	return r, false, err
}

// distance is how many seconds position at is from what a run has read.
func distance(r *liveRun, at float64) float64 {
	if at < r.x.From {
		return r.x.From - at
	}
	return max(at-r.x.Reached(), 0)
}

// dropLive stops a run and takes it off its item's list; l.mu is held.
func (l *Library) dropLive(item int64, r *liveRun) {
	r.stop()
	l.live[item] = slices.DeleteFunc(l.live[item], func(o *liveRun) bool { return o == r })
	if len(l.live[item]) == 0 {
		delete(l.live, item)
	}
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
	x, err := l.tools.Extract(ctx, url+"?subtitles="+id, from, clock, outs)
	if err != nil {
		cancel()
		if err == media.ErrUnavailable {
			return nil, fmt.Errorf("%w: subtitles need ffmpeg, which is not installed", ErrUnavailable)
		}
		return nil, err
	}
	r := &liveRun{
		id: id, x: x, outs: outs, ctx: ctx, stop: cancel, done: make(chan struct{}),
		seen: time.Now(), players: map[string]liveAsk{}, sizes: map[int]int64{},
	}
	l.live[it.ID] = append(l.live[it.ID], r)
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
			// Only a run from the start whose ffmpeg ended cleanly, that
			// was not stopped, and whose input reached the end of the file
			// without a failed read has everything: anything else must not
			// be kept, or it would be served as whole for good. ffmpeg
			// takes a stream that ends early for the end of the file, so
			// its own verdict is not enough.
			l.mu.Lock()
			readEnd, readErr, off := r.readEnd, r.readErr, l.liveOff
			l.mu.Unlock()
			switch err := r.x.Err(); {
			case r.ctx.Err() != nil || l.ctx.Err() != nil || off:
			case err != nil:
				l.log.Warn("subtitle extraction failed", "item", item, "error", err)
			case r.x.From != 0:
			case !readEnd || readErr:
				l.log.Warn("subtitle extraction did not read the whole file", "item", item, "readEnd", readEnd, "readErr", readErr)
			default:
				l.keepLive(item, r)
				r.stop()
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
			l.dropLive(item, r)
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
// subtitles, by its most recently asked run; m is its stored media row and
// duration its length in seconds.
func (l *Library) extractionState(it store.Item, m store.Media, duration float64) *Extraction {
	if m.SubtitlesAt != 0 {
		return &Extraction{State: ExtractReady, Progress: 1}
	}
	l.mu.Lock()
	var r *liveRun
	for _, o := range l.live[it.ID] {
		if r == nil || o.seen.After(r.seen) {
			r = o
		}
	}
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
