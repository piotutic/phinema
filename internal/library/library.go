// Package library is the heart of Phinema: it keeps the catalogue of items in
// the database in step with the torrent engine, tracks watch progress, makes
// thumbnails and keeps the cache under its size limit.
package library

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/store"
)

// ErrNotFound is returned when an item or torrent does not exist.
var ErrNotFound = errors.New("not found")

// ErrInvalid wraps problems with what the caller sent.
var ErrInvalid = errors.New("invalid request")

const (
	settingCacheLimit = "cache_limit_bytes"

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
	// ThumbDir is where thumbnails are written.
	ThumbDir string
	// DefaultCacheLimit applies until the user stores a limit of their own.
	DefaultCacheLimit int64
	// FFmpeg is the path to ffmpeg, or "" when it is not installed.
	FFmpeg string
	// Offline says the engine was started without DHT and trackers, so the
	// UI can explain why ordinary torrents find no peers.
	Offline bool
	Logger  *slog.Logger
}

// Library ties the store and the engine together.
type Library struct {
	store    *store.Store
	engine   *engine.Engine
	thumbDir string
	defLimit int64
	ffmpeg   string
	offline  bool
	log      *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	loopback string         // base URL ffmpeg reads streams from
	thumbing map[int64]bool // thumbnails being made
	evictMu  sync.Mutex
}

// Item is a library item with its live download state.
type Item struct {
	store.Item
	Cached int64
	Peers  int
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
	Offline    bool
}

// New builds a Library. Call Start to restore torrents and begin background work.
func New(opts Options) *Library {
	ctx, cancel := context.WithCancel(context.Background())
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Library{
		store:    opts.Store,
		engine:   opts.Engine,
		thumbDir: opts.ThumbDir,
		defLimit: opts.DefaultCacheLimit,
		ffmpeg:   opts.FFmpeg,
		offline:  opts.Offline,
		log:      log,
		ctx:      ctx,
		cancel:   cancel,
		thumbing: map[int64]bool{},
	}
}

// SetLoopback tells the library the base URL of this server's own stream
// endpoint (for example "http://127.0.0.1:8080"), which ffmpeg reads from.
func (l *Library) SetLoopback(base string) {
	l.mu.Lock()
	l.loopback = strings.TrimRight(base, "/")
	l.mu.Unlock()
}

// Start reloads known torrents into the engine and starts the eviction loop.
// Torrents with data on disk are loaded so they keep seeding; ones that were
// evicted stay unloaded until they are played again.
func (l *Library) Start() error {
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
			return Added{}, err
		}
		return Added{InfoHash: infoHash, Name: existing.Name, Ready: true}, nil
	}
	err = l.store.AddTorrent(store.Torrent{
		InfoHash: infoHash, Name: name, Magnet: strings.TrimSpace(uri), AddedAt: now(),
	})
	if err != nil {
		return Added{}, err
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
		return Added{}, err
	}
	if err := l.adopt(meta); err != nil {
		return Added{}, err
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
	return l.store.AddItems(itemsFor(meta, now()))
}

// itemsFor picks the files of a torrent that belong in the library: videos,
// minus small "sample" clips that sit next to a full-length file.
func itemsFor(meta engine.Meta, addedAt int64) []store.Item {
	var largest int64
	for _, f := range meta.Files {
		if f.Video && f.Size > largest {
			largest = f.Size
		}
	}
	var items []store.Item
	for _, f := range meta.Files {
		if !f.Video {
			continue
		}
		if strings.Contains(strings.ToLower(f.Path), "sample") && f.Size < largest/4 {
			continue
		}
		p := ParseName(f.Path, meta.Name)
		items = append(items, store.Item{
			InfoHash: meta.InfoHash, FileIndex: f.Index, Path: f.Path, Size: f.Size,
			Title: p.Title, Year: p.Year, Kind: p.Kind, Season: p.Season, Episode: p.Episode,
			AddedAt: addedAt,
		})
	}
	return items
}

// Snapshot returns every item with live download state, and the torrents
// still waiting for metadata.
func (l *Library) Snapshot() ([]Item, []Pending, error) {
	stored, err := l.store.Items()
	if err != nil {
		return nil, nil, err
	}
	torrents, err := l.store.Torrents()
	if err != nil {
		return nil, nil, err
	}
	stats := l.engine.Stats()

	items := make([]Item, 0, len(stored))
	for _, it := range stored {
		items = append(items, withStats(it, stats))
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
	return withStats(it, l.engine.Stats()), nil
}

func withStats(it store.Item, stats map[string]engine.Stats) Item {
	out := Item{Item: it}
	if s, ok := stats[it.InfoHash]; ok {
		out.Peers = s.Peers
		if it.FileIndex < len(s.FileCompleted) {
			out.Cached = s.FileCompleted[it.FileIndex]
		}
	}
	return out
}

// UpdateItem renames an item or changes whether it is kept.
func (l *Library) UpdateItem(id int64, patch store.ItemPatch) (Item, error) {
	if patch.Title != nil {
		title := strings.TrimSpace(*patch.Title)
		if title == "" {
			return Item{}, fmt.Errorf("%w: title cannot be empty", ErrInvalid)
		}
		patch.Title = &title
	}
	if err := l.store.UpdateItem(id, patch); err != nil {
		return Item{}, mapErr(err)
	}
	return l.Item(id)
}

// DeleteItem removes an item. When it was the last item of its torrent, the
// torrent and its cached data are removed too.
func (l *Library) DeleteItem(id int64) error {
	infoHash, remaining, err := l.store.DeleteItem(id)
	if err != nil {
		return mapErr(err)
	}
	l.removeThumb(id)
	if remaining == 0 {
		return l.DeleteTorrent(infoHash)
	}
	return nil
}

// DeleteTorrent removes a torrent, its items and its cached data.
func (l *Library) DeleteTorrent(infoHash string) error {
	items, err := l.store.Items()
	if err != nil {
		return err
	}
	if err := l.store.DeleteTorrent(infoHash); err != nil {
		return mapErr(err)
	}
	for _, it := range items {
		if it.InfoHash == infoHash {
			l.removeThumb(it.ID)
		}
	}
	if err := l.engine.Purge(infoHash); err != nil && !errors.Is(err, engine.ErrNotFound) {
		return err
	}
	return nil
}

// Open returns a stream for one file, loading the torrent into the engine
// first if it was evicted or has not been used since startup.
func (l *Library) Open(ctx context.Context, infoHash string, index int) (*engine.Stream, error) {
	if !l.engine.Loaded(infoHash) {
		t, err := l.store.Torrent(infoHash)
		if err != nil {
			return nil, mapErr(err)
		}
		if t.MetaInfo == nil {
			return nil, engine.ErrNotReady
		}
		if _, err := l.engine.AddTorrentFile(t.MetaInfo); err != nil {
			return nil, err
		}
	}
	s, err := l.engine.Open(ctx, infoHash, index)
	if errors.Is(err, engine.ErrNotFound) {
		return nil, ErrNotFound
	}
	return s, err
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
	if l.ffmpeg != "" && base != "" && !busy {
		l.thumbing[it.ID] = true
	}
	l.mu.Unlock()
	if l.ffmpeg == "" || base == "" || busy {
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
		ctx, cancel := context.WithTimeout(l.ctx, time.Minute)
		defer cancel()

		out := l.thumbFile(it.ID)
		tmp := out + ".tmp.jpg"
		src := fmt.Sprintf("%s/stream/%s/%d", base, it.InfoHash, it.FileIndex)
		cmd := exec.CommandContext(ctx, l.ffmpeg,
			"-nostdin", "-loglevel", "error",
			"-ss", strconv.FormatFloat(position, 'f', 2, 64),
			"-i", src,
			"-frames:v", "1", "-vf", "scale=640:-2", "-q:v", "4",
			"-y", tmp)
		if msg, err := cmd.CombinedOutput(); err != nil {
			os.Remove(tmp)
			l.log.Warn("thumbnail failed", "item", it.ID, "error", err, "ffmpeg", strings.TrimSpace(string(msg)))
			return
		}
		if err := os.Rename(tmp, out); err != nil {
			os.Remove(tmp)
			l.log.Warn("thumbnail failed", "item", it.ID, "error", err)
			return
		}
		if err := l.store.SetThumb(it.ID, now()); err != nil {
			l.log.Warn("thumbnail not recorded", "item", it.ID, "error", err)
		}
	}()
}

// CacheLimit returns the cache size limit in bytes.
func (l *Library) CacheLimit() (int64, error) {
	v, ok, err := l.store.Setting(settingCacheLimit)
	if err != nil {
		return 0, err
	}
	if !ok {
		return l.defLimit, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return l.defLimit, nil
	}
	return n, nil
}

// SetCacheLimit stores the cache size limit and applies it straight away.
func (l *Library) SetCacheLimit(bytes int64) error {
	if bytes <= 0 {
		return fmt.Errorf("%w: cache limit must be greater than zero", ErrInvalid)
	}
	if err := l.store.SetSetting(settingCacheLimit, strconv.FormatInt(bytes, 10)); err != nil {
		return err
	}
	l.Evict()
	return nil
}

// Status summarises cache use.
func (l *Library) Status() (Status, error) {
	limit, err := l.CacheLimit()
	if err != nil {
		return Status{}, err
	}
	var used int64
	for _, s := range l.engine.Stats() {
		used += s.Completed
	}
	return Status{CacheUsed: used, CacheLimit: limit, FFmpeg: l.ffmpeg != "", Offline: l.offline}, nil
}

// Evict brings the cache back under its limit by deleting the data of the
// least recently watched torrents. Torrents with a kept item, an open stream
// or recent playback are left alone. Evicted items stay in the library and
// download again when played. It returns the info hashes it evicted.
func (l *Library) Evict() []string {
	l.evictMu.Lock()
	defer l.evictMu.Unlock()

	limit, err := l.CacheLimit()
	if err != nil {
		l.log.Error("eviction: read limit", "error", err)
		return nil
	}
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

func mapErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// timeNow is the clock; tests move it forward.
var timeNow = time.Now

func now() int64 {
	return timeNow().Unix()
}
