package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/piotutic/phinema/internal/convert"
	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/library"
	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
	"github.com/piotutic/phinema/internal/testutil"
)

// app is a full server on loopback: store, engine, library and HTTP.
type app struct {
	t      *testing.T
	url    string
	engine *engine.Engine
	lib    *library.Library
	db     *store.Store
	tmdb   *testutil.FakeTMDB
	// imageDir holds downloaded metadata images.
	imageDir string
	// mediaDir holds converted subtitles and preview frames.
	mediaDir string
	// sessionDir holds the folders of conversion sessions.
	sessionDir string
	client     *http.Client
}

// newApp starts a server whose settings see the given environment, and saves
// media.example.org as an allowed host. Metadata comes from a fake TMDB.
func newApp(t *testing.T, env ...string) *app {
	t.Helper()
	return startApp(t, true, env...)
}

// startApp is newApp, with ffmpeg and ffprobe when tools is true and they
// are installed.
func startApp(t *testing.T, tools bool, env ...string) *app {
	t.Helper()
	root := t.TempDir()
	dbDir, cacheDir := filepath.Join(root, "db"), filepath.Join(root, "cache")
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
	cfg, err := settings.New(func(key string) (string, bool) {
		for i := 0; i+1 < len(env); i += 2 {
			if env[i] == key {
				return env[i+1], true
			}
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	// Warming is off: it downloads in the background whenever it likes,
	// which tests of what is on disk and of who is streaming cannot have.
	if err := db.UpdateSettings(map[string]*string{"server.allowed_hosts": ptr("media.example.org"), "cache.preload": ptr("0")}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Load(db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	tmdb := testutil.NewFakeTMDB(t)
	meta := metadata.New(metadata.Options{
		Store: db, Settings: cfg, Dir: filepath.Join(dbDir, "metadata"), Logger: slog.New(slog.DiscardHandler),
		Version: "test", APIBase: tmdb.APIBase, ImageBase: tmdb.ImageBase, Retry: time.Millisecond,
	})
	meta.Start()
	var ffmpeg, ffprobe string
	if tools {
		ffmpeg, _ = exec.LookPath("ffmpeg")
		ffprobe, _ = exec.LookPath("ffprobe")
	}
	mediaDir := filepath.Join(dbDir, "media")
	mediaTools := media.NewTools(ffmpeg, ffprobe)
	lib := library.New(library.Options{
		Store: db, Engine: eng, Metadata: meta, ThumbDir: dbDir, MediaDir: mediaDir, Settings: cfg,
		Tools: mediaTools, Offline: true,
	})
	if err := lib.Start(); err != nil {
		t.Fatal(err)
	}
	conv, err := convert.New(convert.Options{
		Tools: mediaTools, Source: lib, Dir: filepath.Join(root, "sessions"), Settings: cfg,
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(Options{
		Library: lib, Metadata: meta, Converter: conv, Static: fstest.MapFS{}, Version: "test", Settings: cfg,
	}))
	lib.SetLoopback(ts.URL)
	t.Cleanup(func() {
		conv.Close()
		ts.Close()
		lib.Close()
		meta.Close()
		eng.Close()
		db.Close()
	})
	return &app{t: t, url: ts.URL, engine: eng, lib: lib, db: db, tmdb: tmdb, imageDir: filepath.Join(dbDir, "metadata"),
		mediaDir: mediaDir, sessionDir: filepath.Join(root, "sessions"), client: &http.Client{Timeout: 60 * time.Second}}
}

// do sends a request and returns the status and body.
func (a *app) do(method, path, contentType string, body []byte, header ...string) (int, http.Header, []byte) {
	a.t.Helper()
	req, err := http.NewRequest(method, a.url+path, bytes.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := a.client.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	return res.StatusCode, res.Header, data
}

// getJSON fetches a path and decodes it, failing on a non-200 answer.
func (a *app) getJSON(path string, v any) {
	a.t.Helper()
	status, _, body := a.do("GET", path, "", nil)
	if status != http.StatusOK {
		a.t.Fatalf("GET %s: status %d: %s", path, status, body)
	}
	if err := json.Unmarshal(body, v); err != nil {
		a.t.Fatalf("GET %s: %v in %s", path, err, body)
	}
}

type libraryResponse struct {
	Items   []map[string]any `json:"items"`
	Pending []map[string]any `json:"pending"`
	Titles  []map[string]any `json:"titles"`
}

func (a *app) library() libraryResponse {
	a.t.Helper()
	var out libraryResponse
	a.getJSON("/api/library", &out)
	return out
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

// TestLibraryFlow walks the API the way the web UI does: add a torrent, read
// the library, play with a seek, save progress, rename, keep, remove.
func TestLibraryFlow(t *testing.T) {
	movie := testutil.RandomBytes(1, 5<<20+12345)
	other := testutil.RandomBytes(2, 6<<20)
	seed := testutil.Seed(t, "pack", map[string][]byte{
		"Big.Buck.Bunny.2008.mp4": movie,
		"other.bin":               other,
	})
	otherIndex := seed.FileIndex(t, "other.bin")
	a := newApp(t)

	// Empty library has empty arrays, not nulls.
	if _, _, body := a.do("GET", "/api/library", "", nil); strings.TrimSpace(string(body)) != `{"items":[],"pending":[],"titles":[]}` {
		t.Fatalf("empty library = %s", body)
	}

	status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile)
	if status != http.StatusCreated {
		t.Fatalf("add: status %d: %s", status, body)
	}
	var added struct {
		InfoHash string `json:"infoHash"`
		Name     string `json:"name"`
		Ready    bool   `json:"ready"`
	}
	if err := json.Unmarshal(body, &added); err != nil || !added.Ready || added.InfoHash != seed.Meta.InfoHash || added.Name != "pack" {
		t.Fatalf("add response: %s (err %v)", body, err)
	}

	lib := a.library()
	if len(lib.Items) != 1 || len(lib.Pending) != 0 {
		t.Fatalf("library after add: %+v", lib)
	}
	item := lib.Items[0]
	id := int(item["id"].(float64))
	streamURL := item["streamUrl"].(string)
	want := map[string]any{
		"infoHash": seed.Meta.InfoHash, "title": "Big Buck Bunny", "year": 2008.0, "kind": "movie",
		"season": nil, "episode": nil, "size": float64(len(movie)), "cached": 0.0, "pinned": false,
		"thumbUrl": nil, "progress": nil,
		"streamUrl": fmt.Sprintf("/stream/%s/%d", seed.Meta.InfoHash, seed.FileIndex(t, "Bunny.2008.mp4")),
	}
	for k, v := range want {
		got, present := item[k]
		if !present || got != v {
			t.Errorf("item[%q] = %v (present %v), want %v", k, got, present, v)
		}
	}
	for _, k := range []string{"fileIndex", "path", "addedAt", "peers"} {
		if _, present := item[k]; !present {
			t.Errorf("item lacks %q", k)
		}
	}

	if !seed.Connect(a.engine) {
		t.Fatal("torrent not loaded after add")
	}

	// A seek deep into the file returns exactly those bytes.
	const from, to = 3_000_000, 3_099_999
	status, header, body := a.do("GET", streamURL, "", nil, "Range", fmt.Sprintf("bytes=%d-%d", from, to))
	if status != http.StatusPartialContent {
		t.Fatalf("range request: status %d", status)
	}
	if cr, wantCR := header.Get("Content-Range"), fmt.Sprintf("bytes %d-%d/%d", from, to, len(movie)); cr != wantCR {
		t.Fatalf("Content-Range = %q, want %q", cr, wantCR)
	}
	if ct := header.Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if !bytes.Equal(body, movie[from:to+1]) {
		t.Fatal("range body does not match the source bytes")
	}

	// The whole file.
	status, _, body = a.do("GET", streamURL, "", nil)
	if status != http.StatusOK || !bytes.Equal(body, movie) {
		t.Fatalf("full request: status %d, %d bytes, want %d", status, len(body), len(movie))
	}

	// Only the selected file was downloaded. The two files share one piece at
	// their boundary, so at most that piece of other.bin may be present.
	stats := a.engine.Stats()[seed.Meta.InfoHash]
	if c := stats.FileCompleted[otherIndex]; c > testutil.PieceLength {
		t.Fatalf("other.bin has %d bytes; it should not have been downloaded", c)
	}
	var got map[string]any
	a.getJSON(fmt.Sprintf("/api/items/%d", id), &got)
	if got["cached"] != float64(len(movie)) {
		t.Errorf("cached = %v after a full download, want %d", got["cached"], len(movie))
	}

	// Progress.
	itemPath := fmt.Sprintf("/api/items/%d", id)
	if status, _, body := a.do("PUT", itemPath+"/progress", "application/json", []byte(`{"position":12.5,"duration":90}`)); status != http.StatusNoContent {
		t.Fatalf("progress: status %d: %s", status, body)
	}
	a.getJSON(itemPath, &got)
	p, _ := got["progress"].(map[string]any)
	if p == nil || p["position"] != 12.5 || p["duration"] != 90.0 || p["updatedAt"].(float64) <= 0 {
		t.Fatalf("progress = %v", got["progress"])
	}
	for _, bad := range []string{`{"position":1,"duration":0}`, `{"position":-5,"duration":90}`, `{"position":1}`, `nope`} {
		if status, _, _ := a.do("PUT", itemPath+"/progress", "application/json", []byte(bad)); status != http.StatusBadRequest {
			t.Errorf("progress %s: status %d, want 400", bad, status)
		}
	}

	// Rename and keep.
	status, _, body = a.do("PATCH", itemPath, "application/json", []byte(`{"title":"Bunny","pinned":true}`))
	if status != http.StatusOK {
		t.Fatalf("patch: status %d: %s", status, body)
	}
	got = nil
	json.Unmarshal(body, &got)
	if got["title"] != "Bunny" || got["pinned"] != true {
		t.Fatalf("patch response: %s", body)
	}
	// A patch with one field leaves the other alone.
	a.do("PATCH", itemPath, "application/json", []byte(`{"pinned":false}`))
	a.getJSON(itemPath, &got)
	if got["title"] != "Bunny" || got["pinned"] != false {
		t.Fatalf("after second patch: title=%v pinned=%v", got["title"], got["pinned"])
	}
	if status, _, _ := a.do("PATCH", itemPath, "application/json", []byte(`{"title":" "}`)); status != http.StatusBadRequest {
		t.Errorf("blank title: status %d, want 400", status)
	}

	// Status reports the cache limit setting in bytes.
	if status, _, body := a.do("PATCH", "/api/settings", "application/json", []byte(`{"cache.limit_gb":3}`)); status != http.StatusOK {
		t.Fatalf("patch settings: status %d: %s", status, body)
	}
	var st map[string]any
	a.getJSON("/api/status", &st)
	if st["cacheLimit"] != float64(3<<30) || st["version"] != "test" || st["cacheUsed"].(float64) < float64(len(movie)) {
		t.Errorf("status = %v", st)
	}
	if st["offline"] != true {
		t.Errorf("status.offline = %v, want true", st["offline"])
	}
	if _, isBool := st["ffmpeg"].(bool); !isBool {
		t.Errorf("status.ffmpeg = %v", st["ffmpeg"])
	}
	if n, ok := st["libraryNotice"]; !ok || n != "" {
		t.Errorf("status.libraryNotice = %v, want \"\"", n)
	}

	// Unknown things are JSON 404s.
	for _, path := range []string{
		"/stream/" + seed.Meta.InfoHash + "/99",
		"/stream/" + strings.Repeat("0", 40) + "/0",
		"/stream/nonsense/0",
		"/api/items/9999",
		"/api/items/abc",
		itemPath + "/thumb",
		"/api/nope",
	} {
		status, header, body := a.do("GET", path, "", nil)
		if status != http.StatusNotFound || !strings.HasPrefix(header.Get("Content-Type"), "application/json") {
			t.Errorf("GET %s: status %d, type %q, body %s", path, status, header.Get("Content-Type"), body)
		}
	}

	// Remove the item: the torrent and its data go with its last item.
	if status, _, body := a.do("DELETE", itemPath, "", nil); status != http.StatusNoContent {
		t.Fatalf("delete: status %d: %s", status, body)
	}
	if lib := a.library(); len(lib.Items) != 0 || len(lib.Pending) != 0 {
		t.Fatalf("library after delete: %+v", lib)
	}
	if a.engine.Loaded(seed.Meta.InfoHash) {
		t.Fatal("torrent still loaded after delete")
	}
	if status, _, _ := a.do("DELETE", itemPath, "", nil); status != http.StatusNotFound {
		t.Errorf("second delete: status %d, want 404", status)
	}
}

func TestMagnetFlow(t *testing.T) {
	movie := testutil.RandomBytes(3, 900_000)
	seed := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{"Sintel.2010.mp4": movie})
	a := newApp(t)

	body, _ := json.Marshal(map[string]string{"magnet": seed.Magnet()})
	status, _, res := a.do("POST", "/api/torrents", "application/json", body)
	if status != http.StatusCreated || !strings.Contains(string(res), `"ready":false`) {
		t.Fatalf("add magnet: status %d: %s", status, res)
	}

	var lib libraryResponse
	eventually(t, "the magnet's item to appear", func() bool {
		lib = a.library()
		return len(lib.Items) == 1
	})
	if len(lib.Pending) != 0 || lib.Items[0]["title"] != "Sintel" {
		t.Fatalf("library: %+v", lib)
	}
	status, _, got := a.do("GET", lib.Items[0]["streamUrl"].(string), "", nil)
	if status != http.StatusOK || !bytes.Equal(got, movie) {
		t.Fatalf("stream: status %d, %d bytes", status, len(got))
	}

	// A magnet with no reachable peer stays pending and can be cancelled.
	const lonely = "0123456789abcdef0123456789abcdef01234567"
	body, _ = json.Marshal(map[string]string{"magnet": "magnet:?xt=urn:btih:" + lonely + "&dn=Elephants+Dream"})
	a.do("POST", "/api/torrents", "application/json", body)
	lib = a.library()
	if len(lib.Pending) != 1 || lib.Pending[0]["infoHash"] != lonely || lib.Pending[0]["name"] != "Elephants Dream" {
		t.Fatalf("pending: %+v", lib.Pending)
	}
	if status, _, got := a.do("GET", "/stream/"+lonely+"/0", "", nil); status != http.StatusConflict ||
		strings.TrimSpace(string(got)) != `{"error":"torrent metadata not fetched yet"}` {
		t.Errorf("stream before metadata: status %d, body %s; want 409", status, got)
	}
	if status, _, got := a.do("GET", "/stream/"+lonely+"/0?cached=1", "", nil); status != http.StatusConflict ||
		strings.TrimSpace(string(got)) != `{"error":"torrent metadata not fetched yet"}` {
		t.Errorf("cached stream before metadata: status %d, body %s; want 409", status, got)
	}
	if status, _, got := a.do("GET", "/stream/"+lonely+"/1", "", nil); status != http.StatusConflict {
		t.Errorf("stream of a second file before metadata: status %d, body %s; want 409", status, got)
	}
	if status, _, got := a.do("GET", "/stream/"+strings.Repeat("ab", 20)+"/0", "", nil); status != http.StatusNotFound ||
		strings.TrimSpace(string(got)) != `{"error":"not found"}` {
		t.Errorf("stream of an unknown torrent: status %d, body %s; want 404", status, got)
	}
	if status, _, _ := a.do("DELETE", "/api/torrents/"+lonely, "", nil); status != http.StatusNoContent {
		t.Fatalf("cancel: status %d", status)
	}
	if lib := a.library(); len(lib.Pending) != 0 || len(lib.Items) != 1 {
		t.Fatalf("library after cancel: %+v", lib)
	}
}

// TestThumbnail plays a real video far enough for the server to grab a frame.
func TestThumbnail(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	video := filepath.Join(t.TempDir(), "Sintel.2010.mp4")
	out, err := exec.Command(ffmpeg, "-loglevel", "error", "-f", "lavfi",
		"-i", "testsrc2=duration=6:size=320x180:rate=12", "-pix_fmt", "yuv420p", "-y", video).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg could not make a test video: %v: %s", err, out)
	}
	seed := testutil.SeedPath(t, video)
	a := newApp(t)

	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: status %d: %s", status, body)
	}
	if !seed.Connect(a.engine) {
		t.Fatal("torrent not loaded")
	}
	item := a.library().Items[0]
	itemPath := fmt.Sprintf("/api/items/%d", int(item["id"].(float64)))

	// Too early in the video: no thumbnail yet.
	a.do("PUT", itemPath+"/progress", "application/json", []byte(`{"position":1,"duration":6}`))
	if status, _, _ := a.do("GET", itemPath+"/thumb", "", nil); status != http.StatusNotFound {
		t.Fatalf("thumb before the grab point: status %d", status)
	}

	a.do("PUT", itemPath+"/progress", "application/json", []byte(`{"position":4,"duration":6}`))
	var thumbURL string
	eventually(t, "a thumbnail to be made", func() bool {
		var it map[string]any
		a.getJSON(itemPath, &it)
		thumbURL, _ = it["thumbUrl"].(string)
		return thumbURL != ""
	})
	if !strings.HasPrefix(thumbURL, itemPath+"/thumb?v=") {
		t.Fatalf("thumbUrl = %q", thumbURL)
	}
	status, header, body := a.do("GET", thumbURL, "", nil)
	if status != http.StatusOK || header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb: status %d, type %q", status, header.Get("Content-Type"))
	}
	if len(body) < 500 || body[0] != 0xFF || body[1] != 0xD8 {
		t.Fatalf("thumb is not a JPEG: %d bytes", len(body))
	}

	// Deleting the item deletes its thumbnail file.
	a.do("DELETE", itemPath, "", nil)
	if status, _, _ := a.do("GET", thumbURL, "", nil); status != http.StatusNotFound {
		t.Errorf("thumb after delete: status %d", status)
	}
}

func TestAddRejectsBadInput(t *testing.T) {
	a := newApp(t)
	cases := []struct {
		name, contentType, body string
		want                    int
	}{
		{"not a magnet", "application/json", `{"magnet":"https://example.com/x"}`, http.StatusBadRequest},
		{"empty magnet", "application/json", `{"magnet":""}`, http.StatusBadRequest},
		{"magnet without hash", "application/json", `{"magnet":"magnet:?dn=x"}`, http.StatusBadRequest},
		{"magnet with bad hash", "application/json", `{"magnet":"magnet:?xt=urn:btih:zz"}`, http.StatusBadRequest},
		{"broken json", "application/json", `{`, http.StatusBadRequest},
		{"garbage torrent file", "application/x-bittorrent", "not bencode", http.StatusBadRequest},
		{"empty torrent file", "application/x-bittorrent", "de", http.StatusBadRequest},
		{"torrent file with empty info", "application/x-bittorrent", "d4:infodee", http.StatusBadRequest},
		{"form post", "application/x-www-form-urlencoded", "magnet=x", http.StatusUnsupportedMediaType},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status, _, body := a.do("POST", "/api/torrents", c.contentType, []byte(c.body))
			if status != c.want {
				t.Fatalf("status %d, want %d (%s)", status, c.want, body)
			}
			var e map[string]string
			if json.Unmarshal(body, &e) != nil || e["error"] == "" {
				t.Fatalf("error body = %s", body)
			}
		})
	}
	if lib := a.library(); len(lib.Items) != 0 || len(lib.Pending) != 0 {
		t.Fatalf("rejected requests left something behind: %+v", lib)
	}
}

// setting finds one setting in a GET /api/settings response.
func setting(t *testing.T, snap map[string]any, key string) map[string]any {
	t.Helper()
	for _, g := range snap["groups"].([]any) {
		for _, e := range g.(map[string]any)["settings"].([]any) {
			if e := e.(map[string]any); e["key"] == key {
				return e
			}
		}
	}
	t.Fatalf("setting %q not in %v", key, snap)
	return nil
}

func TestSettingsAPI(t *testing.T) {
	a := newApp(t, "PHINEMA_SEED", "false", "PHINEMA_LISTEN", "127.0.0.1:9999")

	var snap map[string]any
	a.getJSON("/api/settings", &snap)
	var ids []string
	for _, g := range snap["groups"].([]any) {
		g := g.(map[string]any)
		ids = append(ids, g["id"].(string))
		if g["label"] == "" || len(g["settings"].([]any)) == 0 {
			t.Errorf("group %v", g)
		}
	}
	if strings.Join(ids, ",") != "playback,cache,metadata,torrent,server" {
		t.Errorf("groups = %v", ids)
	}

	cache := setting(t, snap, "cache.limit_gb")
	want := map[string]any{
		"type": "number", "label": "Cache limit", "unit": "GB", "min": 1.0, "default": 20.0, "value": 20.0,
		"source": "default", "env": "PHINEMA_CACHE_LIMIT_GB", "locked": false,
	}
	for k, v := range want {
		if cache[k] != v {
			t.Errorf("cache.limit_gb[%q] = %v, want %v", k, cache[k], v)
		}
	}
	for _, k := range []string{"max", "options", "set", "envOnly", "restart", "pendingRestart"} {
		if _, present := cache[k]; present {
			t.Errorf("cache.limit_gb has %q, which does not apply", k)
		}
	}
	if seed := setting(t, snap, "torrent.seed"); seed["value"] != false || seed["source"] != "env" ||
		seed["locked"] != true || seed["restart"] != true || seed["pendingRestart"] != false {
		t.Errorf("env-pinned torrent.seed = %v", seed)
	}
	if listen := setting(t, snap, "server.listen"); listen["value"] != "127.0.0.1:9999" || listen["envOnly"] != true || listen["source"] != "env" {
		t.Errorf("server.listen = %v", listen)
	}
	if hosts := setting(t, snap, "server.allowed_hosts"); hosts["value"] != "media.example.org" || hosts["source"] != "saved" {
		t.Errorf("server.allowed_hosts = %v", hosts)
	}

	// A valid change answers with the full snapshot.
	status, _, body := a.do("PATCH", "/api/settings", "application/json",
		[]byte(`{"cache.limit_gb": 7.5, "torrent.peer_port": 6881, "torrent.upload_limit_kbps": 500}`))
	if status != http.StatusOK {
		t.Fatalf("patch: status %d: %s", status, body)
	}
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	if c := setting(t, snap, "cache.limit_gb"); c["value"] != 7.5 || c["source"] != "saved" {
		t.Errorf("after patch cache.limit_gb = %v", c)
	}
	if p := setting(t, snap, "torrent.peer_port"); p["value"] != 6881.0 || p["pendingRestart"] != true {
		t.Errorf("after patch torrent.peer_port = %v", p)
	}
	if u := setting(t, snap, "torrent.upload_limit_kbps"); u["value"] != 500.0 || u["pendingRestart"] != nil {
		t.Errorf("after patch torrent.upload_limit_kbps = %v", u)
	}

	// One bad key refuses the whole request, with a message per field.
	status, _, body = a.do("PATCH", "/api/settings", "application/json", []byte(`{
		"cache.limit_gb": 9, "torrent.peer_port": 70000, "torrent.seed": true,
		"server.listen": ":1", "nope": 1, "torrent.download_limit_kbps": "fast"}`))
	if status != http.StatusBadRequest {
		t.Fatalf("invalid patch: status %d: %s", status, body)
	}
	var verr struct {
		Error  string            `json:"error"`
		Fields map[string]string `json:"fields"`
	}
	if err := json.Unmarshal(body, &verr); err != nil || verr.Error == "" {
		t.Fatalf("error body %s (%v)", body, err)
	}
	wantFields := map[string]string{
		"torrent.peer_port":           "must be a whole number from 0 to 65535",
		"torrent.seed":                "set by PHINEMA_SEED",
		"server.listen":               "can only be set with PHINEMA_LISTEN",
		"nope":                        "unknown setting",
		"torrent.download_limit_kbps": "must be a whole number of at least 0",
	}
	if len(verr.Fields) != len(wantFields) {
		t.Errorf("fields = %v", verr.Fields)
	}
	for k, v := range wantFields {
		if verr.Fields[k] != v {
			t.Errorf("fields[%q] = %q, want %q", k, verr.Fields[k], v)
		}
	}
	a.getJSON("/api/settings", &snap)
	if c := setting(t, snap, "cache.limit_gb"); c["value"] != 7.5 {
		t.Errorf("a refused request changed cache.limit_gb to %v", c["value"])
	}

	// null resets to the default and clears pendingRestart.
	status, _, body = a.do("PATCH", "/api/settings", "application/json", []byte(`{"torrent.peer_port": null}`))
	if status != http.StatusOK {
		t.Fatalf("reset: status %d: %s", status, body)
	}
	json.Unmarshal(body, &snap)
	if p := setting(t, snap, "torrent.peer_port"); p["value"] != 42069.0 || p["source"] != "default" || p["pendingRestart"] != false {
		t.Errorf("after reset torrent.peer_port = %v", p)
	}

	for _, bad := range []string{`[1]`, `nonsense`} {
		if status, _, _ := a.do("PATCH", "/api/settings", "application/json", []byte(bad)); status != http.StatusBadRequest {
			t.Errorf("PATCH %s: status %d, want 400", bad, status)
		}
	}
	if status, _, _ := a.do("PUT", "/api/settings", "application/json", []byte(`{}`)); status != http.StatusNotFound {
		t.Errorf("PUT (the old API): status %d, want 404", status)
	}
}

func TestGuard(t *testing.T) {
	a := newApp(t)
	missing := "/api/torrents/" + strings.Repeat("0", 40)
	cases := []struct {
		name, method, host, origin string
		want                       int
	}{
		{"ip literal", "GET", "192.168.1.20:8080", "", http.StatusOK},
		{"ipv6 literal", "GET", "[::1]:8080", "", http.StatusOK},
		{"localhost", "GET", "localhost:8080", "", http.StatusOK},
		{"single label", "GET", "nas:8080", "", http.StatusOK},
		{"mdns name", "GET", "nas.local", "", http.StatusOK},
		{"configured name", "GET", "media.example.org", "", http.StatusOK},
		{"configured name, any case and port", "GET", "Media.Example.ORG:8080", "", http.StatusOK},
		{"rebinding domain", "GET", "attacker.example.com:8080", "", http.StatusForbidden},
		{"lookalike suffix", "GET", "evil-local.com", "", http.StatusForbidden},
		{"same-origin write", "DELETE", "localhost:8080", "http://localhost:8080", http.StatusNotFound},
		{"write without origin", "DELETE", "localhost:8080", "", http.StatusNotFound},
		{"cross-origin write", "DELETE", "localhost:8080", "https://attacker.example.com", http.StatusForbidden},
		{"cross-port write", "DELETE", "localhost:8080", "http://localhost:3000", http.StatusForbidden},
		{"null origin write", "DELETE", "localhost:8080", "null", http.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := "/api/library"
			if c.method == "DELETE" {
				path = missing
			}
			req, _ := http.NewRequest(c.method, a.url+path, nil)
			req.Host = c.host
			if c.origin != "" {
				req.Header.Set("Origin", c.origin)
			}
			res, err := a.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != c.want {
				t.Fatalf("status %d, want %d", res.StatusCode, c.want)
			}
		})
	}
}

// TestGuardAllowedHostsAreLive checks that a change to the allowed hosts
// applies to the next request.
func TestGuardAllowedHostsAreLive(t *testing.T) {
	a := newApp(t)
	get := func(host string) int {
		req, _ := http.NewRequest("GET", a.url+"/api/status", nil)
		req.Host = host
		res, err := a.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if s := get("tv.example.net"); s != http.StatusForbidden {
		t.Fatalf("before: status %d", s)
	}
	patch := func(body string) {
		if s, _, b := a.do("PATCH", "/api/settings", "application/json", []byte(body)); s != http.StatusOK {
			t.Fatalf("patch %s: status %d: %s", body, s, b)
		}
	}
	patch(`{"server.allowed_hosts": " media.example.org , tv.example.net "}`)
	if s := get("tv.example.net"); s != http.StatusOK {
		t.Fatalf("after adding: status %d", s)
	}
	patch(`{"server.allowed_hosts": "*"}`)
	if s := get("anything.example.com"); s != http.StatusOK {
		t.Fatalf("with *: status %d", s)
	}
	patch(`{"server.allowed_hosts": null}`)
	if s := get("tv.example.net"); s != http.StatusForbidden {
		t.Fatalf("after reset: status %d", s)
	}
}

func ptr[T any](v T) *T { return &v }
