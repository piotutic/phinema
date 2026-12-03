package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/piotutic/phinema/internal/testutil"
)

// needTools returns the paths of ffmpeg and ffprobe, or skips the test.
func needTools(t *testing.T) (ffmpeg, ffprobe string) {
	t.Helper()
	ffmpeg, err1 := exec.LookPath("ffmpeg")
	ffprobe, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		t.Skip("ffmpeg or ffprobe not installed")
	}
	return ffmpeg, ffprobe
}

// makeVideo runs ffmpeg with the given arguments to write out.
func makeVideo(t *testing.T, ffmpeg, out string, args ...string) {
	t.Helper()
	args = append(append([]string{"-loglevel", "error"}, args...), "-y", out)
	if msg, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg could not make a test video: %v: %s", err, msg)
	}
}

const srtCues = "1\n00:00:01,000 --> 00:00:02,500\n%s\n\n2\n00:00:03,000 --> 00:00:04,000\nSecond line\n"

// TestPlayerAPI walks the player endpoints over a synthetic season: two
// episodes with two audio tracks and two embedded text subtitle tracks, and
// subtitle files next to the first episode.
func TestPlayerAPI(t *testing.T) {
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
	ep1 := filepath.Join(root, "Show.S01E01.mkv")
	makeVideo(t, ffmpeg, ep1,
		"-f", "lavfi", "-i", "testsrc2=duration=6:size=320x180:rate=12",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=6",
		"-f", "lavfi", "-i", "sine=frequency=660:duration=6",
		"-i", enSrt, "-i", esSrt,
		"-map", "0", "-map", "1", "-map", "2", "-map", "3", "-map", "4",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-c:s", "srt",
		"-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=fre", "-metadata:s:a:1", "title=Commentary",
		"-metadata:s:s:0", "language=eng", "-metadata:s:s:1", "language=spa", "-disposition:s:1", "forced")
	data, err := os.ReadFile(ep1)
	if err != nil {
		t.Fatal(err)
	}
	write("Show.S01E02.mkv", string(data))
	os.Remove(enSrt)
	os.Remove(esSrt)
	write("Show.S01E01.en.srt", fmt.Sprintf(srtCues, "Hello from the side"))
	write("Subs/Show.S01E01.de.srt", fmt.Sprintf(srtCues, "Hallo"))

	seed := testutil.SeedPath(t, root)
	a := newApp(t)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: status %d: %s", status, body)
	}
	if !seed.Connect(a.engine) {
		t.Fatal("torrent not loaded")
	}

	// Next episode, in the list and on the item.
	ids := map[float64]float64{}
	var ep1ID, ep2ID int64
	for _, it := range a.library().Items {
		id := it["id"].(float64)
		switch it["episode"] {
		case 1.0:
			ep1ID = int64(id)
		case 2.0:
			ep2ID = int64(id)
		}
		next, _ := it["nextId"].(float64)
		ids[id] = next
	}
	if ids[float64(ep1ID)] != float64(ep2ID) || ids[float64(ep2ID)] != 0 {
		t.Fatalf("nextId: %v (episode 1 is %d, 2 is %d)", ids, ep1ID, ep2ID)
	}
	itemPath := fmt.Sprintf("/api/items/%d", ep1ID)
	var item map[string]any
	a.getJSON(itemPath, &item)
	if item["nextId"] != float64(ep2ID) {
		t.Errorf("item nextId = %v", item["nextId"])
	}

	// Media info.
	var m struct {
		Container       string  `json:"container"`
		Duration        float64 `json:"duration"`
		Bitrate         int64   `json:"bitrate"`
		PreviewInterval int     `json:"previewInterval"`
		Video           struct {
			Codec  string         `json:"codec"`
			Width  int            `json:"width"`
			Direct map[string]any `json:"direct"`
		} `json:"video"`
		Audio []struct {
			Index    int     `json:"index"`
			Codec    string  `json:"codec"`
			Language *string `json:"language"`
			Title    string  `json:"title"`
		} `json:"audio"`
		Subtitles []struct {
			ID        string  `json:"id"`
			Source    string  `json:"source"`
			Language  *string `json:"language"`
			Forced    bool    `json:"forced"`
			Kind      string  `json:"kind"`
			Supported bool    `json:"supported"`
			Ready     bool    `json:"ready"`
			URL       *string `json:"url"`
			Path      *string `json:"path"`
		} `json:"subtitles"`
		Direct struct {
			Verdict string   `json:"verdict"`
			Reasons []string `json:"reasons"`
		} `json:"direct"`
		Extraction *struct {
			State    string  `json:"state"`
			Progress float64 `json:"progress"`
		} `json:"subtitleExtraction"`
	}
	a.getJSON(itemPath+"/media", &m)
	if m.Container != "mkv" || m.Duration < 5.9 || m.Bitrate <= 0 || m.PreviewInterval != 10 {
		t.Errorf("format: %+v", m)
	}
	if m.Video.Codec != "h264" || m.Video.Width != 320 || m.Video.Direct["verdict"] != "yes" {
		t.Errorf("video: %+v", m.Video)
	}
	if len(m.Audio) != 2 || *m.Audio[0].Language != "en" || *m.Audio[1].Language != "fr" || m.Audio[1].Title != "Commentary" {
		t.Errorf("audio: %+v", m.Audio)
	}
	if m.Direct.Verdict != "maybe" || len(m.Direct.Reasons) != 1 || !strings.Contains(m.Direct.Reasons[0], "Matroska") {
		t.Errorf("direct: %+v", m.Direct)
	}
	if m.Extraction == nil || m.Extraction.State != "none" {
		t.Errorf("extraction: %+v", m.Extraction)
	}
	byID := map[string]int{}
	var gotIDs []string
	for i, s := range m.Subtitles {
		byID[s.ID] = i
		gotIDs = append(gotIDs, s.ID+":"+*s.Language)
	}
	sidecarEN := "s" + strconv.Itoa(seed.FileIndex(t, "Show.S01E01.en.srt"))
	sidecarDE := "s" + strconv.Itoa(seed.FileIndex(t, "Subs/Show.S01E01.de.srt"))
	if want := "e3:en e4:es " + sidecarDE + ":de " + sidecarEN + ":en"; strings.Join(gotIDs, " ") != want {
		t.Fatalf("subtitles %v, want %s", gotIDs, want)
	}
	if s := m.Subtitles[byID["e4"]]; !s.Forced || s.Source != "embedded" || s.Kind != "text" || !s.Supported || !s.Ready {
		t.Errorf("embedded forced track: %+v", s)
	}
	if s := m.Subtitles[byID[sidecarEN]]; s.Source != "file" || !s.Ready || *s.Path != "Show.S01E01.en.srt" {
		t.Errorf("sidecar: %+v", s)
	}
	if _, err := a.db.Media(ep1ID); err != nil {
		t.Errorf("probe not stored: %v", err)
	}

	// A subtitle file is converted on request and served as WebVTT only.
	status, header, body := a.do("GET", *m.Subtitles[byID[sidecarEN]].URL, "", nil)
	if status != http.StatusOK || header.Get("Content-Type") != "text/vtt; charset=utf-8" ||
		header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("sidecar: status %d, headers %v", status, header)
	}
	if !strings.HasPrefix(string(body), "WEBVTT") || !strings.Contains(string(body), "00:01.000 --> 00:02.500\nHello from the side") {
		t.Errorf("sidecar body: %q", body)
	}

	// Unknown tracks and bad cursors are refused.
	for path, want := range map[string]int{
		itemPath + "/subtitles/e1": http.StatusNotFound, // an audio stream
		itemPath + "/subtitles/s" + strconv.Itoa(seed.FileIndex(t, "S01E01.mkv")): http.StatusNotFound, // the video file
		itemPath + "/subtitles/x3":        http.StatusNotFound,
		itemPath + "/subtitles/e3.vtt":    http.StatusNotFound,
		"/api/items/9999/subtitles/e3":    http.StatusNotFound,
		itemPath + "/subtitles/e3?at=-1":  http.StatusBadRequest,
		itemPath + "/subtitles/e3?at=NaN": http.StatusBadRequest,
		itemPath + "/subtitles/e3?from=x": http.StatusBadRequest,
	} {
		if status, header, body := a.do("GET", path, "", nil); status != want || !strings.HasPrefix(header.Get("Content-Type"), "application/json") {
			t.Errorf("GET %s: status %d (%s), want %d", path, status, body, want)
		}
	}

	// An embedded track is extracted as it is asked for: each answer has
	// the cues since the cursor, until the whole track is there.
	var parts strings.Builder
	cursor := "?at=0"
	eventually(t, "the whole embedded track", func() bool {
		status, header, body := a.do("GET", itemPath+"/subtitles/e3"+cursor, "", nil)
		if status != http.StatusOK || header.Get("Content-Type") != "text/vtt; charset=utf-8" ||
			header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("e3: status %d, headers %v, body %q", status, header, body)
		}
		if header.Get("X-Subtitles") == "complete" {
			return strings.HasPrefix(string(body), "WEBVTT") && strings.Contains(string(body), "Hello from inside")
		}
		if header.Get("X-Subtitles") != "partial" || header.Get("Cache-Control") != "no-store" || header.Get("X-Subtitles-Run") == "" ||
			header.Get("X-Subtitles-State") == "" {
			t.Fatalf("partial answer: headers %v", header)
		}
		parts.Write(body)
		cursor = fmt.Sprintf("?at=1&run=%s&from=%s", header.Get("X-Subtitles-Run"), header.Get("X-Subtitles-Next"))
		return false
	})
	if p := parts.String(); strings.Count(p, "Hello from inside") > 1 {
		t.Errorf("cues handed out twice: %q", p)
	}
	a.getJSON(itemPath+"/media", &m)
	if !m.Subtitles[byID["e3"]].Ready || m.Extraction.State != "ready" || m.Extraction.Progress != 1 {
		t.Errorf("after extraction: %+v %+v", m.Subtitles[byID["e3"]], m.Extraction)
	}
	for id, text := range map[string]string{"e3": "Hello from inside", "e4": "Hola desde dentro"} {
		status, header, body := a.do("GET", itemPath+"/subtitles/"+id, "", nil)
		if status != http.StatusOK || header.Get("X-Subtitles") != "complete" || !strings.Contains(string(body), text) {
			t.Errorf("%s: status %d, body %q", id, status, body)
		}
	}

	// Extraction read the whole file, so it is all downloaded.
	var st struct {
		Loaded       bool         `json:"loaded"`
		Peers        int          `json:"peers"`
		DownloadRate int64        `json:"downloadRate"`
		Size         int64        `json:"size"`
		Completed    int64        `json:"completed"`
		Ranges       [][2]float64 `json:"ranges"`
	}
	a.getJSON(itemPath+"/stats", &st)
	if !st.Loaded || st.Size != int64(len(data)) || st.Completed != st.Size || len(st.Ranges) != 1 || st.Ranges[0] != [2]float64{0, 1} {
		t.Errorf("stats: %+v", st)
	}

	var act struct {
		Torrents []struct {
			InfoHash string  `json:"infoHash"`
			Name     string  `json:"name"`
			State    string  `json:"state"`
			Size     *int64  `json:"size"`
			ItemIDs  []int64 `json:"itemIds"`
		} `json:"torrents"`
	}
	a.getJSON("/api/activity", &act)
	if len(act.Torrents) != 1 || act.Torrents[0].Name != "Show.S01" || act.Torrents[0].Size == nil || len(act.Torrents[0].ItemIDs) != 2 {
		t.Errorf("activity: %+v", act)
	}

	status, header, body = a.do("GET", itemPath+"/preview?t=3.7", "", nil)
	if status != http.StatusOK || header.Get("Content-Type") != "image/jpeg" || len(body) < 100 || body[0] != 0xFF {
		t.Errorf("preview: status %d, type %q, %d bytes", status, header.Get("Content-Type"), len(body))
	}
	if status, _, _ := a.do("GET", itemPath+"/preview?t=soon", "", nil); status != http.StatusBadRequest {
		t.Errorf("preview with a bad time: status %d", status)
	}

	// Deleting the item deletes its subtitles and previews.
	dir := filepath.Join(a.mediaDir, strconv.FormatInt(ep1ID, 10))
	if _, err := os.Stat(filepath.Join(dir, "sub-e3.vtt")); err != nil {
		t.Fatalf("no extracted subtitles on disk: %v", err)
	}
	if status, _, _ := a.do("DELETE", itemPath, "", nil); status != http.StatusNoContent {
		t.Fatalf("delete: status %d", status)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("media folder after delete: %v", err)
	}
}

// TestPreviewOnlyFromCache checks that a preview is made only from data
// already downloaded, and that asking for one downloads nothing.
func TestPreviewOnlyFromCache(t *testing.T) {
	ffmpeg, ffprobe := needTools(t)
	video := filepath.Join(t.TempDir(), "Sintel.2010.mp4")
	makeVideo(t, ffmpeg, video, "-f", "lavfi", "-i", "testsrc2=duration=30:size=640x360:rate=24",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "24", "-pix_fmt", "yuv420p", "-movflags", "+faststart")
	probe, err := exec.Command(ffprobe, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", video).Output()
	if err != nil {
		t.Fatal(err)
	}
	size := func() int64 { fi, _ := os.Stat(video); return fi.Size() }()
	// The seeder has only the first 35% of the file, so what can be
	// downloaded, and when it is all there, does not depend on timing.
	seed, have := testutil.SeedPrefix(t, video, size*35/100)
	a := newApp(t)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: status %d: %s", status, body)
	}
	seed.Connect(a.engine)
	item := a.library().Items[0]
	id := int64(item["id"].(float64))
	itemPath := fmt.Sprintf("/api/items/%d", id)

	// Not probed yet: no preview, and no probe either.
	if status, _, _ := a.do("GET", itemPath+"/preview?t=5", "", nil); status != http.StatusNotFound {
		t.Fatalf("preview before probing: status %d", status)
	}
	// Store the probe as if it had run, without downloading anything.
	if err := a.db.SetProbe(id, probe, 1); err != nil {
		t.Fatal(err)
	}
	completed := func() (int64, [][2]float64) {
		var st struct {
			Completed int64        `json:"completed"`
			Ranges    [][2]float64 `json:"ranges"`
		}
		a.getJSON(itemPath+"/stats", &st)
		return st.Completed, st.Ranges
	}

	start := time.Now()
	if status, _, _ := a.do("GET", itemPath+"/preview?t=20", "", nil); status != http.StatusNotFound {
		t.Fatalf("preview of data not downloaded: status %d", status)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("refusing a preview took %v", d)
	}
	time.Sleep(300 * time.Millisecond)
	if n, ranges := completed(); n != 0 {
		t.Fatalf("asking for a preview downloaded %d bytes: %v", n, ranges)
	}

	// Play everything the seeder has. Once read, it is all downloaded, and
	// nothing more ever can be.
	if status, _, _ := a.do("GET", item["streamUrl"].(string), "", nil, "Range", fmt.Sprintf("bytes=0-%d", have-1)); status != http.StatusPartialContent {
		t.Fatalf("range: status %d", status)
	}
	before, ranges := completed()
	if before != have {
		t.Fatalf("downloaded %d bytes, want the seeder's %d: %v", before, have, ranges)
	}

	status, header, body := a.do("GET", itemPath+"/preview?t=5", "", nil)
	if status != http.StatusOK || header.Get("Content-Type") != "image/jpeg" || body[0] != 0xFF {
		t.Fatalf("preview of downloaded data: status %d (%s)", status, body)
	}
	if status, _, _ := a.do("GET", itemPath+"/preview?t=25", "", nil); status != http.StatusNotFound {
		t.Errorf("preview past the downloaded part: status %d", status)
	}
	time.Sleep(300 * time.Millisecond)
	if after, ranges := completed(); after != before {
		t.Errorf("previews downloaded data: %d bytes before, %d after (%v)", before, after, ranges)
	}

	// Frames are cached by interval: 5 and 9 seconds are the same file.
	files, _ := os.ReadDir(filepath.Join(a.mediaDir, strconv.FormatInt(id, 10), "previews"))
	if status, _, _ := a.do("GET", itemPath+"/preview?t=9", "", nil); status != http.StatusOK || len(files) != 1 || files[0].Name() != "0.jpg" {
		t.Errorf("cached preview: status %d, files %v", status, files)
	}
}

// TestPlayerAPIWithoutFFmpeg checks that without ffmpeg the media endpoints
// say so and the rest keeps working.
func TestPlayerAPIWithoutFFmpeg(t *testing.T) {
	seed := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{"Sintel.2010.mp4": testutil.RandomBytes(30, 400_000)})
	a := startApp(t, false)
	a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile)
	itemPath := fmt.Sprintf("/api/items/%d", int(a.library().Items[0]["id"].(float64)))

	for _, c := range []struct{ method, path string }{
		{"GET", itemPath + "/media"},
		{"GET", itemPath + "/subtitles/s1"},
		{"GET", itemPath + "/subtitles/e2?at=0"},
		{"GET", itemPath + "/preview?t=1"},
	} {
		status, header, body := a.do(c.method, c.path, "", nil)
		var e map[string]string
		if status != http.StatusServiceUnavailable || !strings.HasPrefix(header.Get("Content-Type"), "application/json") ||
			json.Unmarshal(body, &e) != nil || !strings.Contains(e["error"], "not installed") {
			t.Errorf("%s %s: status %d: %s", c.method, c.path, status, body)
		}
	}
	var st map[string]any
	a.getJSON(itemPath+"/stats", &st)
	if st["loaded"] != true || st["size"] != 400_000.0 {
		t.Errorf("stats: %v", st)
	}
	var act map[string]any
	a.getJSON("/api/activity", &act)
	if len(act["torrents"].([]any)) != 1 {
		t.Errorf("activity: %v", act)
	}
	a.getJSON("/api/status", &st)
	if st["media"] != false || st["ffmpeg"] != false {
		t.Errorf("status: %v", st)
	}
}
