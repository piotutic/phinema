// Package library is the heart of Phinema: it keeps the catalogue of items in
// the database in step with the torrent engine, groups them into titles,
// tracks watch progress, makes thumbnails and keeps the cache under its size
// limit.
package library

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
)

// ErrNotFound is returned when an item or torrent does not exist.
var ErrNotFound = errors.New("not found")

// ErrInvalid wraps problems with what the caller sent.
var ErrInvalid = errors.New("invalid request")

// ErrUnavailable wraps a feature that cannot work here, such as media info
// without ffprobe.
var ErrUnavailable = errors.New("unavailable")

// ErrPending wraps something that exists but is not ready yet, such as
// embedded subtitles that have not been extracted.
var ErrPending = errors.New("not ready")

// ErrUnsupported wraps a request for something that cannot be done with
// this item, such as an image-based subtitle as text.
var ErrUnsupported = errors.New("unsupported")

const (
	// recentlyWatched protects a torrent from eviction while someone is
	// probably still watching it, even if no stream is open at the moment.
	recentlyWatched = 10 * time.Minute
	evictEvery      = 30 * time.Second
	// thumbAfter is how far into a video playback must be before a frame is
	// grabbed, to get past logos and black intro frames.
	thumbAfter = 60.0
)

// Options configures a Library.
type Options struct {
	Store  *store.Store
	Engine *engine.Engine
	// Metadata is told about new titles and removes the images of deleted ones.
	Metadata *metadata.Service
	// ThumbDir is where thumbnails are written.
	ThumbDir string
	// Settings supplies the cache limit. A change to it applies at once.
	Settings *settings.Settings
	// Tools runs ffmpeg and ffprobe. Pass the one convert has, so their
	// process limits hold for both. Thumbnails need ffmpeg; media info,
	// subtitles and preview frames need both. Nil means neither is installed.
	Tools *media.Tools
	// MediaDir holds converted subtitles and preview frames, in a folder per
	// item.
	MediaDir string
	// Offline says the engine was started without DHT and trackers, so the
	// UI can explain why ordinary torrents find no peers.
	Offline bool
	Logger  *slog.Logger
}

// Library ties the store and the engine together.
type Library struct {
	store    *store.Store
	engine   *engine.Engine
	meta     *metadata.Service
	thumbDir string
	settings *settings.Settings
	tools    *media.Tools
	mediaDir string
	offline  bool
	log      *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	loopback string         // base URL ffmpeg reads streams from
	thumbing map[int64]bool // thumbnails being made
	notice   string         // see Status.Notice
	evictMu  sync.Mutex

	probes      flight              // probes and sidecar conversions in progress
	previews    flight              // preview frames being made
	probeFailed map[int64]probeFail // recent failed probes, per item
	noPreview   map[previewKey]int64
	live        map[int64][]*liveRun // embedded subtitle extractions, per item
	liveOff     bool                 // StopSubtitles was called
	aheads      map[fileKey]int64    // see ahead

	// Warming (see warm.go). The channels hold at most one request each.
	warmWake   chan struct{}       // a round is wanted
	warmSoon   chan struct{}       // and without the rest between rounds
	warmFirst  int64               // the title whose page was opened last
	warmStop   context.CancelFunc  // stops the warm-up under way
	warmFailed map[int64]time.Time // when an item's warm-up last failed
	warmKeep   map[string]bool     // torrents of what is being kept ready

	swarmAsk chan string // torrents to check soon (see swarm.go)
}

// Status is a summary for the settings screen.
type Status struct {
	CacheUsed  int64
	CacheLimit int64
	FFmpeg     bool
	// Media says whether media info, subtitles and previews work, which
	// needs ffprobe as well as ffmpeg.
	Media   bool
	Offline bool
	// Notice is a problem with the library the owner should know of, or "".
	Notice string
}

// New builds a Library. Call Start to restore torrents and begin background work.
func New(opts Options) *Library {
	ctx, cancel := context.WithCancel(context.Background())
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	tools := opts.Tools
	if tools == nil {
		tools = media.NewTools("", "")
	}
	l := &Library{
		store:    opts.Store,
		engine:   opts.Engine,
		meta:     opts.Metadata,
		thumbDir: opts.ThumbDir,
		settings: opts.Settings,
		tools:    tools,
		mediaDir: opts.MediaDir,
		offline:  opts.Offline,
		log:      log,
		ctx:      ctx,
		cancel:   cancel,
		thumbing: map[int64]bool{},

		probeFailed: map[int64]probeFail{},
		noPreview:   map[previewKey]int64{},
		live:        map[int64][]*liveRun{},
		aheads:      map[fileKey]int64{},

		warmWake:   make(chan struct{}, 1),
		warmSoon:   make(chan struct{}, 1),
		warmFailed: map[int64]time.Time{},

		swarmAsk: make(chan string, swarmAsks),
	}
	settings.Watch(l.settings, settings.CacheLimitGB, func(float64) { l.evict() })
	settings.Watch(l.settings, settings.Preload, func(int) { l.warmNow() })
	return l
}

func (l *Library) setNotice(s string) {
	l.mu.Lock()
	l.notice = s
	l.mu.Unlock()
}

// SetLoopback tells the library the base URL of this server's own stream
// endpoint (for example "http://127.0.0.1:8080"), which ffmpeg reads from.
func (l *Library) SetLoopback(base string) {
	l.mu.Lock()
	l.loopback = strings.TrimRight(base, "/")
	l.mu.Unlock()
}

// Start gives items from before titles existed their titles, reads the file
// names read by an older parser again (see heal), reloads known torrents
// into the engine and starts the eviction loop, the warming of what is
// likely to be played next (see warm.go), the checks of the swarms (see
// swarm.go) and the sampling of download speeds (see speed.go). Torrents
// with data on disk are loaded so they keep seeding; ones that were evicted
// stay unloaded until they are played or warmed again.
func (l *Library) Start() error {
	n, err := l.store.AssignTitles(metadata.Normalize, now())
	if err != nil {
		return fmt.Errorf("assign titles: %w", err)
	}
	if n > 0 {
		l.log.Info("grouped library items into titles", "items", n)
	}
	if n, err = l.heal(); err != nil {
		return fmt.Errorf("read file names again: %w", err)
	}
	if n > 0 {
		l.log.Info("read file names again", "items", n)
	}
	l.meta.Wake()

	torrents, err := l.store.Torrents()
	if err != nil {
		return err
	}
	for _, t := range torrents {
		switch {
		case t.MetaInfo == nil:
			if t.Magnet == "" {
				continue
			}
			if _, _, err := l.engine.AddMagnet(t.Magnet); err != nil {
				l.log.Warn("could not restore magnet", "infoHash", t.InfoHash, "error", err)
				continue
			}
			l.awaitMeta(t.InfoHash)
		case l.engine.HasData(t.InfoHash):
			if _, err := l.engine.AddTorrentFile(t.MetaInfo); err != nil {
				l.log.Warn("could not restore torrent", "infoHash", t.InfoHash, "error", err)
			}
		}
	}

	l.wg.Add(1)
	go l.warmLoop()
	l.wakeWarm()

	l.wg.Add(1)
	go l.swarmLoop()

	l.wg.Add(1)
	go l.speedLoop()

	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		tick := time.NewTicker(evictEvery)
		defer tick.Stop()
		for {
			select {
			case <-l.ctx.Done():
				return
			case <-tick.C:
				l.evict()
			}
		}
	}()
	return nil
}

// Close stops background work. It does not close the store or the engine.
func (l *Library) Close() {
	l.cancel()
	l.wg.Wait()
}

// Status summarises cache use.
func (l *Library) Status() Status {
	var used int64
	for _, s := range l.engine.Stats() {
		used += s.Completed
	}
	l.mu.Lock()
	notice := l.notice
	l.mu.Unlock()
	return Status{CacheUsed: used, CacheLimit: l.cacheLimit(), FFmpeg: l.tools.ThumbnailsAvailable(), Media: l.tools.Available(), Offline: l.offline, Notice: notice}
}

// mapErr turns the store's and the engine's errors into the library's own,
// so callers need to know neither package. Exported methods return their
// errors through it, except Start, whose errors only stop the program.
// Other errors pass unchanged.
func mapErr(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, engine.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, engine.ErrNotReady):
		// The engine's words are what the caller shows.
		return fmt.Errorf("%w: %v", ErrPending, err)
	}
	return err
}

// timeNow is the clock; tests move it forward.
var timeNow = time.Now

func now() int64 {
	return timeNow().Unix()
}
