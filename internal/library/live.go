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
// least recently makes way. A new run starts with an input seek, which in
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
	"strings"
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
	// liveShared is how recently another player must have asked for a run
	// for it to be kept when one of its players moves away.
	liveShared = 5 * time.Second
)

// liveRun is one extraction run of an item.
type liveRun struct {
	id       string // never reused, so a cursor cannot mix two runs' files
	x        *media.Extraction
	outs     map[int]string // stream index to the file being written
	ctx      context.Context
	stop     context.CancelFunc
	done     chan struct{} // closed once the run has ended and been cleaned up
	duration float64       // the video's length in seconds; 0 when unknown

	// Guarded by Library.mu.
	seen     time.Time          // the last ask
	players  map[string]liveAsk // each player's last ask
	sizes    map[int]int64      // each file's size at the last look (see media.ReadCues)
	complete bool               // its files have become the item's subtitle files
}

// liveAsk is a player's last ask of a run.
type liveAsk struct {
	at   float64
	seen time.Time
}

// ahead says whether the run has read more than liveWindow past the
// furthest position its players asked from; l.mu is held.
func (r *liveRun) ahead() bool {
	furthest := r.x.From
	for _, a := range r.players {
		furthest = max(furthest, a.at)
	}
	return r.x.Reached() > furthest+liveWindow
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

// sharedWith says whether a player other than player asked for the run in
// the last liveShared; l.mu is held.
func (r *liveRun) sharedWith(player string, now time.Time) bool {
	for p, a := range r.players {
		if p != player && now.Sub(a.seen) < liveShared {
			return true
		}
	}
	return false
}

// failed reports a run that ended with an error of its own, or that ended
// without error well before the end of the video, which is a stream cut
// short that ffmpeg did not notice.
func (r *liveRun) failed() bool {
	select {
	case <-r.x.Done():
		if r.ctx.Err() != nil {
			return false
		}
		return r.x.Err() != nil || !wholeEnough(r.x.Reached(), r.duration)
	default:
		return false
	}
}

// wholeEnough says whether a run that read to reached seconds has read a
// video of the given length to its end: within 2 % and within 30 s, give
// or take 2 s. Reached is where the last packet read starts, which can be a
// little before the stated length (a last frame, audio that runs longer).
func wholeEnough(reached, duration float64) bool {
	return duration <= 0 || reached+2 >= max(duration*0.98, duration-30)
}

// cutShort says whether an item's whole subtitle files look like the work
// of an extraction that was cut short, which earlier versions could keep:
// on a video over 20 minutes, every track's last cue ends more than 10
// minutes before the end. A track may well stop early (forced subtitles
// often do), but all of them doing so is the sign. Files that cannot be
// read, and tracks with no cues, are no evidence either way.
func cutShort(files []string, duration float64) bool {
	if duration <= 20*60 {
		return false
	}
	seen := false
	for _, f := range files {
		end, ok := lastCueEnd(f)
		if !ok {
			continue
		}
		if end >= duration-10*60 {
			return false
		}
		seen = true
	}
	return seen
}

// lastCueEnd returns the end time of the last cue in a WebVTT file.
func lastCueEnd(path string) (float64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	const tail = 16 << 10
	if st, err := f.Stat(); err == nil && st.Size() > tail {
		if _, err := f.Seek(-tail, io.SeekEnd); err != nil {
			return 0, false
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return 0, false
	}
	at := strings.LastIndex(string(data), "-->")
	if at < 0 {
		return 0, false
	}
	fields := strings.Fields(string(data[at+3:]))
	if len(fields) == 0 {
		return 0, false
	}
	return vttTime(fields[0])
}

// vttTime parses a WebVTT timestamp: [hh:]mm:ss.ttt.
func vttTime(s string) (float64, bool) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	secs := 0.0
	for i, p := range parts {
		n, err := strconv.ParseFloat(p, 64)
		if err != nil || n < 0 {
			return 0, false
		}
		if i < len(parts)-1 {
			secs = (secs + n) * 60
		} else {
			secs += n
		}
	}
	return secs, true
}

// dropCutShort deletes an item's whole subtitle files when they look cut
// short (see cutShort), so that they are extracted again, and says whether
// it did.
func (l *Library) dropCutShort(id int64, info media.Info) bool {
	var files []string
	for _, s := range textTracks(info) {
		files = append(files, l.subtitleFile(id, "e"+strconv.Itoa(s.Index)))
	}
	if !cutShort(files, info.Duration) {
		return false
	}
	l.log.Warn("extracted subtitles end early; extracting them again", "item", id)
	for _, f := range files {
		os.Remove(f)
	}
	if err := l.store.SetSubtitlesExtracted(id, 0); err != nil {
		l.log.Warn("could not record dropped subtitles", "item", id, "error", mapErr(err))
	}
	return true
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
	r, err := l.liveRunFor(it, info, url, at, c)
	if err != nil {
		l.mu.Unlock()
		return SubtitleText{}, err
	}
	now := time.Now()
	r.seen = now
	r.players[c.Player] = liveAsk{at: at, seen: now}
	complete := r.complete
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
		// Not failed, so it read to the end.
		finished, state = true, LiveDone
	default:
		if !r.x.Started() {
			state = LiveQueued
		}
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
// is too far ahead of its players. ctx is the reading request's.
func (l *Library) PaceSubtitles(ctx context.Context, run string, r io.ReadSeeker) (io.ReadSeeker, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, runs := range l.live {
		for _, lr := range runs {
			if lr.id == run {
				return &pacedRun{ReadSeeker: r, l: l, r: lr, ctx: ctx}, nil
			}
		}
	}
	return nil, ErrNotFound
}

// livePace is how often a held read looks again.
const livePace = 250 * time.Millisecond

// pacedRun is a run's input: reads wait while the run is ahead.
type pacedRun struct {
	io.ReadSeeker
	l   *Library
	r   *liveRun
	ctx context.Context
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
	return p.ReadSeeker.Read(b)
}

// liveRunFor returns the run that answers an ask from position at, starting
// one when none covers it; l.mu is held.
func (l *Library) liveRunFor(it store.Item, info media.Info, url string, at float64, c Cursor) (*liveRun, error) {
	if l.liveOff {
		return nil, fmt.Errorf("%w: the server is shutting down", ErrUnavailable)
	}
	var best *liveRun
	for _, r := range l.live[it.ID] {
		if !r.covers(at) {
			continue
		}
		// The run the player follows, or else the one that started
		// closest before it.
		if r.id == c.Run {
			return r, nil
		}
		if best == nil || r.x.From > best.x.From {
			best = r
		}
	}
	if best != nil {
		return best, nil
	}

	// Checked under the lock, which forgetMedia takes after the item is
	// deleted: a run is never started for an item that is gone.
	if _, err := l.store.Item(it.ID); err != nil {
		return nil, mapErr(err)
	}
	if err := os.MkdirAll(l.itemDir(it.ID), 0o755); err != nil {
		return nil, err
	}
	now := time.Now()
	runs := l.live[it.ID]
	for _, r := range runs {
		if r.id == c.Run && !r.sharedWith(c.Player, now) {
			l.dropLive(it.ID, r)
		}
	}
	if runs = l.live[it.ID]; len(runs) >= liveRuns {
		oldest := runs[0]
		for _, r := range runs[1:] {
			if r.seen.Before(oldest.seen) {
				oldest = r
			}
		}
		l.dropLive(it.ID, oldest)
	}
	return l.startLive(it, info, url, max(at-liveBefore, 0))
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
		id: id, x: x, outs: outs, ctx: ctx, stop: cancel, done: make(chan struct{}), duration: info.Duration,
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
			// Only a run from the start that read to the end, and was not
			// stopped, has everything: anything else must not be kept, or
			// it would be served as whole for good.
			switch err := r.x.Err(); {
			case r.ctx.Err() != nil || l.ctx.Err() != nil:
			case err != nil:
				l.log.Warn("subtitle extraction failed", "item", item, "error", err)
			case !wholeEnough(r.x.Reached(), r.duration):
				l.log.Warn("subtitle extraction ended early", "item", item, "reached", r.x.Reached(), "duration", r.duration)
			case r.x.From == 0:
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
