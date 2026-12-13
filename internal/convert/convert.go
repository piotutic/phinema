// Package convert turns library items that a browser cannot play as they are
// into HLS on the fly. A session converts one item with ffmpeg from a given
// time, with a chosen audio track and quality, into fragmented MP4 segments
// in a folder of its own. ffmpeg reads the item through the server's own
// stream endpoint, which paces it: a session never runs more than three
// minutes ahead of the segment its player asked for last, so a
// conversion does not pull the whole torrent onto the disk. For Apple's
// player a held session still reads on at a trickle (see session.trickles).
package convert

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/settings"
)

// Errors returned by the Manager; messages follow the colon.
var (
	ErrNotFound    = errors.New("not found")
	ErrInvalid     = errors.New("invalid request")
	ErrUnavailable = errors.New("unavailable")
	// ErrOff is returned when conversion is turned off in the settings.
	ErrOff = errors.New("conversion is off")
	// ErrBusy is returned when as many conversions run as are allowed.
	ErrBusy = errors.New("busy")
)

// Source gives an item's media info and the loopback URL ffmpeg reads the
// item's file from.
type Source interface {
	ConvertSource(ctx context.Context, item int64) (media.Info, string, error)
}

// limits are the sizes and times that bound sessions; tests shrink them.
type limits struct {
	// ahead is how many seconds of output a session may have past the end
	// of the segment its player asked for last.
	ahead float64
	// behind is how many seconds of segments are kept before it.
	behind float64
	// maxBytes caps a session's segments on disk.
	maxBytes int64
	// idle ends a session nobody has asked about for this long. Players
	// ask for its status every few seconds, paused or not.
	idle time.Duration
	// monitor is how often a session reads its playlist; pace how often a
	// held-back input checks whether it may go on.
	monitor, pace time.Duration
}

var defaultLimits = limits{
	ahead: 180, behind: 5 * 60, maxBytes: 2 << 30, idle: 3 * time.Minute,
	monitor: time.Second, pace: 250 * time.Millisecond,
}

// Options configures a Manager.
type Options struct {
	Tools  *media.Tools
	Source Source
	// Dir holds a folder per session. It belongs to the Manager: whatever
	// is in it is deleted when the Manager starts and closes.
	Dir string
	// Settings supplies whether conversion is on, how many may run at once
	// and the default quality.
	Settings *settings.Settings
	Logger   *slog.Logger
}

// Manager runs and serves conversion sessions.
type Manager struct {
	tools    *media.Tools
	src      Source
	dir      string
	settings *settings.Settings
	log      *slog.Logger
	lim      limits

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	sessions map[string]*session
	running  int // ffmpeg processes, counted from before they start
}

// New returns a Manager, deleting what earlier runs left in Dir.
func New(opts Options) (*Manager, error) {
	return newManager(opts, defaultLimits)
}

func newManager(opts Options, lim limits) (*Manager, error) {
	if err := os.RemoveAll(opts.Dir); err != nil {
		return nil, fmt.Errorf("clear conversion folder: %w", err)
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, err
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		tools: opts.Tools, src: opts.Source, dir: opts.Dir, settings: opts.Settings, log: log,
		lim: lim, ctx: ctx, cancel: cancel, sessions: map[string]*session{},
	}
	m.wg.Add(1)
	go m.reap()
	return m, nil
}

// Available reports whether conversions can be started: ffmpeg is installed
// and conversion is turned on.
func (m *Manager) Available() bool {
	return m.tools.Available() && settings.Get(m.settings, settings.Conversion)
}

// Request asks for a session.
type Request struct {
	Item int64
	// Start is where to begin, in seconds of the file.
	Start float64
	// Audio is the stream index of the audio track, or -1 for the file's
	// default track.
	Audio int
	// Quality is one of media's qualities; "" is the default quality
	// setting.
	Quality string
	// Plays is what the asking browser decodes beyond what every browser
	// does (see media.PlanConversion); such streams are copied.
	Plays []string
	// Replace is a session of the same player to end first, so switching
	// does not count against the limit twice.
	Replace string
	// Native is set for Apple's player, which plays HLS itself and is
	// stricter than hls.js: it needs picture and sound as separate streams
	// (see media.Plan.Separate), when there is sound, and gives up on a
	// growing playlist that stops changing (see session.trickles).
	Native bool
}

// Start starts a session and returns it. Copied video starts at the
// keyframe at or before the requested time, so Info.Start may be earlier.
func (m *Manager) Start(ctx context.Context, req Request) (Info, error) {
	if !m.tools.Available() {
		return Info{}, fmt.Errorf("%w: conversion needs ffmpeg, which is not installed", ErrUnavailable)
	}
	if !settings.Get(m.settings, settings.Conversion) {
		return Info{}, fmt.Errorf("%w: conversion is turned off in Settings", ErrOff)
	}
	if req.Quality == "" {
		req.Quality = settings.Get(m.settings, settings.Quality)
	}
	if req.Start < 0 {
		return Info{}, fmt.Errorf("%w: start must not be negative", ErrInvalid)
	}
	if req.Replace != "" {
		if err := m.Stop(req.Replace); err != nil && !errors.Is(err, ErrNotFound) {
			return Info{}, err
		}
	}
	info, url, err := m.src.ConvertSource(ctx, req.Item)
	if err != nil {
		return Info{}, err
	}
	plan, err := media.PlanConversion(info, req.Audio, req.Quality, req.Plays)
	if err != nil {
		return Info{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	plan.Software = !settings.Get(m.settings, settings.HardwareEncoding)
	plan.Separate = req.Native && plan.AudioIndex >= 0
	start := req.Start
	if info.Duration > 0 {
		start = min(start, max(0, info.Duration-1))
	}

	if err := m.reserve(); err != nil {
		return Info{}, err
	}
	s, seek, err := m.newSession(ctx, req.Item, start, plan, trickleRate(req, info), url)
	if err != nil {
		m.release()
		return Info{}, err
	}
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	input := url + sep + "session=" + s.id
	m.wg.Add(2)
	go func() {
		defer m.wg.Done()
		defer close(s.done)
		var once sync.Once
		err := m.tools.ConvertHLS(s.ctx, input, seek, plan, s.dir, func(p media.Progress) {
			if p.Hardware != "" {
				once.Do(func() { m.log.Info("converting on video hardware", "session", s.id, "hardware", p.Hardware) })
			}
			s.progress(p)
		})
		m.release()
		if err != nil && s.ctx.Err() == nil {
			m.log.Warn("conversion failed", "item", s.item, "session", s.id, "error", err)
		}
		s.finish(err)
	}()
	go func() {
		defer m.wg.Done()
		s.monitor()
	}()
	in := s.info()
	m.log.Info("conversion started", "item", in.Item, "session", in.ID, "start", in.Start,
		"video", in.Video, "audio", in.Audio, "height", in.Height)
	return in, nil
}

// newSession makes a session's folder and finds its real start: where a
// copy of the video begins. seek is the time to hand ffmpeg.
func (m *Manager) newSession(ctx context.Context, item int64, start float64, plan media.Plan, trickle float64, url string) (*session, float64, error) {
	seek := start
	if plan.CopyVideo && start > 0 {
		k, err := m.tools.Keyframe(ctx, url, start)
		switch {
		case err != nil && ctx.Err() != nil:
			return nil, 0, ctx.Err()
		case err != nil:
			// The copy starts at a keyframe a little earlier than reported.
			m.log.Warn("could not find the keyframe a conversion starts at", "item", item, "error", err)
		default:
			// Just past the keyframe, so rounding cannot land on the one before.
			start, seek = k, k+0.001
		}
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, 0, err
	}
	id := hex.EncodeToString(b)
	dir := filepath.Join(m.dir, id)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, 0, err
	}
	sctx, cancel := context.WithCancel(m.ctx)
	s := &session{
		id: id, item: item, start: start, plan: plan, dir: dir, lim: m.lim,
		ctx: sctx, cancel: cancel, done: make(chan struct{}), watched: make(chan struct{}),
		state: stateStarting, lastSeen: time.Now(), trickle: trickle,
	}
	s.main, s.audio = layout(dir, plan.Separate)
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	return s, seek, nil
}

// reserve takes one of the allowed conversions.
func (m *Manager) reserve() error {
	limit := settings.Get(m.settings, settings.MaxConversions)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running >= limit {
		return fmt.Errorf("%w: %d %s already converting, the most allowed; stop one or raise the limit in Settings",
			ErrBusy, m.running, plural(m.running, "video is", "videos are"))
	}
	m.running++
	return nil
}

func (m *Manager) release() {
	m.mu.Lock()
	m.running--
	m.mu.Unlock()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (m *Manager) get(id string) (*session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[id]; ok {
		return s, nil
	}
	return nil, ErrNotFound
}

// Status returns a session's state. Asking keeps the session alive.
func (m *Manager) Status(id string) (Info, error) {
	s, err := m.get(id)
	if err != nil {
		return Info{}, err
	}
	s.touch()
	return s.info(), nil
}

// playlistWait bounds how long a request for the playlist waits for the
// first segment.
const playlistWait = 15 * time.Second

// Playlist returns a session's playlist for stream: "" for its top
// playlist, which with separate streams is the multivariant playlist, and
// "video" or "audio" for theirs. Media playlists are made to start at their
// beginning. Before the session is ready it waits a while for it. Another
// stream is ErrNotFound.
func (m *Manager) Playlist(ctx context.Context, id, stream string) ([]byte, error) {
	s, err := m.get(id)
	if err != nil {
		return nil, err
	}
	t, ok := s.track(stream)
	if !ok {
		return nil, ErrNotFound
	}
	s.touch()
	ctx, cancel := context.WithTimeout(ctx, playlistWait)
	defer cancel()
	for {
		in := s.info()
		if in.Ready || in.State == stateFailed || in.State == stateDone {
			break
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: the conversion has not made anything yet", ErrNotFound)
		case <-s.ctx.Done():
			return nil, ErrNotFound
		case <-time.After(200 * time.Millisecond):
		}
	}
	if t == nil {
		data, err := os.ReadFile(filepath.Join(s.dir, "index.m3u8"))
		if err != nil {
			return nil, ErrNotFound
		}
		return data, nil
	}
	data, err := os.ReadFile(filepath.Join(t.dir, "index.m3u8"))
	if err != nil {
		return nil, ErrNotFound
	}
	return withStart(data), nil
}

// File returns the path of the init segment or of a media segment of one of
// a session's streams: "" for a muxed session's only one, "video" or
// "audio" for separate ones. Any other stream or name, a segment not listed
// yet and one already deleted are ErrNotFound. Asking for a muxed or video
// segment moves the player's position.
func (m *Manager) File(id, stream, name string) (string, error) {
	s, err := m.get(id)
	if err != nil {
		return "", err
	}
	t, ok := s.track(stream)
	if !ok || t == nil {
		return "", ErrNotFound
	}
	kind, n := fileKind(name, t.init)
	switch kind {
	case "segment":
		if !s.segment(t, n) {
			return "", ErrNotFound
		}
	case "init":
		s.touch()
	default:
		return "", ErrNotFound
	}
	return filepath.Join(t.dir, name), nil
}

// Pace wraps a reader of a session's input so that reads wait while the
// session is far enough ahead of its player. ctx is the reading request's.
func (m *Manager) Pace(ctx context.Context, id string, r io.ReadSeeker) (io.ReadSeeker, error) {
	s, err := m.get(id)
	if err != nil {
		return nil, err
	}
	return &pacedReader{ReadSeeker: r, s: s, ctx: ctx}, nil
}

// Stop ends a session: ffmpeg is killed and its files are deleted.
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	s, ok := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	m.end(s)
	return nil
}

func (m *Manager) end(s *session) {
	s.cancel()
	<-s.done
	<-s.watched
	if err := os.RemoveAll(s.dir); err != nil {
		m.log.Warn("could not delete conversion files", "session", s.id, "error", err)
	}
	m.log.Info("conversion ended", "item", s.item, "session", s.id)
}

// reap ends sessions nobody has asked about for a while.
func (m *Manager) reap() {
	defer m.wg.Done()
	t := time.NewTicker(m.lim.idle / 6)
	defer t.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
		}
		var idle []string
		m.mu.Lock()
		for id, s := range m.sessions {
			if time.Since(s.idleSince()) > m.lim.idle {
				idle = append(idle, id)
			}
		}
		m.mu.Unlock()
		for _, id := range idle {
			_ = m.Stop(id)
		}
	}
}

// Close ends every session and deletes their files.
func (m *Manager) Close() {
	m.mu.Lock()
	all := make([]*session, 0, len(m.sessions))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	m.sessions = map[string]*session{}
	m.mu.Unlock()
	for _, s := range all {
		m.end(s)
	}
	m.cancel()
	m.wg.Wait()
	os.RemoveAll(m.dir)
}
