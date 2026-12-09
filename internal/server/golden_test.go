package server

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/piotutic/phinema/internal/testutil"
)

// update rewrites the golden files: go test ./internal/server -run Golden -update
var update = flag.Bool("update", false, "rewrite the golden files in testdata/golden")

// clockKeys hold clock times, which change from run to run. Their values
// are replaced, so the files pin the rest of the JSON exactly.
var clockKeys = []string{"addedAt", "updatedAt", "swarmCheckedAt"}

// golden compares a JSON response with testdata/golden/<name>.json. Keys are
// compared sorted, so only the content counts, not the order of fields.
func golden(t *testing.T, name string, status, wantStatus int, body []byte, masked ...string) {
	t.Helper()
	if status != wantStatus {
		t.Fatalf("%s: status %d, want %d: %s", name, status, wantStatus, body)
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%s: %v in %s", name, err, body)
	}
	got, err := json.MarshalIndent(mask(v, append(masked, clockKeys...)), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	file := filepath.Join("testdata", "golden", name+".json")
	if *update {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (run with -update to write it)", err)
	}
	if string(got) != string(want) {
		t.Errorf("%s differs from %s:\n got %s", name, file, got)
	}
}

func mask(v any, keys []string) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if slices.Contains(keys, k) && x != nil {
				v[k] = "<masked>"
			} else {
				v[k] = mask(x, keys)
			}
		}
	case []any:
		for i, x := range v {
			v[i] = mask(x, keys)
		}
	}
	return v
}

// TestGoldenTitles pins the JSON of the library, of a film and of a show in
// full: seasons, episodes the provider knows and ones it does not, a file of
// two episodes listed under both, specials, cast, genres and items with
// progress.
func TestGoldenTitles(t *testing.T) {
	seed := testutil.Seed(t, "pack", map[string][]byte{
		"Sintel.2010.mp4":           testutil.RandomBytes(1, 300_000),
		"Pioneer.One.S01E01E02.mp4": testutil.RandomBytes(2, 300_000),
		"Pioneer.One.S01E05.mp4":    testutil.RandomBytes(3, 300_000),
		"Pioneer.One.S02E01.mp4":    testutil.RandomBytes(4, 300_000),
		"Pioneer.One.S00E01.mp4":    testutil.RandomBytes(5, 300_000),
	})
	a := newApp(t, "PHINEMA_TMDB_KEY", testutil.TMDBKey)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: %d %s", status, body)
	}
	var lib libraryResponse
	eventually(t, "both titles to be matched", func() bool {
		lib = a.library()
		done := len(lib.Titles) == 2
		for _, ti := range lib.Titles {
			done = done && ti["match"] == "matched"
		}
		return done
	})
	watched := 0
	for _, it := range lib.Items {
		if strings.HasSuffix(it["path"].(string), "Pioneer.One.S01E05.mp4") {
			watched = id(it["id"])
		}
	}
	body := []byte(`{"position": 600, "duration": 2100}`)
	if status, _, out := a.do("PUT", fmt.Sprintf("/api/items/%d/progress", watched), "application/json", body); status != http.StatusNoContent {
		t.Fatalf("progress: %d %s", status, out)
	}

	status, _, body := a.do("GET", "/api/library", "", nil)
	golden(t, "library", status, http.StatusOK, body)
	status, _, body = a.do("GET", fmt.Sprintf("/api/items/%d", watched), "", nil)
	golden(t, "item", status, http.StatusOK, body)
	// No peer is connected, so the torrent sits idle with nothing cached.
	status, _, body = a.do("GET", "/api/activity", "", nil)
	golden(t, "activity", status, http.StatusOK, body)
	for _, name := range []string{"Sintel", "Pioneer One"} {
		ti := titleOf(t, lib, name)
		status, _, body := a.do("GET", fmt.Sprintf("/api/titles/%d", id(ti["id"])), "", nil)
		golden(t, "title-"+ti["kind"].(string), status, http.StatusOK, body)
	}
}

// TestGoldenPatchTitle pins what a partial title update answers: the field
// left out keeps its value, and a null year clears it. Metadata is off, so
// nothing is looked up meanwhile.
func TestGoldenPatchTitle(t *testing.T) {
	seed := testutil.Seed(t, "pack", map[string][]byte{
		"Sintel.2010.mp4":        testutil.RandomBytes(1, 300_000),
		"Pioneer.One.S01E01.mp4": testutil.RandomBytes(2, 300_000),
	})
	a := newApp(t)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: %d %s", status, body)
	}
	sintel := fmt.Sprintf("/api/titles/%d", id(titleOf(t, a.library(), "Sintel")["id"]))
	for _, c := range []struct {
		name, body string
		status     int
	}{
		{"patch-year", `{"year": 2011}`, http.StatusOK},
		{"patch-title", `{"title": "Sintel Redux"}`, http.StatusOK},
		{"patch-null-year", `{"year": null}`, http.StatusOK},
		{"patch-bad-year", `{"year": "soon"}`, http.StatusBadRequest},
		{"patch-empty-title", `{"title": "  "}`, http.StatusBadRequest},
	} {
		status, _, body := a.do("PATCH", sintel, "application/json", []byte(c.body))
		golden(t, c.name, status, c.status, body)
	}
	status, _, body := a.do("PATCH", "/api/titles/9999", "application/json", []byte(`{"year": 2011}`))
	golden(t, "patch-missing", status, http.StatusNotFound, body)
}

// TestGoldenMedia pins the media info of a file with a video, two audio
// tracks, two embedded text subtitles and subtitle files in each format:
// track ids, codecs, kinds, URLs and the direct-play hints.
func TestGoldenMedia(t *testing.T) {
	ffmpeg, _ := needTools(t)
	root := filepath.Join(t.TempDir(), "Show.S01")
	if err := os.MkdirAll(filepath.Join(root, "Subs"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) string {
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	enSrt := write("embedded-en.srt", fmt.Sprintf(srtCues, "Hello from inside"))
	esSrt := write("embedded-es.srt", fmt.Sprintf(srtCues, "Hola desde dentro"))
	makeVideo(t, ffmpeg, filepath.Join(root, "Show.S01E01.mkv"),
		"-f", "lavfi", "-i", "testsrc2=duration=4:size=320x180:rate=12",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4",
		"-f", "lavfi", "-i", "sine=frequency=660:duration=4",
		"-i", enSrt, "-i", esSrt,
		"-map", "0", "-map", "1", "-map", "2", "-map", "3", "-map", "4",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a:0", "aac", "-c:a:1", "ac3", "-c:s", "srt",
		"-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=fre", "-metadata:s:a:1", "title=Commentary",
		"-metadata:s:s:0", "language=eng", "-metadata:s:s:1", "language=spa", "-disposition:s:1", "forced")
	os.Remove(enSrt)
	os.Remove(esSrt)
	write("Show.S01E01.en.srt", fmt.Sprintf(srtCues, "Hello from the side"))
	write("Show.S01E01.fr.forced.vtt", "WEBVTT\n\n00:01.000 --> 00:02.000\nBonjour\n")
	write("Subs/Show.S01E01.de.SDH.ass", "[Script Info]\nScriptType: v4.00+\n")

	seed := testutil.SeedPath(t, root)
	a := newApp(t)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: status %d: %s", status, body)
	}
	if !seed.Connect(a.engine) {
		t.Fatal("torrent not loaded")
	}
	item := id(a.library().Items[0]["id"])
	status, _, body := a.do("GET", fmt.Sprintf("/api/items/%d/media", item), "", nil)
	// The measured duration and bit rate depend on the installed ffmpeg.
	golden(t, "media", status, http.StatusOK, body, "duration", "bitrate")
}
