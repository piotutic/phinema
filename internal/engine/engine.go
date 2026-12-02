// Package engine wraps the torrent client: adding torrents, listing their
// files, and opening seekable readers that fetch pieces on demand.
package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"
)

// Config holds the settings the engine needs from the outside world.
type Config struct {
	// DataDir is where downloaded pieces are stored. Each torrent gets its own
	// directory named after its info hash, so its data can be removed alone.
	DataDir string
	// StateDir holds the record of which pieces are complete, so a restart
	// does not re-hash the cache. Empty keeps that record in memory only.
	StateDir string
	// Flat stores a torrent's files directly under DataDir instead of in a
	// per-torrent directory. Used to seed files that are already in place.
	Flat bool
	// ListenPort is the peer port. 0 picks a random free port.
	ListenPort int
	// Seed keeps uploading data that is already on disk.
	Seed bool
	// UploadRate and DownloadRate cap transfer speed in bytes per second;
	// 0 is unlimited. Change them later with SetUploadRate and
	// SetDownloadRate.
	UploadRate, DownloadRate int
	// Offline disables DHT, trackers, PEX, webseeds and port forwarding, so
	// the client only talks to peers it is handed directly. Used by tests and
	// local development.
	Offline bool
}

// ErrNotFound is returned when a torrent or file does not exist.
var ErrNotFound = errors.New("not found")

// ErrNotReady is returned when a torrent's metadata has not arrived yet.
var ErrNotReady = errors.New("torrent metadata not fetched yet")

// File describes one file inside a torrent.
type File struct {
	Index int
	Path  string
	Size  int64
	Video bool
}

// Meta is what becomes known about a torrent once its metadata has arrived.
type Meta struct {
	InfoHash string
	Name     string
	Files    []File
	// TorrentFile is the bencoded .torrent, enough to re-add the torrent
	// later without fetching metadata from peers again.
	TorrentFile []byte
}

// Stats is the live state of a loaded torrent.
type Stats struct {
	Ready     bool
	Peers     int
	Completed int64
	// FileCompleted is indexed by file index; empty until Ready.
	FileCompleted []int64
}

// Engine owns the torrent client.
type Engine struct {
	client     *torrent.Client
	storage    storage.ClientImplCloser
	completion storage.PieceCompletion
	dataDir    string
	flat       bool
	up, down   *rate.Limiter

	mu      sync.Mutex
	readers map[string]int // open streams per info hash
}

// New starts a torrent client.
func New(cfg Config) (*Engine, error) {
	var (
		completion storage.PieceCompletion
		err        error
	)
	if cfg.StateDir != "" {
		completion, err = storage.NewBoltPieceCompletion(cfg.StateDir)
		if err != nil {
			return nil, fmt.Errorf("open piece completion store: %w", err)
		}
	} else {
		completion = storage.NewMapPieceCompletion()
	}

	opts := storage.NewFileClientOpts{
		ClientBaseDir:   cfg.DataDir,
		PieceCompletion: completion,
		// Whole files, not ".part" files: partially downloaded files are the
		// normal state of a streaming cache.
		UsePartFiles: g.Some(false),
		// Plain file IO. Cache data is deleted on eviction and may sit on
		// network mounts, both of which are hazardous with memory mapping.
		DisableMmap: true,
	}
	if !cfg.Flat {
		opts.TorrentDirMaker = func(baseDir string, _ *metainfo.Info, ih metainfo.Hash) string {
			return filepath.Join(baseDir, ih.HexString())
		}
	}
	store := storage.NewFileOpts(opts)

	cc := torrent.NewDefaultClientConfig()
	cc.DataDir = cfg.DataDir
	cc.DefaultStorage = store
	cc.ListenPort = cfg.ListenPort
	cc.Seed = cfg.Seed
	cc.NoUpload = !cfg.Seed
	// The client only lets limiters it was given at the start be adjusted
	// later, so both always exist and "unlimited" is an infinite rate.
	up, down := newLimiter(cfg.UploadRate), newLimiter(cfg.DownloadRate)
	cc.UploadRateLimiter = up
	cc.DownloadRateLimiter = down
	if cfg.Offline {
		cc.NoDHT = true
		cc.DisableTrackers = true
		cc.DisablePEX = true
		cc.DisableWebseeds = true
		cc.DisableWebtorrent = true
		cc.NoDefaultPortForwarding = true
		cc.DisableIPv6 = true
		cc.ListenHost = func(string) string { return "127.0.0.1" }
	}
	client, err := torrent.NewClient(cc)
	if err != nil {
		store.Close()
		return nil, fmt.Errorf("start torrent client: %w", err)
	}
	return &Engine{
		client:     client,
		storage:    store,
		completion: completion,
		dataDir:    cfg.DataDir,
		flat:       cfg.Flat,
		up:         up,
		down:       down,
		readers:    map[string]int{},
	}, nil
}

// rateBurst is the token bucket size of both rate limiters. The client
// requires it to hold a whole upload chunk, and truncates each read from a
// peer to it, so a small burst would stall downloads in tiny reads. Peer
// requests are capped at 1 MiB (the client's MaxAllocPeerRequestDataPerConn),
// so a fixed 1 MiB fits every chunk, whatever the limit is changed to.
const rateBurst = 1 << 20

func newLimiter(bytesPerSec int) *rate.Limiter {
	l := rate.NewLimiter(rate.Inf, rateBurst)
	setRate(l, bytesPerSec)
	return l
}

func setRate(l *rate.Limiter, bytesPerSec int) {
	if bytesPerSec <= 0 {
		l.SetLimit(rate.Inf)
	} else {
		l.SetLimit(rate.Limit(bytesPerSec))
	}
}

// SetUploadRate changes the upload cap in bytes per second; 0 is unlimited.
func (e *Engine) SetUploadRate(bytesPerSec int) {
	setRate(e.up, bytesPerSec)
}

// SetDownloadRate changes the download cap in bytes per second; 0 is
// unlimited.
func (e *Engine) SetDownloadRate(bytesPerSec int) {
	setRate(e.down, bytesPerSec)
}

// Close stops the client and releases its storage.
func (e *Engine) Close() {
	e.client.Close()
	e.storage.Close()
}

// Client exposes the underlying client. Tests use it to wire peers together.
func (e *Engine) Client() *torrent.Client {
	return e.client
}

// AddMagnet loads a magnet link and returns its info hash and display name.
// It returns immediately; use WaitMeta to learn when metadata has arrived.
func (e *Engine) AddMagnet(uri string) (infoHash, name string, err error) {
	uri = strings.TrimSpace(uri)
	if !strings.HasPrefix(uri, "magnet:") {
		return "", "", errors.New("not a magnet link")
	}
	// The client panics on a magnet that carries no info hash, so check first.
	m, err := metainfo.ParseMagnetV2Uri(uri)
	if err != nil {
		return "", "", fmt.Errorf("invalid magnet link: %w", err)
	}
	if !m.InfoHash.Ok && !m.V2InfoHash.Ok {
		return "", "", errors.New("magnet link has no info hash")
	}
	t, err := e.client.AddMagnet(uri)
	if err != nil {
		return "", "", fmt.Errorf("add magnet: %w", err)
	}
	return t.InfoHash().HexString(), t.Name(), nil
}

// AddTorrentFile loads a torrent from the contents of a .torrent file. Its
// metadata is known at once.
func (e *Engine) AddTorrentFile(data []byte) (Meta, error) {
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		return Meta{}, fmt.Errorf("read torrent file: %w", err)
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return Meta{}, fmt.Errorf("read torrent file: %w", err)
	}
	if info.PieceLength <= 0 || info.Name == "" {
		return Meta{}, errors.New("torrent file has no usable info section")
	}
	t, err := e.client.AddTorrent(mi)
	if err != nil {
		return Meta{}, fmt.Errorf("add torrent: %w", err)
	}
	return describe(t)
}

// WaitMeta blocks until the torrent's metadata has been fetched, the torrent
// is dropped, or ctx ends.
func (e *Engine) WaitMeta(ctx context.Context, infoHash string) (Meta, error) {
	t, err := e.lookup(infoHash)
	if err != nil {
		return Meta{}, err
	}
	select {
	case <-t.GotInfo():
		return describe(t)
	case <-t.Closed():
		return Meta{}, ErrNotFound
	case <-ctx.Done():
		return Meta{}, ctx.Err()
	}
}

// Loaded reports whether the torrent is currently in the client.
func (e *Engine) Loaded(infoHash string) bool {
	_, err := e.lookup(infoHash)
	return err == nil
}

// Stats returns the live state of every loaded torrent, keyed by info hash.
func (e *Engine) Stats() map[string]Stats {
	out := map[string]Stats{}
	for _, t := range e.client.Torrents() {
		s := Stats{Peers: t.Stats().ActivePeers}
		if t.Info() != nil {
			s.Ready = true
			s.Completed = t.BytesCompleted()
			files := t.Files()
			s.FileCompleted = make([]int64, len(files))
			for i, f := range files {
				s.FileCompleted[i] = f.BytesCompleted()
			}
		}
		out[t.InfoHash().HexString()] = s
	}
	return out
}

// Streaming reports whether any reader is open on the torrent.
func (e *Engine) Streaming(infoHash string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.readers[infoHash] > 0
}

// HasData reports whether the torrent has a data directory on disk.
func (e *Engine) HasData(infoHash string) bool {
	if e.flat {
		return false
	}
	_, err := os.Stat(e.torrentDir(infoHash))
	return err == nil
}

// Purge unloads a torrent and deletes its downloaded data and completion
// records. The torrent can be loaded again later and starts from nothing.
func (e *Engine) Purge(infoHash string) error {
	var h metainfo.Hash
	if err := h.FromHexString(infoHash); err != nil {
		return ErrNotFound
	}
	pieces := 0
	if t, ok := e.client.Torrent(h); ok {
		if info := t.Info(); info != nil {
			pieces = info.NumPieces()
		}
		t.Drop()
	}
	if e.flat {
		return errors.New("refusing to delete data in a flat data directory")
	}
	if err := os.RemoveAll(e.torrentDir(infoHash)); err != nil {
		return fmt.Errorf("delete torrent data: %w", err)
	}
	if d, ok := e.completion.(storage.PieceCompletionTorrentDeleter); ok {
		return d.DeleteTorrent(h)
	}
	for i := 0; i < pieces; i++ {
		if err := e.completion.Set(metainfo.PieceKey{InfoHash: h, Index: i}, g.None[bool]()); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) torrentDir(infoHash string) string {
	return filepath.Join(e.dataDir, infoHash)
}

// Stream is a seekable reader over one file of a torrent. Reads block until
// the pieces under the read position have been downloaded.
type Stream struct {
	io.ReadSeeker
	Name string
	Size int64

	close func() error
}

// Close releases the reader.
func (s *Stream) Close() error {
	return s.close()
}

// readahead is how far past the read position the engine keeps fetching.
const readahead = 32 << 20

// Open returns a reader for one file. Only the pieces the reader touches (plus
// readahead) are downloaded; other files in the torrent are not fetched. Reads
// are cancelled when ctx is done.
func (e *Engine) Open(ctx context.Context, infoHash string, index int) (*Stream, error) {
	t, err := e.lookup(infoHash)
	if err != nil {
		return nil, err
	}
	if t.Info() == nil {
		return nil, ErrNotReady
	}
	files := t.Files()
	if index < 0 || index >= len(files) {
		return nil, ErrNotFound
	}
	f := files[index]
	r := f.NewReader()
	r.SetContext(ctx)
	r.SetResponsive()
	r.SetReadahead(readahead)

	e.mu.Lock()
	e.readers[infoHash]++
	e.mu.Unlock()

	var once sync.Once
	return &Stream{
		ReadSeeker: r,
		Name:       path.Base(f.DisplayPath()),
		Size:       f.Length(),
		close: func() (err error) {
			once.Do(func() {
				err = r.Close()
				e.mu.Lock()
				if e.readers[infoHash]--; e.readers[infoHash] <= 0 {
					delete(e.readers, infoHash)
				}
				e.mu.Unlock()
			})
			return err
		},
	}, nil
}

func (e *Engine) lookup(infoHash string) (*torrent.Torrent, error) {
	var h metainfo.Hash
	if err := h.FromHexString(infoHash); err != nil {
		return nil, ErrNotFound
	}
	t, ok := e.client.Torrent(h)
	if !ok {
		return nil, ErrNotFound
	}
	return t, nil
}

func describe(t *torrent.Torrent) (Meta, error) {
	if t.Info() == nil {
		return Meta{}, ErrNotReady
	}
	mi := t.Metainfo()
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		return Meta{}, fmt.Errorf("encode torrent file: %w", err)
	}
	m := Meta{
		InfoHash:    t.InfoHash().HexString(),
		Name:        t.Name(),
		TorrentFile: buf.Bytes(),
	}
	for i, f := range t.Files() {
		m.Files = append(m.Files, File{
			Index: i,
			Path:  f.DisplayPath(),
			Size:  f.Length(),
			Video: isVideo(f.DisplayPath()),
		})
	}
	return m, nil
}

var videoExts = map[string]bool{
	".mp4": true, ".m4v": true, ".mkv": true, ".webm": true, ".mov": true,
	".avi": true, ".ts": true, ".m2ts": true, ".mpg": true, ".mpeg": true,
	".wmv": true, ".flv": true, ".ogv": true,
}

func isVideo(name string) bool {
	return videoExts[strings.ToLower(path.Ext(name))]
}
