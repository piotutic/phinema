package convert

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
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
	list      playlist
	refreshed time.Time // when the playlist was last read
	pruned    int       // leading segments deleted
	sizes     map[int]int64
	bytes     int64
	requested int // latest segment asked for; -1 before the first
	lastSeen  time.Time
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
		Height: s.plan.Height, Hardware: s.last.Hardware, State: s.state, Error: s.err, Ready: len(s.list.segments) > 0}
	if s.plan.CopyVideo {
		in.Video = "copy"
	}
	if s.plan.AudioIndex >= 0 {
		in.Audio = "transcode"
		if s.plan.CopyAudio {
			in.Audio = "copy"
		}
	}
	in.To = s.start + s.list.produced()
	in.From = in.To
	if s.pruned < len(s.list.segments) {
		in.From = s.start + s.list.segments[s.pruned].start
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

// segment marks segment n as asked for and reports whether it can be
// served: listed in the playlist and not deleted. The player may have a
// newer playlist than the one read last, so a segment not found makes the
// session read it again.
func (s *session) segment(n int) bool {
	s.mu.Lock()
	s.lastSeen = time.Now()
	s.requested = n
	ok := s.serves(n)
	s.mu.Unlock()
	if !ok {
		s.refresh()
		s.mu.Lock()
		ok = s.serves(n)
		s.mu.Unlock()
	}
	return ok
}

// serves reports whether segment n is listed and not deleted; s.mu is held.
func (s *session) serves(n int) bool {
	for i := s.pruned; i < len(s.list.segments); i++ {
		if s.list.segments[i].index == n {
			return true
		}
	}
	return false
}

// ahead reports whether ffmpeg's output is far enough past what the player
// asked for that its input should wait.
func (s *session) ahead() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.list.ended || s.state == stateDone || s.state == stateFailed {
		return false
	}
	produced, asked := s.list.produced(), 0.0
	if s.requested >= 0 {
		asked = produced
		if seg, ok := s.list.find(s.requested); ok {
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

// wait blocks while the session is too far ahead of the player. The
// playlist is read again when it is more than a moment old: a fast
// conversion makes several seconds of video in that moment.
func (s *session) wait(ctx context.Context) error {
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
		s.setHolding(true)
		t := time.NewTimer(s.lim.pace)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-s.ctx.Done():
			t.Stop()
			return errEnded
		case <-t.C:
		}
	}
	s.setHolding(false)
	if s.ctx.Err() != nil {
		return errEnded
	}
	return nil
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

// finish records how ffmpeg ended.
func (s *session) finish(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.ctx.Err() != nil:
	case err != nil:
		s.state, s.err = stateFailed, "the conversion stopped"
		if errors.Is(err, media.ErrUnavailable) {
			s.err = "conversion needs ffmpeg, which is not installed"
		}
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

// refresh reads the playlist and deletes segments the player has left
// behind: those that ended more than the keep-behind time before the
// segment it asked for last, and the oldest ones besides while the
// session's segments take more than the disk limit. Segments at or after
// the one asked for last are kept.
func (s *session) refresh() {
	data, err := os.ReadFile(filepath.Join(s.dir, "index.m3u8"))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshed = time.Now()
	if err != nil {
		return
	}
	list := parsePlaylist(data)
	s.list = list
	if s.state == stateStarting && len(list.segments) > 0 {
		s.state = stateRunning
	}
	var bytes int64
	for _, seg := range list.segments[min(s.pruned, len(list.segments)):] {
		size, ok := s.sizes[seg.index]
		if !ok {
			if fi, err := os.Stat(s.segmentPath(seg.index)); err == nil {
				size = fi.Size()
				s.sizes[seg.index] = size
			}
		}
		bytes += size
	}
	cut := -1.0
	if seg, ok := list.find(s.requested); ok {
		cut = seg.start - s.lim.behind
	}
	for s.pruned < len(list.segments) {
		seg := list.segments[s.pruned]
		if seg.index >= s.requested || (seg.end >= cut && bytes <= s.lim.maxBytes) {
			break
		}
		if err := os.Remove(s.segmentPath(seg.index)); err != nil && !errors.Is(err, os.ErrNotExist) {
			break
		}
		bytes -= s.sizes[seg.index]
		delete(s.sizes, seg.index)
		s.pruned++
	}
	s.bytes = bytes
}

func (s *session) segmentPath(n int) string {
	return filepath.Join(s.dir, "seg"+strconv.Itoa(n)+".m4s")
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
	if err := p.s.wait(p.ctx); err != nil {
		return 0, err
	}
	start := time.Now()
	n, err := p.ReadSeeker.Read(b)
	p.s.addInputWait(time.Since(start))
	return n, err
}
