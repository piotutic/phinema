// Package library is the heart of Phinema: it keeps the catalogue of items in
// the database in step with the torrent engine, groups them into titles,
// tracks watch progress, makes thumbnails and keeps the cache under its size
// limit.
package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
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
}

// Item is a library item with its live download state.
type Item struct {
	store.Item
	Cached int64
	Peers  int
	// Next is the next episode of the same show (see nextEpisodes); 0 when
	// there is none.
	Next int64
}

// Pending is a torrent that is still fetching its metadata.
type Pending struct {
	InfoHash string
	Name     string
	Peers    int
	AddedAt  int64
}

// Added is the result of adding a torrent.
type Added struct {
	InfoHash string
	Name     string
	Ready    bool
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
	}
	settings.Watch(l.settings, settings.CacheLimitGB, func(float64) { l.Evict() })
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
// into the engine and starts the eviction loop. Torrents with data
// on disk are loaded so they keep seeding; ones that were evicted stay
// unloaded until they are played again.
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
	go func() {
		defer l.wg.Done()
		tick := time.NewTicker(evictEvery)
		defer tick.Stop()
		for {
			select {
			case <-l.ctx.Done():
				return
			case <-tick.C:
				l.Evict()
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

// AddMagnet adds a torrent by magnet link. Its items appear once metadata has
// been fetched from peers.
func (l *Library) AddMagnet(uri string) (Added, error) {
	infoHash, name, err := l.engine.AddMagnet(uri)
	if err != nil {
		return Added{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if existing, err := l.store.Torrent(infoHash); err == nil && existing.MetaInfo != nil {
		// Already in the library: hand the engine the metadata we have, so it
		// does not wait to fetch it from peers again.
		if _, err := l.engine.AddTorrentFile(existing.MetaInfo); err != nil {
			return Added{}, mapErr(err)
		}
		return Added{InfoHash: infoHash, Name: existing.Name, Ready: true}, nil
	}
	err = l.store.AddTorrent(store.Torrent{
		InfoHash: infoHash, Name: name, Magnet: strings.TrimSpace(uri), AddedAt: now(),
	})
	if err != nil {
		return Added{}, mapErr(err)
	}
	l.awaitMeta(infoHash)
	return Added{InfoHash: infoHash, Name: name}, nil
}

// AddTorrentFile adds a torrent from the contents of a .torrent file.
func (l *Library) AddTorrentFile(data []byte) (Added, error) {
	meta, err := l.engine.AddTorrentFile(data)
	if err != nil {
		return Added{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := l.store.AddTorrent(store.Torrent{InfoHash: meta.InfoHash, Name: meta.Name, AddedAt: now()}); err != nil {
		return Added{}, mapErr(err)
	}
	if err := l.adopt(meta); err != nil {
		return Added{}, mapErr(err)
	}
	return Added{InfoHash: meta.InfoHash, Name: meta.Name, Ready: true}, nil
}

// awaitMeta waits in the background for a magnet's metadata, then turns its
// video files into library items.
func (l *Library) awaitMeta(infoHash string) {
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		meta, err := l.engine.WaitMeta(l.ctx, infoHash)
		if err != nil {
			return // removed or shutting down
		}
		if err := l.adopt(meta); err != nil {
			l.log.Error("could not store torrent metadata", "infoHash", infoHash, "error", err)
			return
		}
		l.log.Info("metadata fetched", "infoHash", infoHash, "name", meta.Name)
	}()
}

// adopt stores a torrent's metadata and creates items for its video files.
func (l *Library) adopt(meta engine.Meta) error {
	if err := l.store.SetTorrentMeta(meta.InfoHash, meta.Name, meta.TorrentFile); err != nil {
		return err
	}
	if err := l.store.AddItems(itemsFor(meta, now(), l.knownShow), metadata.Normalize); err != nil {
		return err
	}
	if err := l.store.SetParsed(meta.InfoHash, parserVersion); err != nil {
		return err
	}
	l.meta.Wake()
	return nil
}

// knownShow reports whether the library has a show of the given name.
func (l *Library) knownShow(name string) bool {
	ok, err := l.store.HasTitle(store.Show, metadata.Normalize(name))
	return err == nil && ok
}

// itemsFor picks the files of a torrent that belong in the library: videos,
// minus small "sample" clips that sit next to a full-length file. The files
// are parsed together (see parseFiles).
func itemsFor(meta engine.Meta, addedAt int64, knownShow func(string) bool) []store.Item {
	var largest int64
	for _, f := range meta.Files {
		if f.Video && f.Size > largest {
			largest = f.Size
		}
	}
	var files []engine.File
	for _, f := range meta.Files {
		if !f.Video {
			continue
		}
		if strings.Contains(strings.ToLower(f.Path), "sample") && f.Size < largest/4 {
			continue
		}
		files = append(files, f)
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	parsed := parseFiles(paths, meta.Name, knownShow)
	items := make([]store.Item, 0, len(files))
	for i, f := range files {
		p := parsed[i]
		items = append(items, store.Item{
			InfoHash: meta.InfoHash, FileIndex: f.Index, Path: f.Path, Size: f.Size,
			Title: p.Title, Year: p.Year, Kind: p.Kind, Season: p.Season, Episode: p.Episode,
			EpisodeEnd: p.EpisodeEnd, AddedAt: addedAt,
		})
	}
	return items
}

// Snapshot returns every item with live download state, and the torrents
// still waiting for metadata.
func (l *Library) Snapshot() ([]Item, []Pending, error) {
	stored, err := l.store.Items()
	if err != nil {
		return nil, nil, mapErr(err)
	}
	torrents, err := l.store.Torrents()
	if err != nil {
		return nil, nil, mapErr(err)
	}
	stats := l.engine.Stats()

	next := nextEpisodes(stored)
	items := make([]Item, 0, len(stored))
	for _, it := range stored {
		items = append(items, withStats(it, stats, next))
	}
	pending := []Pending{}
	for _, t := range torrents {
		if t.MetaInfo == nil {
			pending = append(pending, Pending{
				InfoHash: t.InfoHash, Name: t.Name, Peers: stats[t.InfoHash].Peers, AddedAt: t.AddedAt,
			})
		}
	}
	return items, pending, nil
}

// Item returns one item with live download state.
func (l *Library) Item(id int64) (Item, error) {
	it, err := l.store.Item(id)
	if err != nil {
		return Item{}, mapErr(err)
	}
	all, err := l.store.Items()
	if err != nil {
		return Item{}, mapErr(err)
	}
	return withStats(it, l.engine.Stats(), nextEpisodes(all)), nil
}

func withStats(it store.Item, stats map[string]engine.Stats, next map[int64]int64) Item {
	out := Item{Item: it, Next: next[it.ID]}
	if s, ok := stats[it.InfoHash]; ok {
		out.Peers = s.Peers
		if it.FileIndex < len(s.FileCompleted) {
			out.Cached = s.FileCompleted[it.FileIndex]
		}
	}
	return out
}

// ItemPatch holds the item fields a user may change; nil leaves one as it is.
type ItemPatch struct {
	Title  *string
	Pinned *bool
	// EpisodeOf makes the item an episode of a show in the library.
	EpisodeOf *EpisodeOf
}

// The highest season and episode a file can be placed at.
const (
	maxSeason  = 999
	maxEpisode = 9999
)

// EpisodeOf places a file in a show: TitleID is the show's title, Season
// may be 0 for specials, and Episode starts at 1.
type EpisodeOf struct {
	TitleID         int64
	Season, Episode int
}

// UpdateItem changes whether an item is kept, renames it, or makes it an
// episode of a show. A file's name says which title it belongs to, so a
// renamed item moves to the title of that name (and its year, for a movie),
// which is created and looked up when there is none; the title it leaves is
// deleted when it was its last item. The same goes for the title an item
// leaves for a show.
func (l *Library) UpdateItem(id int64, patch ItemPatch) (Item, error) {
	if patch.Title != nil && patch.EpisodeOf != nil {
		return Item{}, fmt.Errorf("%w: rename a file or make it an episode, not both", ErrInvalid)
	}
	if e := patch.EpisodeOf; e != nil {
		if e.Season < 0 || e.Season > maxSeason || e.Episode < 1 || e.Episode > maxEpisode {
			return Item{}, fmt.Errorf("%w: season must be from 0 to %d and episode from 1 to %d", ErrInvalid, maxSeason, maxEpisode)
		}
		show, err := l.store.Title(e.TitleID)
		if err != nil {
			return Item{}, mapErr(err)
		}
		if show.Kind != store.Show {
			return Item{}, fmt.Errorf("%w: %q is not a show", ErrInvalid, show.Title)
		}
		gone, err := l.store.SetEpisode(id, e.TitleID, e.Season, e.Episode, now())
		if err != nil {
			return Item{}, mapErr(err)
		}
		l.meta.Forget(gone...)
		l.meta.Wake()
	}
	if patch.Title != nil {
		title := strings.TrimSpace(*patch.Title)
		if title == "" {
			return Item{}, fmt.Errorf("%w: title cannot be empty", ErrInvalid)
		}
		gone, err := l.store.RetitleItem(id, title, metadata.Normalize, now())
		if err != nil {
			return Item{}, mapErr(err)
		}
		l.meta.Forget(gone...)
		l.meta.Wake()
	}
	if patch.Pinned != nil {
		if err := l.store.SetPinned(id, *patch.Pinned); err != nil {
			return Item{}, mapErr(err)
		}
	}
	return l.Item(id)
}

// DeleteItem removes an item. When it was the last item of its torrent, the
// torrent and its cached data are removed too, and when it was the last of
// its title, the title and its images.
func (l *Library) DeleteItem(id int64) error {
	infoHash, remaining, gone, err := l.store.DeleteItem(id)
	if err != nil {
		return mapErr(err)
	}
	l.removeThumb(id)
	l.forgetMedia(id)
	l.meta.Forget(gone...)
	if remaining == 0 {
		return l.DeleteTorrent(infoHash)
	}
	return nil
}

// DeleteTitle removes a title with all its items: each torrent left without
// items goes with its cached data (see DeleteItem), and the title goes with
// its last item.
func (l *Library) DeleteTitle(id int64) error {
	if _, err := l.store.Title(id); err != nil {
		return mapErr(err)
	}
	items, err := l.store.Items()
	if err != nil {
		return mapErr(err)
	}
	for _, it := range items {
		if it.TitleID != id {
			continue
		}
		if err := l.DeleteItem(it.ID); err != nil && !errors.Is(err, ErrNotFound) {
			return mapErr(err)
		}
	}
	return nil
}

// DeleteTorrent removes a torrent, its items and its cached data, and the
// titles left without items.
func (l *Library) DeleteTorrent(infoHash string) error {
	items, err := l.store.Items()
	if err != nil {
		return mapErr(err)
	}
	gone, err := l.store.DeleteTorrent(infoHash)
	if err != nil {
		return mapErr(err)
	}
	l.meta.Forget(gone...)
	for _, it := range items {
		if it.InfoHash == infoHash {
			l.removeThumb(it.ID)
			l.forgetMedia(it.ID)
		}
	}
	if err := l.engine.Purge(infoHash); err != nil && !errors.Is(err, engine.ErrNotFound) {
		return mapErr(err)
	}
	return nil
}

// Titles returns every title with its counts.
func (l *Library) Titles() ([]Title, error) {
	titles, err := l.store.Titles()
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]Title, 0, len(titles))
	for _, t := range titles {
		out = append(out, toTitle(t))
	}
	return out, nil
}

// Title returns one title in full.
func (l *Library) Title(id int64) (TitleDetail, error) {
	t, err := l.store.Title(id)
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	d := TitleDetail{Title: toTitle(t), Items: []Item{}}
	if d.Cast, err = l.store.Credits(id); err != nil {
		return TitleDetail{}, mapErr(err)
	}
	episodes, err := l.store.Episodes(id)
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	items, err := l.store.Items()
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	stats := l.engine.Stats()
	next := nextEpisodes(items)
	for _, it := range items {
		if it.TitleID == id {
			d.Items = append(d.Items, withStats(it, stats, next))
		}
	}
	if t.Kind == store.Show {
		d.Seasons = seasons(episodes, d.Items)
	}
	return d, nil
}

// UpdateTitle corrects a title's name and year, which drops its match so it
// is looked up again under the new name. What the patch leaves out keeps
// its value. When a title of that name and year already exists, the two
// are merged. It returns the title the items now belong to.
func (l *Library) UpdateTitle(id int64, patch TitlePatch) (TitleDetail, error) {
	cur, err := l.store.Title(id)
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	name, year := cur.LocalTitle, cur.LocalYear
	if patch.Title != nil {
		name = *patch.Title
	}
	if patch.SetYear {
		year = patch.Year
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return TitleDetail{}, fmt.Errorf("%w: title cannot be empty", ErrInvalid)
	}
	if year != nil && (*year < 1870 || *year > 2200) {
		return TitleDetail{}, fmt.Errorf("%w: year must be from 1870 to 2200", ErrInvalid)
	}
	target, err := l.store.RenameTitle(id, name, metadata.Normalize(name), year, now())
	if err != nil {
		return TitleDetail{}, mapErr(err)
	}
	// Either the title is gone (merged) or its metadata was dropped: its
	// images are no longer used.
	l.meta.Forget(id)
	l.meta.Wake()
	return l.Title(target)
}

// Stream is a seekable reader over one file of a torrent. Close it when
// done.
type Stream struct {
	io.ReadSeekCloser
	// Name is the file's path in the torrent.
	Name string
	Size int64
}

// Open returns a stream over one file. Its reads wait for the pieces under
// the read position, and end when ctx is done; the torrent is loaded into
// the engine first if it was evicted or has not been used since startup.
//
// With cached, the stream reads only what is downloaded already and never
// asks peers: a read that reaches the rest fails. It does not load an
// unloaded torrent, and ctx is not used.
func (l *Library) Open(ctx context.Context, infoHash string, index int, cached bool) (*Stream, error) {
	var s *engine.Stream
	var err error
	if cached {
		s, err = l.engine.OpenCached(infoHash, index)
	} else {
		s, err = l.open(ctx, infoHash, index)
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return &Stream{ReadSeekCloser: s, Name: s.Name, Size: s.Size}, nil
}

// open opens a file for Open, loading its torrent into the engine first
// when need be.
func (l *Library) open(ctx context.Context, infoHash string, index int) (*engine.Stream, error) {
	if !l.engine.Loaded(infoHash) {
		t, err := l.store.Torrent(infoHash)
		if err != nil {
			return nil, err
		}
		if t.MetaInfo == nil {
			return nil, engine.ErrNotReady
		}
		if _, err := l.engine.AddTorrentFile(t.MetaInfo); err != nil {
			return nil, err
		}
	}
	return l.engine.Open(ctx, infoHash, index)
}

// SetProgress records how far an item has been watched.
func (l *Library) SetProgress(id int64, position, duration float64) error {
	if !(duration > 0) || position < 0 || position > duration+1 {
		return fmt.Errorf("%w: position and duration must be positive numbers", ErrInvalid)
	}
	it, err := l.store.Item(id)
	if err != nil {
		return mapErr(err)
	}
	err = l.store.SetProgress(id, store.Progress{Position: position, Duration: duration, UpdatedAt: now()})
	if err != nil {
		return mapErr(err)
	}
	if it.ThumbAt == 0 && position >= min(thumbAfter, duration/2) {
		l.makeThumb(it, position)
	}
	return nil
}

// ThumbPath returns the thumbnail file for an item, if one has been made.
func (l *Library) ThumbPath(id int64) (string, error) {
	it, err := l.store.Item(id)
	if err != nil {
		return "", mapErr(err)
	}
	if it.ThumbAt == 0 {
		return "", ErrNotFound
	}
	return l.thumbFile(id), nil
}

func (l *Library) thumbFile(id int64) string {
	return filepath.Join(l.thumbDir, strconv.FormatInt(id, 10)+".jpg")
}

func (l *Library) removeThumb(id int64) {
	_ = os.Remove(l.thumbFile(id))
}

// makeThumb grabs one frame at the given position in the background. The
// viewer has just watched that part, so its data is already in the cache.
func (l *Library) makeThumb(it store.Item, position float64) {
	l.mu.Lock()
	base := l.loopback
	busy := l.thumbing[it.ID]
	ok := l.tools.ThumbnailsAvailable()
	if ok && base != "" && !busy {
		l.thumbing[it.ID] = true
	}
	l.mu.Unlock()
	if !ok || base == "" || busy {
		return
	}

	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		defer func() {
			l.mu.Lock()
			delete(l.thumbing, it.ID)
			l.mu.Unlock()
		}()
		src := fmt.Sprintf("%s/stream/%s/%d", base, it.InfoHash, it.FileIndex)
		if err := l.tools.Thumbnail(l.ctx, src, position, l.thumbFile(it.ID)); err != nil {
			l.log.Warn("thumbnail failed", "item", it.ID, "error", err)
			return
		}
		if err := l.store.SetThumb(it.ID, now()); err != nil {
			l.log.Warn("thumbnail not recorded", "item", it.ID, "error", err)
		}
	}()
}

// CacheLimit returns the cache size limit in bytes.
func (l *Library) CacheLimit() int64 {
	return int64(settings.Get(l.settings, settings.CacheLimitGB) * float64(bytesPerGB))
}

// bytesPerGB is the unit of the cache limit setting; tests shrink it.
var bytesPerGB int64 = 1 << 30

// Status summarises cache use.
func (l *Library) Status() Status {
	var used int64
	for _, s := range l.engine.Stats() {
		used += s.Completed
	}
	l.mu.Lock()
	notice := l.notice
	l.mu.Unlock()
	return Status{CacheUsed: used, CacheLimit: l.CacheLimit(), FFmpeg: l.tools.ThumbnailsAvailable(), Media: l.tools.Available(), Offline: l.offline, Notice: notice}
}

// Evict brings the cache back under its limit by deleting the data of the
// least recently watched torrents. Torrents with a kept item, an open stream
// or recent playback are left alone. Evicted items stay in the library and
// download again when played. It returns the info hashes it evicted.
func (l *Library) Evict() []string {
	l.evictMu.Lock()
	defer l.evictMu.Unlock()

	limit := l.CacheLimit()
	stats := l.engine.Stats()
	var used int64
	for _, s := range stats {
		used += s.Completed
	}
	if used <= limit {
		return nil
	}

	items, err := l.store.Items()
	if err != nil {
		l.log.Error("eviction: read items", "error", err)
		return nil
	}
	torrents, err := l.store.Torrents()
	if err != nil {
		l.log.Error("eviction: read torrents", "error", err)
		return nil
	}

	type candidate struct {
		infoHash    string
		size        int64
		lastWatched int64
	}
	pinned := map[string]bool{}
	lastWatched := map[string]int64{}
	for _, t := range torrents {
		lastWatched[t.InfoHash] = t.AddedAt
	}
	for _, it := range items {
		if it.Pinned {
			pinned[it.InfoHash] = true
		}
		if it.Progress != nil && it.Progress.UpdatedAt > lastWatched[it.InfoHash] {
			lastWatched[it.InfoHash] = it.Progress.UpdatedAt
		}
	}

	cutoff := timeNow().Add(-recentlyWatched).Unix()
	var candidates []candidate
	for infoHash, s := range stats {
		watched, known := lastWatched[infoHash]
		if !known || s.Completed == 0 || pinned[infoHash] || l.engine.Streaming(infoHash) {
			continue
		}
		if watched > cutoff && hasProgress(items, infoHash) {
			continue
		}
		candidates = append(candidates, candidate{infoHash, s.Completed, watched})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].lastWatched != candidates[j].lastWatched {
			return candidates[i].lastWatched < candidates[j].lastWatched
		}
		return candidates[i].infoHash < candidates[j].infoHash
	})

	var evicted []string
	for _, c := range candidates {
		if used <= limit {
			break
		}
		if err := l.engine.Purge(c.infoHash); err != nil {
			l.log.Error("eviction failed", "infoHash", c.infoHash, "error", err)
			continue
		}
		used -= c.size
		evicted = append(evicted, c.infoHash)
		for _, it := range items {
			if it.InfoHash == c.infoHash {
				l.removePreviews(it.ID)
			}
		}
		l.log.Info("evicted from cache", "infoHash", c.infoHash, "bytes", c.size)
	}
	return evicted
}

func hasProgress(items []store.Item, infoHash string) bool {
	for _, it := range items {
		if it.InfoHash == infoHash && it.Progress != nil {
			return true
		}
	}
	return false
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

// ImagePath returns the file of one of a title's images: its poster or
// backdrop, the still of episode b of season a, or the photo of cast member a.
func (l *Library) ImagePath(titleID int64, role string, a, b int) (string, error) {
	var path string
	switch role {
	case metadata.Poster, metadata.Backdrop:
		t, err := l.store.Title(titleID)
		if err != nil {
			return "", mapErr(err)
		}
		path = t.Poster
		if role == metadata.Backdrop {
			path = t.Backdrop
		}
	case metadata.Still:
		eps, err := l.store.Episodes(titleID)
		if err != nil {
			return "", mapErr(err)
		}
		for _, e := range eps {
			if e.Season == a && e.Episode == b {
				path = e.Still
			}
		}
	case metadata.Profile:
		cast, err := l.store.Credits(titleID)
		if err != nil {
			return "", mapErr(err)
		}
		for _, c := range cast {
			if c.Position == a {
				path = c.Photo
			}
		}
	}
	if path == "" {
		return "", ErrNotFound
	}
	file, err := l.meta.ImageFile(titleID, role, path)
	if err != nil {
		return "", ErrNotFound
	}
	return file, nil
}
