package convert

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/piotutic/phinema/internal/media"
)

// Session states.
const (
	// stateStarting: ffmpeg runs but has not finished a segment yet.
	stateStarting = "starting"
	// stateRunning: segments are being added.
	stateRunning = "running"
	// stateDone: the whole rest of the file is converted.
	stateDone = "done"
	// stateFailed: ffmpeg stopped with an error.
	stateFailed = "failed"
)

// Reasons a session falls behind playback.
const (
	// slowDownload: ffmpeg waits for the torrent more than it works.
	slowDownload = "download"
	// slowConversion: ffmpeg converts slower than real time.
	slowConversion = "conversion"
)

// Info describes a session. Times are in seconds of the file.
type Info struct {
	ID   string
	Item int64
	// Start is where the session's output begins: its time 0.
	Start float64
	// Video is "copy" or "transcode"; Audio is "copy", "transcode" or
	// "none".
	Video, Audio string
	// Height is the picture height a transcode is capped to; 0 keeps the
	// source's.
	Height int
	// Hardware names the video hardware a transcode runs on ("vaapi",
	// "videotoolbox"...); "" while that is not known, when the processor
	// does it, and for a copy.
	Hardware string
	// State is "starting", "running", "done" or "failed".
	State string
	// Ready says the playlist lists a segment, so a player can start.
	Ready bool
	// From and To are the part of the file the session can serve now:
	// segments before From were deleted, those after To are not made yet.
	From, To float64
	// Slow is "download" or "conversion" while the session cannot keep up
	// with playback, else "".
	Slow  string
	Error string
}

// errEnded is returned by reads of a session that has ended.
var errEnded = errors.New("conversion session ended")

// session is one ffmpeg conversion and its folder of segments.
//
// Its main track is the muxed stream, or the video stream when picture and
// sound are separate (media.Plan.Separate); that track paces ffmpeg, says
// where the player is and bounds what the session serves. The audio track,
// nil unless separate, follows it.
type session struct {
	id    string
	item  int64
	start float64
	plan  media.Plan
	dir   string
	lim   limits

	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{} // closed when ffmpeg has exited
	watched chan struct{} // closed when the monitor has stopped

	mu        sync.Mutex
	state     string
	err       string
	main      track
	audio     *track
	master    bool      // the multivariant playlist names a stream (separate only)
	refreshed time.Time // when the playlists were last read
	bytes     int64     // of both tracks' segments on disk
	lastSeen  time.Time
	// trickle is how many bytes a second ffmpeg may read while held, for
	// Apple's player (see trickles); 0 for others. budget is what it may
	// read now, as of budgetAt.
	trickle   float64
	budget    float64
	budgetAt  time.Time
	holding   bool // the pacer is holding ffmpeg's input back
	held      bool // it did since the last progress report
	inputWait time.Duration
	last      media.Progress
	lastWait  time.Duration
	speed     float64 // media seconds per second, smoothed
	waitShare float64 // share of time spent waiting for input, smoothed
}

func (s *session) info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	in := Info{ID: s.id, Item: s.item, Start: s.start, Video: "transcode", Audio: "none",
		Height: s.plan.Height, Hardware: s.last.Hardware, State: s.state, Error: s.err, Ready: s.ready()}
	if s.plan.CopyVideo {
		in.Video = "copy"
	}
	if s.plan.AudioIndex >= 0 {
		in.Audio = "transcode"
		if s.plan.CopyAudio {
			in.Audio = "copy"
		}
	}
	in.To = s.start + s.main.list.produced()
	in.From = in.To
	if s.main.pruned < len(s.main.list.segments) {
		in.From = s.start + s.main.list.segments[s.main.pruned].start
	}
	if (s.state == stateStarting || s.state == stateRunning) && !s.holding {
		switch {
		case s.waitShare > 0.5:
			in.Slow = slowDownload
		case s.speed > 0 && s.speed < 1:
			in.Slow = slowConversion
		}
	}
	return in
}

// ready says a player can start: every media playlist it reads lists a
// segment and, with separate streams, the multivariant playlist names one;
// s.mu is held.
func (s *session) ready() bool {
	if len(s.main.list.segments) == 0 {
		return false
	}
	return s.audio == nil || (s.master && len(s.audio.list.segments) > 0)
}

func (s *session) touch() {
	s.mu.Lock()
	s.lastSeen = time.Now()
	s.mu.Unlock()
}

func (s *session) idleSince() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastSeen
}

// segment marks segment n of track t as asked for and reports whether it
// can be served: listed in its playlist and not deleted. Only the main
// track's request says where the player is: audio is cut on its own
// timeline, so its numbers say nothing about the video's. The player may
// have a newer playlist than the one read last, so a segment not found
// makes the session read them again.
func (s *session) segment(t *track, n int) bool {
	s.mu.Lock()
	s.lastSeen = time.Now()
	t.requested = n
	ok := t.serves(n)
	s.mu.Unlock()
	if !ok {
		s.refresh()
		s.mu.Lock()
		ok = t.serves(n)
		s.mu.Unlock()
	}
	return ok
}

// ahead reports whether ffmpeg's output is far enough past what the player
// asked for that its input should wait.
func (s *session) ahead() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.main.list.ended || s.state == stateDone || s.state == stateFailed {
		return false
	}
	produced, asked := s.main.list.produced(), 0.0
	if s.main.requested >= 0 {
		asked = produced
		if seg, ok := s.main.list.find(s.main.requested); ok {
			asked = seg.end
		}
	}
	return produced-asked > s.lim.ahead || s.bytes > s.lim.maxBytes
}

func (s *session) setHolding(on bool) {
	s.mu.Lock()
	s.holding = on
	s.held = s.held || on
	s.mu.Unlock()
}

// wait blocks while the session is too far ahead of the player, apart from
// what trickles allows; trickled says the read that follows counts against
// that. The playlist is read again when it is more than a moment old: a
// fast conversion makes several seconds of video in that moment.
func (s *session) wait(ctx context.Context) (trickled bool, err error) {
	for {
		s.mu.Lock()
		stale := time.Since(s.refreshed) > s.lim.pace/2
		s.mu.Unlock()
		if stale {
			s.refresh()
		}
		if !s.ahead() {
			break
		}
		if s.trickles() {
			trickled = true
			break
		}
		s.setHolding(true)
		t := time.NewTimer(s.lim.pace)
		select {
		case <-ctx.Done():
			t.Stop()
			return false, ctx.Err()
		case <-s.ctx.Done():
			t.Stop()
			return false, errEnded
		case <-t.C:
		}
	}
	s.setHolding(trickled)
	if s.ctx.Err() != nil {
		return false, errEnded
	}
	return trickled, nil
}

func (s *session) addInputWait(d time.Duration) {
	s.mu.Lock()
	s.inputWait += d
	s.mu.Unlock()
}

// progress takes one of ffmpeg's reports and updates the speed and the
// share of time spent waiting for input. Intervals in which the pacer held
// the input back say nothing about either, and are skipped.
func (s *session) progress(p media.Progress) {
	const smooth = 0.3
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.last.At.IsZero() && !s.held {
		if dt := p.At.Sub(s.last.At).Seconds(); dt > 0 {
			speed := (p.Out - s.last.Out) / dt
			share := min(1, (s.inputWait-s.lastWait).Seconds()/dt)
			if s.speed == 0 {
				s.speed, s.waitShare = speed, share
			} else {
				s.speed += smooth * (speed - s.speed)
				s.waitShare += smooth * (share - s.waitShare)
			}
		}
	}
	s.held = s.holding
	s.last, s.lastWait = p, s.inputWait
}

// finish records how ffmpeg ended. It reads the playlists first, as ffmpeg
// left them: separate streams whose audio lists nothing, as when the chosen
// track ends before the start, could never become ready, so they fail.
func (s *session) finish(err error) {
	s.refresh()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.ctx.Err() != nil:
	case err != nil:
		s.state, s.err = stateFailed, "the conversion stopped"
		if errors.Is(err, media.ErrUnavailable) {
			s.err = "conversion needs ffmpeg, which is not installed"
		}
	case s.audio != nil && len(s.audio.list.segments) == 0:
		s.state, s.err = stateFailed, "the audio track has no sound from this point"
	default:
		s.state = stateDone
	}
}

// monitor reads the playlist every so often, until the session ends.
func (s *session) monitor() {
	defer close(s.watched)
	t := time.NewTicker(s.lim.monitor)
	defer t.Stop()
	for {
		s.refresh()
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
		}
	}
}

// refresh reads the playlists and deletes segments the player has left
// behind: main segments that ended more than the keep-behind time before
// the one it asked for last, and the oldest ones besides while the
// session's segments take more than the disk limit. Main segments at or
// after the one asked for last are kept. Audio is cut on its own timeline,
// so its segments go by time: those that end before the first main segment
// kept. The player fetches audio apart from video, so audio at or after
// the audio segment it asked for last is kept too.
func (s *session) refresh() {
	data, err := os.ReadFile(filepath.Join(s.main.dir, "index.m3u8"))
	var audio, top []byte
	if s.audio != nil {
		audio, _ = os.ReadFile(filepath.Join(s.audio.dir, "index.m3u8"))
		top, _ = os.ReadFile(filepath.Join(s.dir, "index.m3u8"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshed = time.Now()
	if err != nil {
		return
	}
	s.main.list = parsePlaylist(data)
	if s.audio != nil {
		if audio != nil {
			s.audio.list = parsePlaylist(audio)
		}
		s.master = s.master || namesStream(top)
	}
	if s.state == stateStarting && len(s.main.list.segments) > 0 {
		s.state = stateRunning
	}
	bytes := s.main.size()
	if s.audio != nil {
		bytes += s.audio.size()
	}
	list := s.main.list
	cut := -1.0
	if seg, ok := list.find(s.main.requested); ok {
		cut = seg.start - s.lim.behind
	}
	for s.main.pruned < len(list.segments) {
		seg := list.segments[s.main.pruned]
		if seg.index >= s.main.requested || (seg.end >= cut && bytes <= s.lim.maxBytes) {
			break
		}
		n, ok := s.main.prune()
		if !ok {
			break
		}
		bytes -= n
	}
	if s.audio != nil && s.main.pruned > 0 {
		kept := list.produced()
		if s.main.pruned < len(list.segments) {
			kept = list.segments[s.main.pruned].start
		}
		for s.audio.pruned < len(s.audio.list.segments) {
			seg := s.audio.list.segments[s.audio.pruned]
			if seg.index >= s.audio.requested || seg.end > kept {
				break
			}
			n, ok := s.audio.prune()
			if !ok {
				break
			}
			bytes -= n
		}
	}
	s.bytes = bytes
}

// trickles reports whether a held session may read anyway. Apple's player
// stops asking while it plays from its buffer, and gives up on a growing
// playlist left unchanged for longer than 1.5 target durations, so once it
// has asked, its session goes on reading at the trickle rate, a little
// faster than the file plays, with at most a second's worth saved up. Not
// past the disk limit.
func (s *session) trickles() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	since := now.Sub(s.budgetAt).Seconds()
	s.budgetAt = now
	if s.trickle == 0 || s.main.requested < 0 || s.bytes > s.lim.maxBytes {
		return false
	}
	s.budget = min(s.budget+s.trickle*since, s.trickle)
	return s.budget > 0
}

// trickleRate is the bytes a second a session for req may read while held:
// a quarter faster than the file plays, so its playlists keep changing in
// time, and 0 but for Apple's player. Without a known bit rate it is 0 too,
// and that player may stall after a long hold.
func trickleRate(req Request, info media.Info) float64 {
	if !req.Native {
		return 0
	}
	return 1.25 * float64(info.Bitrate) / 8
}

// spend counts n bytes read on the trickle.
func (s *session) spend(n int) {
	s.mu.Lock()
	s.budget -= float64(n)
	s.mu.Unlock()
}

// pacedReader is ffmpeg's input for a session: reads wait while the session
// is too far ahead of the player, and the time spent in the underlying read
// counts as waiting for input.
type pacedReader struct {
	io.ReadSeeker
	s   *session
	ctx context.Context
}

func (p *pacedReader) Read(b []byte) (int, error) {
	trickled, err := p.s.wait(p.ctx)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	n, err := p.ReadSeeker.Read(b)
	if trickled {
		p.s.spend(n)
	}
	p.s.addInputWait(time.Since(start))
	return n, err
}
