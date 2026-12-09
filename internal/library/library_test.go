package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
	"github.com/piotutic/phinema/internal/testutil"
)

// stack is a library with its own store and engine under one data directory.
type stack struct {
	lib      *Library
	engine   *engine.Engine
	store    *store.Store
	settings *settings.Settings
	root     string
}

func open(t *testing.T, root string) *stack {
	t.Helper()
	dbDir := filepath.Join(root, "db")
	cacheDir := filepath.Join(root, "cache")
	for _, d := range []string{dbDir, cacheDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(filepath.Join(dbDir, "phinema.db"))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(engine.Config{DataDir: cacheDir, StateDir: dbDir, Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := settings.New(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Load(db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	// Warming downloads in the background whenever it likes, which the
	// tests of what is on disk cannot have; the warming tests turn it on.
	if err := cfg.Update(map[string]json.RawMessage{"cache.preload": json.RawMessage("0")}); err != nil {
		t.Fatal(err)
	}
	// No TMDB key is set, so metadata makes no requests.
	meta := metadata.New(metadata.Options{Store: db, Settings: cfg, Dir: filepath.Join(dbDir, "metadata")})
	lib := New(Options{Store: db, Engine: eng, Metadata: meta, ThumbDir: dbDir, MediaDir: filepath.Join(dbDir, "media"), Settings: cfg})
	if err := lib.Start(); err != nil {
		t.Fatal(err)
	}
	s := &stack{lib: lib, engine: eng, store: db, settings: cfg, root: root}
	t.Cleanup(s.close)
	return s
}

func (s *stack) close() {
	if s.lib == nil {
		return
	}
	s.lib.Close()
	s.engine.Close()
	s.store.Close()
	s.lib = nil
}

func (s *stack) cacheDir(infoHash string) string {
	return filepath.Join(s.root, "cache", infoHash)
}

// readAll streams one file to the end through the library.
func (s *stack) readAll(t *testing.T, seed *testutil.Seeded, index int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := s.lib.Open(ctx, seed.Meta.InfoHash, index, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if !seed.Connect(s.engine) {
		t.Fatal("torrent not loaded after Open")
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (s *stack) items(t *testing.T) []Item {
	t.Helper()
	items, _, err := s.lib.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func TestTorrentFileBecomesItems(t *testing.T) {
	seed := testutil.Seed(t, "Pioneer.One.S01.720p", map[string][]byte{
		"Pioneer.One.S01E01.720p.mp4": testutil.RandomBytes(1, 900_000),
		"Pioneer.One.S01E02.720p.mp4": testutil.RandomBytes(2, 800_000),
		"Sample/sample.mp4":           testutil.RandomBytes(3, 50_000),
		"readme.txt":                  []byte("notes"),
	})
	s := open(t, t.TempDir())

	added, err := s.lib.AddTorrentFile(seed.TorrentFile)
	if err != nil {
		t.Fatal(err)
	}
	if !added.Ready || added.InfoHash != seed.Meta.InfoHash {
		t.Fatalf("unexpected result: %+v", added)
	}
	// Adding the same torrent again changes nothing.
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}

	items, pending, err := s.lib.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending = %+v, want none", pending)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items, want the 2 episodes: %+v", len(items), items)
	}
	seen := map[int]bool{}
	for _, it := range items {
		if it.Title != "Pioneer One" || it.Kind != "episode" || it.Season == nil || *it.Season != 1 || it.Episode == nil {
			t.Errorf("item parsed wrongly: %+v", it.Item)
			continue
		}
		seen[*it.Episode] = true
	}
	if !seen[1] || !seen[2] {
		t.Errorf("episodes seen: %v", seen)
	}
}

func TestMagnetBecomesItemsOnceMetadataArrives(t *testing.T) {
	movie := testutil.RandomBytes(4, 700_000)
	seed := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{"Sintel.2010.mp4": movie})
	s := open(t, t.TempDir())

	// The magnet names no peer, so metadata cannot arrive before the seeder
	// is connected below: the torrent is pending until then.
	added, err := s.lib.AddMagnet("magnet:?xt=urn:btih:" + seed.Meta.InfoHash + "&dn=Sintel.2010.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if added.Ready {
		t.Fatal("magnet reported ready before metadata was fetched")
	}
	if _, pending, _ := s.lib.Snapshot(); len(pending) != 1 || pending[0].InfoHash != seed.Meta.InfoHash {
		t.Fatalf("pending = %+v", pending)
	}
	if items := s.items(t); len(items) != 0 {
		t.Fatalf("items before metadata: %+v", items)
	}
	if !seed.Connect(s.engine) {
		t.Fatal("magnet not loaded in the engine")
	}

	var items []Item
	eventually(t, "items to appear from magnet metadata", func() bool {
		items = s.items(t)
		return len(items) == 1
	})
	if _, pending, _ := s.lib.Snapshot(); len(pending) != 0 {
		t.Fatalf("still pending after metadata: %+v", pending)
	}
	it := items[0]
	if it.Title != "Sintel" || it.Year == nil || *it.Year != 2010 || it.Kind != "movie" || it.Size != int64(len(movie)) {
		t.Fatalf("item parsed wrongly: %+v", it.Item)
	}
	if got := s.readAll(t, seed, it.FileIndex); !bytes.Equal(got, movie) {
		t.Fatal("streamed bytes differ from the source")
	}

	// Pasting the same magnet again reports it as ready and adds nothing.
	again, err := s.lib.AddMagnet(seed.Magnet())
	if err != nil || !again.Ready {
		t.Fatalf("re-adding magnet: %+v, %v", again, err)
	}
	if n := len(s.items(t)); n != 1 {
		t.Fatalf("%d items after re-adding", n)
	}
}

func TestCancelPendingMagnet(t *testing.T) {
	s := open(t, t.TempDir())
	// No peer is named, so metadata never arrives.
	added, err := s.lib.AddMagnet("magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=never")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.lib.DeleteTorrent(added.InfoHash); err != nil {
		t.Fatal(err)
	}
	if _, pending, _ := s.lib.Snapshot(); len(pending) != 0 {
		t.Fatalf("pending after cancel: %+v", pending)
	}
	if s.engine.Loaded(added.InfoHash) {
		t.Fatal("torrent still loaded after cancel")
	}
	if err := s.lib.DeleteTorrent(added.InfoHash); err != ErrNotFound {
		t.Fatalf("second delete: %v, want ErrNotFound", err)
	}
}

// TestOpenReturnsLibraryErrors checks that opening a file the engine cannot
// serve yet, or does not have, gives the library's errors, not the engine's.
func TestOpenReturnsLibraryErrors(t *testing.T) {
	s := open(t, t.TempDir())
	// No peer is named, so metadata never arrives.
	added, err := s.lib.AddMagnet("magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=never")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, openErr := s.lib.Open(ctx, added.InfoHash, 0, false)
	_, cachedErr := s.lib.Open(ctx, added.InfoHash, 0, true)
	for name, err := range map[string]error{"Open": openErr, "OpenCached": cachedErr} {
		if !errors.Is(err, ErrPending) || errors.Is(err, engine.ErrNotReady) ||
			err.Error() != "not ready: torrent metadata not fetched yet" {
			t.Errorf("%s before metadata: %v, want ErrPending", name, err)
		}
	}

	const unknown = "abababababababababababababababababababab"
	_, openErr = s.lib.Open(ctx, unknown, 0, false)
	_, cachedErr = s.lib.Open(ctx, unknown, 0, true)
	for name, err := range map[string]error{"Open": openErr, "OpenCached": cachedErr} {
		if err != ErrNotFound {
			t.Errorf("%s of an unknown torrent: %v, want ErrNotFound", name, err)
		}
	}
}

// TestOpenCached checks that a cached stream reads only what is downloaded,
// and all of it once the file is.
func TestOpenCached(t *testing.T) {
	movie := testutil.RandomBytes(11, 600_000)
	seed := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{"Sintel.2010.mp4": movie})
	s := open(t, t.TempDir())
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	it := s.items(t)[0]
	ctx := context.Background()

	r, err := s.lib.Open(ctx, it.InfoHash, it.FileIndex, true)
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "Sintel.2010.mp4" || r.Size != int64(len(movie)) {
		t.Errorf("cached stream: name %q, size %d", r.Name, r.Size)
	}
	if _, err := io.ReadAll(r); err == nil {
		t.Error("a cached stream read data that is not downloaded")
	}
	r.Close()

	if got := s.readAll(t, seed, it.FileIndex); !bytes.Equal(got, movie) {
		t.Fatal("streamed bytes differ from the source")
	}
	r, err = s.lib.Open(ctx, it.InfoHash, it.FileIndex, true)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, movie) {
		t.Errorf("cached stream after download: %d bytes, %v", len(got), err)
	}
}

func TestMapErr(t *testing.T) {
	other := errors.New("disk full")
	for _, c := range []struct {
		in   error
		want error
		msg  string
	}{
		{store.ErrNotFound, ErrNotFound, "not found"},
		{fmt.Errorf("read: %w", store.ErrNotFound), ErrNotFound, "not found"},
		{engine.ErrNotFound, ErrNotFound, "not found"},
		{engine.ErrNotReady, ErrPending, "not ready: torrent metadata not fetched yet"},
		{other, other, "disk full"},
		{nil, nil, ""},
	} {
		got := mapErr(c.in)
		if !errors.Is(got, c.want) || (got == nil) != (c.want == nil) {
			t.Errorf("mapErr(%v) = %v, want %v", c.in, got, c.want)
			continue
		}
		if got != nil && got.Error() != c.msg {
			t.Errorf("mapErr(%v) says %q, want %q", c.in, got, c.msg)
		}
		if errors.Is(got, store.ErrNotFound) || errors.Is(got, engine.ErrNotFound) || errors.Is(got, engine.ErrNotReady) {
			t.Errorf("mapErr(%v) = %v still wraps another package's error", c.in, got)
		}
	}
}

func TestRestartKeepsLibraryProgressAndCache(t *testing.T) {
	movie := testutil.RandomBytes(5, 2_000_000)
	seed := testutil.Seed(t, "Big.Buck.Bunny.2008.mp4", map[string][]byte{"Big.Buck.Bunny.2008.mp4": movie})
	root := t.TempDir()

	s := open(t, root)
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	it := s.items(t)[0]
	if got := s.readAll(t, seed, it.FileIndex); !bytes.Equal(got, movie) {
		t.Fatal("streamed bytes differ from the source")
	}
	if err := s.lib.SetProgress(it.ID, 321.5, 600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.lib.UpdateItem(it.ID, ItemPatch{Title: ptr("  Bunny  "), Pinned: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	s.close()

	// Restart with no seeder connected: everything must come from disk.
	s = open(t, root)
	var got Item
	eventually(t, "cached data to be recognised after restart", func() bool {
		items := s.items(t)
		if len(items) != 1 {
			t.Fatalf("%d items after restart", len(items))
		}
		got = items[0]
		return got.Cached == int64(len(movie))
	})
	if got.Title != "Bunny" || !got.Pinned {
		t.Errorf("title/pinned not kept: %q pinned=%v", got.Title, got.Pinned)
	}
	if got.Progress == nil || got.Progress.Position != 321.5 || got.Progress.Duration != 600 {
		t.Errorf("progress not kept: %+v", got.Progress)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := s.lib.Open(ctx, got.InfoHash, got.FileIndex, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	fromDisk, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(fromDisk, movie) {
		t.Fatalf("reading cached file after restart: %d bytes, err %v", len(fromDisk), err)
	}
}

func TestEviction(t *testing.T) {
	clock := time.Now()
	timeNow = func() time.Time { return clock }
	// Cache limits in MiB rather than GiB, to keep the test data small.
	bytesPerGB = 1 << 20
	t.Cleanup(func() { timeNow, bytesPerGB = time.Now, 1<<30 })

	oldData := testutil.RandomBytes(6, 1_500_000)
	newData := testutil.RandomBytes(7, 1_200_000)
	oldSeed := testutil.Seed(t, "Night.of.the.Living.Dead.1968.mp4", map[string][]byte{"Night.of.the.Living.Dead.1968.mp4": oldData})
	newSeed := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{"Sintel.2010.mp4": newData})
	s := open(t, t.TempDir())

	add := func(seed *testutil.Seeded, want []byte) Item {
		t.Helper()
		if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
			t.Fatal(err)
		}
		for _, it := range s.items(t) {
			if it.InfoHash == seed.Meta.InfoHash {
				if got := s.readAll(t, seed, it.FileIndex); !bytes.Equal(got, want) {
					t.Fatal("streamed bytes differ from the source")
				}
				return it
			}
		}
		t.Fatal("item not found after add")
		return Item{}
	}
	oldItem := add(oldSeed, oldData)
	if err := s.lib.SetProgress(oldItem.ID, 100, 5000); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Hour)
	newItem := add(newSeed, newData)
	if err := s.lib.SetProgress(newItem.ID, 100, 5000); err != nil {
		t.Fatal(err)
	}

	status := s.lib.Status()
	if want := int64(len(oldData) + len(newData)); status.CacheUsed != want {
		t.Fatalf("cache used = %d, want %d", status.CacheUsed, want)
	}

	// Under the limit: nothing happens.
	if ev := s.lib.evict(); len(ev) != 0 {
		t.Fatalf("evicted %v while under the limit", ev)
	}

	// Room for one of the two. The older one is kept (pinned), and the newer
	// one was watched moments ago, so nothing may be evicted yet.
	if _, err := s.lib.UpdateItem(oldItem.ID, ItemPatch{Pinned: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	// Changing the setting runs eviction at once; it must spare both too.
	if err := s.settings.Update(map[string]json.RawMessage{"cache.limit_gb": json.RawMessage("2")}); err != nil {
		t.Fatal(err)
	}
	if limit := s.lib.cacheLimit(); limit < int64(len(newData)) || limit >= int64(len(oldData)+len(newData)) {
		t.Fatalf("cache limit = %d, want room for one of the two torrents", limit)
	}
	if ev := s.lib.evict(); len(ev) != 0 {
		t.Fatalf("evicted %v: one is kept, the other was just watched", ev)
	}

	// An open stream protects a torrent even after the recent-watch window.
	clock = clock.Add(time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := s.lib.Open(ctx, newItem.InfoHash, newItem.FileIndex, false)
	if err != nil {
		t.Fatal(err)
	}
	if ev := s.lib.evict(); len(ev) != 0 {
		t.Fatalf("evicted %v while a stream was open", ev)
	}
	stream.Close()

	// Unpin the older one: it is now the least recently watched and goes.
	if _, err := s.lib.UpdateItem(oldItem.ID, ItemPatch{Pinned: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	ev := s.lib.evict()
	if len(ev) != 1 || ev[0] != oldItem.InfoHash {
		t.Fatalf("evicted %v, want only the older torrent %s", ev, oldItem.InfoHash)
	}
	if _, err := os.Stat(s.cacheDir(oldItem.InfoHash)); !os.IsNotExist(err) {
		t.Fatalf("evicted data still on disk (stat error: %v)", err)
	}
	if _, err := os.Stat(s.cacheDir(newItem.InfoHash)); err != nil {
		t.Fatalf("the newer torrent's data is gone: %v", err)
	}

	// The evicted item is still in the library, with its progress, uncached.
	for _, it := range s.items(t) {
		switch it.ID {
		case oldItem.ID:
			if it.Cached != 0 || it.Progress == nil {
				t.Errorf("evicted item: cached=%d progress=%+v", it.Cached, it.Progress)
			}
		case newItem.ID:
			if it.Cached != int64(len(newData)) {
				t.Errorf("surviving item cached=%d", it.Cached)
			}
		}
	}
	status = s.lib.Status()
	if status.CacheUsed != int64(len(newData)) {
		t.Errorf("cache used after eviction = %d, want %d", status.CacheUsed, len(newData))
	}

	// Playing the evicted item downloads it again, intact.
	if got := s.readAll(t, oldSeed, oldItem.FileIndex); !bytes.Equal(got, oldData) {
		t.Fatal("re-downloaded bytes differ from the source")
	}
}

func TestDeleteItemRemovesTorrentAndData(t *testing.T) {
	a := testutil.RandomBytes(8, 600_000)
	b := testutil.RandomBytes(9, 500_000)
	seed := testutil.Seed(t, "Pioneer One", map[string][]byte{
		"Pioneer.One.S01E01.mp4": a,
		"Pioneer.One.S01E02.mp4": b,
	})
	s := open(t, t.TempDir())
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	items := s.items(t)
	if len(items) != 2 {
		t.Fatalf("%d items", len(items))
	}
	s.readAll(t, seed, items[0].FileIndex)

	if err := s.lib.DeleteItem(items[0].ID); err != nil {
		t.Fatal(err)
	}
	if n := len(s.items(t)); n != 1 {
		t.Fatalf("%d items after deleting one", n)
	}
	if !s.engine.Loaded(seed.Meta.InfoHash) {
		t.Fatal("torrent unloaded while it still has an item")
	}

	if err := s.lib.DeleteItem(items[1].ID); err != nil {
		t.Fatal(err)
	}
	if n := len(s.items(t)); n != 0 {
		t.Fatalf("%d items after deleting both", n)
	}
	if s.engine.Loaded(seed.Meta.InfoHash) {
		t.Fatal("torrent still loaded after its last item was deleted")
	}
	if _, err := os.Stat(s.cacheDir(seed.Meta.InfoHash)); !os.IsNotExist(err) {
		t.Fatalf("data still on disk (stat error: %v)", err)
	}
	if err := s.lib.DeleteItem(items[1].ID); err != ErrNotFound {
		t.Fatalf("deleting a missing item: %v, want ErrNotFound", err)
	}
}

func TestDeleteTitleRemovesItsItemsAndTorrents(t *testing.T) {
	season := testutil.Seed(t, "Pioneer One", map[string][]byte{
		"Pioneer.One.S01E01.mp4": testutil.RandomBytes(11, 400_000),
		"Pioneer.One.S01E02.mp4": testutil.RandomBytes(12, 300_000),
	})
	special := testutil.Seed(t, "Pioneer.One.S02E01.mp4", map[string][]byte{
		"Pioneer.One.S02E01.mp4": testutil.RandomBytes(13, 300_000),
	})
	movie := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{
		"Sintel.2010.mp4": testutil.RandomBytes(14, 300_000),
	})
	s := open(t, t.TempDir())
	for _, seed := range []*testutil.Seeded{season, special, movie} {
		if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
			t.Fatal(err)
		}
	}
	items := s.items(t)
	if len(items) != 4 {
		t.Fatalf("%d items", len(items))
	}
	var show, film int64
	for _, it := range items {
		if it.Kind == "episode" {
			show = it.TitleID
		} else {
			film = it.TitleID
		}
	}
	if show == 0 || film == 0 || show == film {
		t.Fatalf("titles: show %d, movie %d", show, film)
	}
	s.readAll(t, season, 0)

	if err := s.lib.DeleteTitle(show); err != nil {
		t.Fatal(err)
	}
	left := s.items(t)
	if len(left) != 1 || left[0].TitleID != film {
		t.Fatalf("items left: %+v", left)
	}
	for _, seed := range []*testutil.Seeded{season, special} {
		if s.engine.Loaded(seed.Meta.InfoHash) {
			t.Errorf("torrent %s still loaded", seed.Meta.Name)
		}
		if _, err := os.Stat(s.cacheDir(seed.Meta.InfoHash)); !os.IsNotExist(err) {
			t.Errorf("data of %s still on disk (stat error: %v)", seed.Meta.Name, err)
		}
	}
	if _, err := s.lib.Title(show); err != ErrNotFound {
		t.Errorf("deleted title: %v, want ErrNotFound", err)
	}
	if _, err := s.lib.Title(film); err != nil {
		t.Errorf("other title: %v", err)
	}
	if err := s.lib.DeleteTitle(show); err != ErrNotFound {
		t.Errorf("deleting a missing title: %v, want ErrNotFound", err)
	}
}

func TestValidation(t *testing.T) {
	seed := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{"Sintel.2010.mp4": testutil.RandomBytes(10, 300_000)})
	s := open(t, t.TempDir())
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	id := s.items(t)[0].ID

	for _, c := range []struct{ pos, dur float64 }{{10, 0}, {-1, 100}, {500, 100}} {
		if err := s.lib.SetProgress(id, c.pos, c.dur); err == nil {
			t.Errorf("SetProgress(%v, %v) accepted", c.pos, c.dur)
		}
	}
	if err := s.lib.SetProgress(9999, 1, 100); err != ErrNotFound {
		t.Errorf("progress on a missing item: %v", err)
	}
	if _, err := s.lib.UpdateItem(id, ItemPatch{Title: ptr("   ")}); err == nil {
		t.Error("blank title accepted")
	}
	if _, err := s.lib.AddMagnet("magnet:?dn=nohash"); err == nil {
		t.Error("magnet without a hash accepted")
	}
}

func ptr[T any](v T) *T { return &v }

// TestHealReparsesStoredItems stores items as an older parser read them, and
// checks that a start reads them again and regroups them, keeping the
// user's choices and everything that hangs off item ids.
func TestHealReparsesStoredItems(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	db := s.store
	addOld := func(hash, name string, items ...store.Item) []int64 {
		t.Helper()
		if err := db.AddTorrent(store.Torrent{InfoHash: hash, Name: name, AddedAt: 1}); err != nil {
			t.Fatal(err)
		}
		for i := range items {
			items[i].InfoHash, items[i].FileIndex, items[i].Size, items[i].AddedAt = hash, i, 1, 1
		}
		if err := db.AddItems(items, metadata.Normalize); err != nil {
			t.Fatal(err)
		}
		ids := make([]int64, len(items))
		for _, it := range must(db.Items()) {
			if it.InfoHash == hash {
				ids[it.FileIndex] = it.ID
			}
		}
		return ids
	}
	movie := func(path, title string, year *int) store.Item {
		return store.Item{Path: path, Title: title, Year: year, Kind: "movie"}
	}
	show := addOld("aa", "Pioneer One",
		movie("s1/Pioneer One - 101 - Arrival.avi", "Pioneer One - 101 - Arrival", nil),
		movie("s1/Pioneer One - 102 - Quarantine.avi", "Pioneer One - 102 - Quarantine", nil),
		store.Item{Path: "s2/Pioneer.One.S02E01.avi", Title: "Pioneer One", Kind: "episode", Season: ptr(2), Episode: ptr(1)},
		movie("s2/Pioneer.One.S02E02E03.avi", "Pioneer One S02E02E03", nil),
	)
	saga := addOld("bb", "Saga",
		movie("Saga/01 Pioneer Saga 1 - Family Comedy 1990.mp4", "01 Pioneer Saga 1 - Family Comedy", ptr(1990)),
		movie("Saga/02 Pioneer Saga 2 - Family Comedy 1992.mp4", "02 Pioneer Saga 2 - Family Comedy", ptr(1992)),
	)
	renamed := addOld("cc", "", movie("Sintel (1).mp4", "Sintel (1)", nil))
	named := addOld("dd", "", movie("Tears.of.Steel (1).mkv", "Robots in Amsterdam", nil))

	if err := s.lib.SetProgress(show[0], 30, 60); err != nil {
		t.Fatal(err)
	}
	if _, err := s.lib.UpdateItem(show[0], ItemPatch{Pinned: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	// The user matched the second film by hand and renamed Sintel's title.
	manual := must(db.Item(saga[1])).TitleID
	if err := db.SetMetadata(manual, store.Metadata{Title: "Saga Two"}, store.MatchManual, 0, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.lib.UpdateTitle(must(db.Item(renamed[0])).TitleID, TitlePatch{Title: ptr("My Sintel"), SetYear: true}); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, "db", "phinema.db.pre-reparse-1.bak")
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatalf("backup of an empty library: %v", err)
	}
	// The images of a title deleted by a run that stopped before removing them.
	orphan := filepath.Join(root, "db", "metadata", "999")
	if err := os.MkdirAll(orphan, 0o755); err != nil {
		t.Fatal(err)
	}
	s.close()

	s = open(t, root)
	db = s.store
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Errorf("orphaned images kept: %v", err)
	}
	old, err := store.Open(backup)
	if err != nil {
		t.Fatalf("no backup before reading again: %v", err)
	}
	if it := must(old.Item(show[0])); it.Title != "Pioneer One - 101 - Arrival" {
		t.Errorf("backup holds %+v, want the old reading", it)
	}
	old.Close()
	item := func(id int64) store.Item { return must(db.Item(id)) }
	showID := item(show[2]).TitleID
	for i, want := range [][3]int{{1, 1, 0}, {1, 2, 0}, {2, 1, 0}, {2, 2, 3}} {
		it := item(show[i])
		if it.TitleID != showID || it.Kind != "episode" || it.Title != "Pioneer One" || *it.Season != want[0] ||
			*it.Episode != want[1] || deref(it.EpisodeEnd) != want[2] {
			t.Errorf("show file %d = %+v", i, it)
		}
	}
	if it := item(show[0]); !it.Pinned || it.Progress == nil || it.Progress.Position != 30 {
		t.Errorf("pin or progress lost: %+v", it)
	}
	if it := item(saga[0]); it.Title != "Pioneer Saga 1 - Family Comedy" || *it.Year != 1990 {
		t.Errorf("saga 1 = %+v", it)
	}
	if it := item(saga[1]); it.Title != "02 Pioneer Saga 2 - Family Comedy" || it.TitleID != manual {
		t.Errorf("a file of a title matched by hand changed: %+v", it)
	}
	if it := item(renamed[0]); it.Title != "Sintel (1)" || must(db.Title(it.TitleID)).LocalTitle != "My Sintel" {
		t.Errorf("a file of a renamed title changed: %+v", it)
	}
	if it := item(named[0]); it.Title != "Robots in Amsterdam" {
		t.Errorf("a file named by the user changed: %+v", it)
	}
	titles := must(db.Titles())
	if len(titles) != 5 {
		t.Errorf("%d titles, want 5: %+v", len(titles), titles)
	}
	for _, tor := range must(db.Torrents()) {
		if tor.ParsedWith != parserVersion {
			t.Errorf("torrent %s parsed with %d", tor.InfoHash, tor.ParsedWith)
		}
	}

	// Once read, a torrent is not read again: the user's later choices stay.
	if _, err := s.lib.UpdateItem(saga[0], ItemPatch{Title: ptr("01 Pioneer Saga 1 - Family Comedy")}); err != nil {
		t.Fatal(err)
	}
	s.close()
	s = open(t, root)
	if it := must(s.store.Item(saga[0])); it.Title != "01 Pioneer Saga 1 - Family Comedy" {
		t.Errorf("read again after a restart: %+v", it)
	}
}

// TestHealWaitsForABackup checks that without a backup nothing is read
// again, that the status says so, and that the next start catches up.
func TestHealWaitsForABackup(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	if err := s.store.AddTorrent(store.Torrent{InfoHash: "aa", Name: "Pioneer One", AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	err := s.store.AddItems([]store.Item{
		{InfoHash: "aa", FileIndex: 0, Path: "Pioneer One - 101 - Arrival.avi", Size: 1, Title: "Pioneer One - 101 - Arrival", Kind: "movie", AddedAt: 1},
		{InfoHash: "aa", FileIndex: 1, Path: "Pioneer One - 102 - Signal.avi", Size: 1, Title: "Pioneer One - 102 - Signal", Kind: "movie", AddedAt: 1},
	}, metadata.Normalize)
	if err != nil {
		t.Fatal(err)
	}
	s.close()

	ensureBackup = func(*store.Store, string) (string, error) { return "", errors.New("disk full") }
	t.Cleanup(func() { ensureBackup = (*store.Store).EnsureBackup })
	s = open(t, root)
	if it := must(s.store.Items())[0]; it.Kind != "movie" {
		t.Errorf("read again without a backup: %+v", it)
	}
	if n := s.lib.Status().Notice; !strings.Contains(n, "backed up") {
		t.Errorf("notice = %q", n)
	}
	s.close()

	ensureBackup = (*store.Store).EnsureBackup
	s = open(t, root)
	for _, it := range must(s.store.Items()) {
		if it.Kind != "episode" {
			t.Errorf("not read again once backed up: %+v", it)
		}
	}
	if n := s.lib.Status().Notice; n != "" {
		t.Errorf("notice after catching up = %q", n)
	}
}

// TestHealKeepsTitlesTheUserDecided checks that files of titles matched by
// hand still get a new reading's episode numbers, without moving, and that
// files of titles the user unmatched and episodes the user placed stay put.
func TestHealKeepsTitlesTheUserDecided(t *testing.T) {
	root := t.TempDir()
	s := open(t, root)
	db := s.store
	for _, h := range []string{"ee", "ff"} {
		if err := db.AddTorrent(store.Torrent{InfoHash: h, Name: "pack", AddedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	// As the old parser read them: one episode, not a double one.
	err := db.AddItems([]store.Item{
		{InfoHash: "ee", FileIndex: 0, Path: "Pioneer.Two.S01E01-02.mkv", Size: 1, Title: "Pioneer Two", Kind: "episode", Season: ptr(1), Episode: ptr(1), AddedAt: 1},
		{InfoHash: "ee", FileIndex: 1, Path: "Pioneer.Two.S01E03-04.mkv", Size: 1, Title: "Pioneer Two", Kind: "episode", Season: ptr(1), Episode: ptr(3), AddedAt: 1},
		{InfoHash: "ff", FileIndex: 0, Path: "Pack/01 Elephants Dream.mkv", Size: 1, Title: "01 Elephants Dream", Kind: "movie", AddedAt: 1},
		{InfoHash: "ff", FileIndex: 1, Path: "Pack/02 Elephants Dream Extras.mkv", Size: 1, Title: "02 Elephants Dream Extras", Kind: "movie", AddedAt: 1},
	}, metadata.Normalize)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, it := range must(db.Items()) {
		ids[it.Path] = it.ID
	}
	double, placed := ids["Pioneer.Two.S01E01-02.mkv"], ids["Pioneer.Two.S01E03-04.mkv"]
	unmatched, extras := ids["Pack/01 Elephants Dream.mkv"], ids["Pack/02 Elephants Dream Extras.mkv"]
	show := must(db.Item(double)).TitleID
	if err := db.SetMetadata(show, store.Metadata{Title: "Pioneer Two"}, store.MatchManual, 0, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetEpisode(placed, show, 1, 7, 2); err != nil {
		t.Fatal(err)
	}
	off := must(db.Item(unmatched)).TitleID
	if err := db.ClearMetadata(off, store.MatchOff, false, 2); err != nil {
		t.Fatal(err)
	}
	s.close()

	s = open(t, root)
	db = s.store
	if it := must(db.Item(double)); it.TitleID != show || *it.Episode != 1 || deref(it.EpisodeEnd) != 2 {
		t.Errorf("double episode of a title matched by hand = %+v", it)
	}
	if it := must(db.Item(placed)); it.TitleID != show || *it.Episode != 7 || it.EpisodeEnd != nil {
		t.Errorf("an episode the user placed changed: %+v", it)
	}
	if it := must(db.Item(unmatched)); it.TitleID != off || it.Title != "01 Elephants Dream" {
		t.Errorf("a file of an unmatched title changed: %+v", it)
	}
	if it := must(db.Item(extras)); it.Title != "Elephants Dream Extras" {
		t.Errorf("extras = %+v", it)
	}
	if ti := must(db.Title(show)); ti.Match != store.MatchManual || ti.AvailableCount != 3 {
		t.Errorf("show = %+v", ti)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
