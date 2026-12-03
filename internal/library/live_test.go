package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/testutil"
)

// liveVideo writes a Matroska video of n seconds with a keyframe every
// second and two subtitle tracks with a line every second: "Line 0",
// "Line 1"… in stream 1 and "Ligne 0"… in stream 2.
func liveVideo(t *testing.T, ffmpeg string, n, rate int) string {
	t.Helper()
	return liveVideoAs(t, ffmpeg, n, rate, "mkv")
}

// liveVideoAs is liveVideo in a container: "mkv", with SubRip subtitles,
// or "mp4", with MPEG-4 timed text (mov_text).
func liveVideoAs(t *testing.T, ffmpeg string, n, rate int, container string) string {
	t.Helper()
	codec := map[string]string{"mkv": "srt", "mp4": "mov_text"}[container]
	dir := t.TempDir()
	srt := func(name, word string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "%d\n%s,100 --> %s,900\n%s %d\n\n", i+1, clock(i), clock(i), word, i)
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	en, fr := srt("en.srt", "Line"), srt("fr.srt", "Ligne")
	video := filepath.Join(dir, "Big.Buck.Bunny.2008."+container)
	out, err := exec.Command(ffmpeg, "-loglevel", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=duration=%d:size=160x90:rate=%d", n, rate), "-i", en, "-i", fr,
		"-map", "0", "-map", "1", "-map", "2", "-c:v", "libx264", "-g", strconv.Itoa(rate), "-pix_fmt", "yuv420p", "-c:s", codec,
		"-metadata:s:s:0", "language=eng", "-metadata:s:s:1", "language=fre", "-y", video).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg could not make a test video: %v: %s", err, out)
	}
	return video
}

func clock(s int) string {
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}

// liveStack is a library with ffmpeg whose loopback stream never serves the
// bytes in [holdFrom, holdTo) of a file: reads there wait until the request
// ends, like pieces no peer has.
func liveStack(t *testing.T, video string, holdFrom, holdTo int64) (*stack, Item) {
	t.Helper()
	ffmpeg, err1 := exec.LookPath("ffmpeg")
	ffprobe, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		t.Skip("ffmpeg or ffprobe not installed")
	}
	idle := liveIdle
	liveIdle = 600 * time.Millisecond
	t.Cleanup(func() { liveIdle = idle })

	seed := testutil.SeedPath(t, video)
	s := open(t, t.TempDir())
	s.lib.tools = media.NewTools(ffmpeg, ffprobe)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.URL.Path, "/") // /stream/{hash}/{index}
		index, _ := strconv.Atoi(parts[3])
		f, err := s.lib.Open(r.Context(), parts[2], index)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer f.Close()
		held := &heldReader{Stream: f, from: holdFrom, to: holdTo, done: r.Context().Done()}
		var content io.ReadSeeker = held
		if run := r.URL.Query().Get("subtitles"); run != "" {
			held.cut, held.fail = streamCut.Load(), streamFail.Load()
			if content, err = s.lib.PaceSubtitles(r.Context(), run, content, f.Size); err != nil {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
		}
		http.ServeContent(w, r, "", time.Time{}, content)
	}))
	// Closed before the library (cleanups run last first), so held reads end.
	t.Cleanup(ts.Close)
	s.lib.SetLoopback(ts.URL)
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	if !seed.Connect(s.engine) {
		t.Fatal("torrent not loaded")
	}
	return s, s.items(t)[0]
}

type heldReader struct {
	*engine.Stream
	pos      int64
	from, to int64
	done     <-chan struct{}
	// For runs' streams only: the stream ends early at cut, or fails at
	// fail (when not 0).
	cut, fail int64
}

// streamCut and streamFail set cut and fail for the runs' streams opened
// from then on.
var streamCut, streamFail atomic.Int64

func (h *heldReader) Read(p []byte) (int, error) {
	if h.cut > 0 && h.pos >= h.cut {
		return 0, io.EOF
	}
	if h.fail > 0 && h.pos >= h.fail {
		return 0, errors.New("the disk failed")
	}
	if limit := max(h.cut, h.fail); limit > 0 && h.pos+int64(len(p)) > limit {
		p = p[:limit-h.pos]
	}
	if h.pos >= h.from && h.pos < h.to {
		<-h.done
		return 0, io.ErrUnexpectedEOF
	}
	if h.pos < h.from && h.pos+int64(len(p)) > h.from {
		p = p[:h.from-h.pos]
	}
	if streamRate > 0 {
		p = p[:min(len(p), 4096)]
	}
	n, err := h.Stream.Read(p)
	h.pos += int64(n)
	if streamRate > 0 {
		time.Sleep(time.Duration(n) * time.Second / time.Duration(streamRate))
	}
	return n, err
}

// streamRate, when set, limits each loopback stream to that many bytes a
// second, like a torrent that is not all on disk yet.
var streamRate int

func (h *heldReader) Seek(off int64, whence int) (int64, error) {
	pos, err := h.Stream.Seek(off, whence)
	h.pos = pos
	return pos, err
}

// asker follows one track as a player does: it asks with its position and
// the cursor of the last answer, and keeps every cue it is given.
type asker struct {
	lib    *Library
	id     int64
	track  string
	player string
	run    string
	next   int64
	cues   strings.Builder
}

func (a *asker) ask(t *testing.T, at float64) SubtitleText {
	t.Helper()
	got, err := a.lib.Subtitle(context.Background(), a.id, a.track, Cursor{At: at, Run: a.run, From: a.next, Player: a.player})
	if err != nil {
		t.Fatal(err)
	}
	if got.File == "" {
		a.run, a.next = got.Run, got.Next
		a.cues.Write(got.Cues)
	}
	return got
}

// liveRunOf returns an item's most recently asked run, or nil.
func (l *Library) liveRunOf(id int64) *liveRun {
	l.mu.Lock()
	defer l.mu.Unlock()
	var r *liveRun
	for _, o := range l.live[id] {
		if r == nil || o.seen.After(r.seen) {
			r = o
		}
	}
	return r
}

func (l *Library) liveRunCount(id int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.live[id])
}

// TestLiveSubtitlesWhole checks that players asking for an item's tracks at
// once share one run, and that a run from the start that reads to the end
// leaves the whole tracks, which are then served without a run.
func TestLiveSubtitlesWhole(t *testing.T) {
	ffmpeg, _ := exec.LookPath("ffmpeg")
	s, it := liveStack(t, liveVideo(t, ffmpeg, 20, 5), 0, 0)

	var wg sync.WaitGroup
	runs := make([]string, 6)
	for i := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			track := []string{"e1", "e2"}[i%2]
			got, err := s.lib.Subtitle(context.Background(), it.ID, track, Cursor{At: 0})
			if err != nil {
				t.Error(err)
				return
			}
			runs[i] = got.Run + got.File
		}()
	}
	wg.Wait()
	for _, r := range runs {
		if r != runs[0] {
			t.Fatalf("asks at once got different runs: %v", runs)
		}
	}

	en := &asker{lib: s.lib, id: it.ID, track: "e1"}
	var got SubtitleText
	eventually(t, "the whole track", func() bool {
		got = en.ask(t, 0)
		return got.File != ""
	})
	data, err := os.ReadFile(got.File)
	if err != nil || !strings.Contains(string(data), "00:19.100 --> 00:19.900\nLine 19") {
		t.Fatalf("whole track: %q, %v", data, err)
	}
	// What was handed out before, cue by cue, came once each and in order.
	if c := en.cues.String(); strings.Count(c, "Line 1\n") > 1 || (c != "" && !strings.HasPrefix(string(data), c)) {
		t.Errorf("cues handed out: %q", c)
	}
	if fr, err := s.lib.Subtitle(context.Background(), it.ID, "e2", Cursor{}); err != nil || fr.File == "" {
		t.Errorf("the other track: %+v, %v", fr, err)
	}
	eventually(t, "the run to end", func() bool { return s.lib.liveRunOf(it.ID) == nil })
	m, err := s.lib.Media(context.Background(), it.ID)
	if err != nil || m.Extraction.State != ExtractReady {
		t.Errorf("extraction: %+v, %v", m.Extraction, err)
	}
	if parts, _ := filepath.Glob(filepath.Join(s.lib.itemDir(it.ID), "*.part")); len(parts) > 0 {
		t.Errorf("files left behind: %v", parts)
	}
	if _, err := s.lib.Subtitle(context.Background(), it.ID, "e1", Cursor{At: 15}); err != nil || s.lib.liveRunOf(it.ID) != nil {
		t.Errorf("a whole track started a run: %v", err)
	}
}

// TestLiveSubtitlesFollowThePlayer checks that cues come while the rest of
// the file has not, that a seek far ahead starts a new run there without
// reading what lies between, that a run nobody asks for stops, and that
// deleting the item stops its run.
func TestLiveSubtitlesFollowThePlayer(t *testing.T) {
	ffmpeg, _ := exec.LookPath("ffmpeg")
	video := liveVideo(t, ffmpeg, 300, 5)
	st, err := os.Stat(video)
	if err != nil {
		t.Fatal(err)
	}
	// The middle third never arrives.
	s, it := liveStack(t, video, st.Size()/3, st.Size()*2/3)

	en := &asker{lib: s.lib, id: it.ID, track: "e1"}
	eventually(t, "cues from the first third", func() bool {
		got := en.ask(t, 5)
		return strings.Contains(en.cues.String(), "00:20.100 --> 00:20.900\nLine 20\n") && got.Reached > 20
	})
	first := s.lib.liveRunOf(it.ID)
	if first == nil || first.x.From != 0 {
		t.Fatalf("run: %+v", first)
	}
	if m, err := s.lib.Media(context.Background(), it.ID); err != nil || m.Extraction.State != ExtractRunning ||
		m.Extraction.Progress <= 0 || m.Extraction.Progress >= 0.5 {
		t.Errorf("extraction while running: %+v, %v", m.Extraction, err)
	}
	if strings.Contains(en.cues.String(), "Line 200\n") {
		t.Fatal("cues from past the gap")
	}

	// A seek far ahead: a new run starts just before it.
	eventually(t, "cues after the seek", func() bool {
		en.ask(t, 250)
		return strings.Contains(en.cues.String(), "04:10.100 --> 04:10.900\nLine 250\n")
	})
	second := s.lib.liveRunOf(it.ID)
	if second == nil || second == first || second.x.From != 240 {
		t.Fatalf("run after the seek: %+v", second)
	}
	select {
	case <-first.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the first run did not stop")
	}
	if parts, _ := filepath.Glob(first.outs[1]); len(parts) > 0 {
		t.Errorf("the first run's files are left: %v", parts)
	}
	if strings.Contains(en.cues.String(), "Line 150\n") {
		t.Error("the second run read the gap")
	}
	// Small moves stay with the run.
	en.ask(t, 260)
	if s.lib.liveRunOf(it.ID) != second {
		t.Error("a small move started a new run")
	}

	// Nobody asks: the run stops, and keeps nothing, as it did not start
	// at the beginning.
	select {
	case <-second.done:
	case <-time.After(10 * time.Second):
		t.Fatal("an unused run did not stop")
	}
	if s.lib.liveRunOf(it.ID) != nil {
		t.Error("a stopped run is still listed")
	}
	if _, err := os.Stat(s.lib.subtitleFile(it.ID, "e1")); !os.IsNotExist(err) {
		t.Errorf("a partial extraction was kept: %v", err)
	}

	// Deleting the item stops its run.
	en.ask(t, 0)
	third := s.lib.liveRunOf(it.ID)
	if err := s.lib.DeleteItem(it.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-third.done:
	default:
		t.Error("the run outlived its item")
	}
	if _, err := os.Stat(s.lib.itemDir(it.ID)); !os.IsNotExist(err) {
		t.Errorf("media folder after delete: %v", err)
	}
}
