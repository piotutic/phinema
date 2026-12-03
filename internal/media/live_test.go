package media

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
	"syscall"
	"testing"
	"time"
)

func TestReadCues(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// As ffmpeg writes them: each cue starts with a blank line.
	head := "WEBVTT\n\n00:01.000 --> 00:02.000\nOne\n"
	two := "\n00:03.000 --> 00:04.000\nTwo\nlines\n"
	n := int64(len(head))
	growingBody := head + "\n00:03.000 --> 00:0"
	growing := write("growing.vtt", growingBody)
	whole := write("whole.vtt", head+two)
	size := int64(len(head + two))
	for _, c := range []struct {
		name     string
		path     string
		from     int64
		finished bool
		settled  int64 // the size at the last look
		want     string
		wantNext int64
	}{
		{"a cue being written is left for later", growing, 0, false, -1, head, n},
		{"even when the file has stopped growing", growing, 0, false, int64(len(growingBody)), head, n},
		{"nothing new", growing, n, false, -1, "", n},
		{"the last cue waits while the file may be growing", whole, n, false, -1, "", n},
		{"or until the file has stopped growing", whole, n, false, size, two, size},
		{"or for the end", whole, n, true, -1, two, size},
		{"from the start at the end", whole, 0, true, -1, head + two, size},
		{"a file not written yet", filepath.Join(dir, "none.vtt"), 0, false, -1, "", 0},
		{"a cursor past the end", whole, 1000, true, -1, "", 1000},
	} {
		got, next, _, err := ReadCues(c.path, c.from, c.finished, c.settled)
		if err != nil || string(got) != c.want || next != c.wantNext {
			t.Errorf("%s: %q, %d, %v; want %q, %d", c.name, got, next, err, c.want, c.wantNext)
		}
	}
	if _, _, got, _ := ReadCues(whole, 0, false, -1); got != size {
		t.Errorf("size = %d, want %d", got, size)
	}
}

// cueVideo writes a Matroska video of n seconds with a keyframe and a
// subtitle line ("Line 0", "Line 1"…) every second.
func cueVideo(t *testing.T, tools *Tools, n int) string {
	t.Helper()
	dir := t.TempDir()
	var srt strings.Builder
	for i := range n {
		fmt.Fprintf(&srt, "%d\n00:00:%02d,100 --> 00:00:%02d,900\nLine %d\n\n", i+1, i, i, i)
	}
	srtPath := filepath.Join(dir, "in.srt")
	if err := os.WriteFile(srtPath, []byte(srt.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(dir, "v.mkv")
	out, err := exec.Command(tools.ffmpeg, "-loglevel", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=duration=%d:size=160x90:rate=10", n), "-i", srtPath,
		"-map", "0", "-map", "1", "-c:v", "libx264", "-g", "10", "-pix_fmt", "yuv420p", "-c:s", "srt", "-y", video).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg could not make a test video: %v: %s", err, out)
	}
	return video
}

// gatedServer serves a file over HTTP, but reads past limit bytes wait until
// open is closed (or the request ends), like a torrent whose later pieces
// have not arrived.
func gatedServer(t *testing.T, file string, limit int64, open chan struct{}) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, err := os.Open(file)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer f.Close()
		http.ServeContent(w, r, "", time.Time{}, &gatedReader{f: f, limit: limit, open: open, done: r.Context().Done()})
	}))
	t.Cleanup(ts.Close)
	return ts
}

type gatedReader struct {
	f     *os.File
	pos   int64
	limit int64
	open  chan struct{}
	done  <-chan struct{}
}

func (g *gatedReader) Read(p []byte) (int, error) {
	select {
	case <-g.open:
	default:
		if g.pos >= g.limit {
			select {
			case <-g.open:
			case <-g.done:
				return 0, io.ErrUnexpectedEOF
			}
		} else if g.pos+int64(len(p)) > g.limit {
			p = p[:g.limit-g.pos]
		}
	}
	n, err := g.f.Read(p)
	g.pos += int64(n)
	return n, err
}

func (g *gatedReader) Seek(off int64, whence int) (int64, error) {
	pos, err := g.f.Seek(off, whence)
	g.pos = pos
	return pos, err
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestExtractProgressively checks that cues are readable while the rest of
// the file has not arrived, and that the run finishes once it has.
func TestExtractProgressively(t *testing.T) {
	tools := realTools(t)
	video := cueVideo(t, tools, 20)
	st, err := os.Stat(video)
	if err != nil {
		t.Fatal(err)
	}
	open := make(chan struct{})
	ts := gatedServer(t, video, st.Size()/2, open)
	out := filepath.Join(t.TempDir(), "e1.vtt")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	x, err := tools.Extract(ctx, ts.URL, 0, 0, map[int]string{1: out})
	if err != nil {
		t.Fatal(err)
	}

	var got string
	waitFor(t, "the first cues and progress", func() bool {
		b, _, _, err := ReadCues(out, 0, false, -1)
		got = string(b)
		return err == nil && strings.Contains(got, "00:02.100 --> 00:02.900\nLine 2") && x.Reached() > 2
	})
	if strings.Contains(got, "Line 19") {
		t.Fatalf("cues from past the gate: %q", got)
	}
	select {
	case <-x.Done():
		t.Fatalf("finished without the second half: %v", x.Err())
	default:
	}
	if r := x.Reached(); r >= 19 {
		t.Errorf("reached %v while half the file is there", r)
	}

	close(open)
	select {
	case <-x.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("the run did not finish")
	}
	if err := x.Err(); err != nil {
		t.Fatal(err)
	}
	all, _, _, _ := ReadCues(out, 0, true, -1)
	if !strings.HasPrefix(string(all), "WEBVTT") || !strings.Contains(string(all), "00:19.100 --> 00:19.900\nLine 19") {
		t.Errorf("finished file: %q", all)
	}
	if r := x.Reached(); r < 19 {
		t.Errorf("reached %v at the end", r)
	}
}

// TestExtractFrom checks that a run started part-way seeks there, and that
// its cues keep the file's times.
func TestExtractFrom(t *testing.T) {
	tools := realTools(t)
	video := cueVideo(t, tools, 20)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, video)
	}))
	defer ts.Close()
	out := filepath.Join(t.TempDir(), "e1.vtt")
	x, err := tools.Extract(context.Background(), ts.URL, 12, 0, map[int]string{1: out})
	if err != nil {
		t.Fatal(err)
	}
	<-x.Done()
	if err := x.Err(); err != nil {
		t.Fatal(err)
	}
	got, _, _, _ := ReadCues(out, 0, true, -1)
	if !strings.Contains(string(got), "00:12.100 --> 00:12.900\nLine 12") || !strings.Contains(string(got), "Line 19") {
		t.Errorf("cues from 12 s: %q", got)
	}
	if strings.Contains(string(got), "Line 5\n") {
		t.Errorf("the run read from the start: %q", got)
	}
}

// TestExtractCutShort checks that a stream that ends before its length,
// as a loopback stream does when the server shuts down, is an error and
// not the end of the file.
func TestExtractCutShort(t *testing.T) {
	tools := realTools(t)
	video := cueVideo(t, tools, 20)
	data, err := os.ReadFile(video)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data[:len(data)/2])
	}))
	defer ts.Close()
	x, err := tools.Extract(context.Background(), ts.URL, 0, 0, map[int]string{1: filepath.Join(t.TempDir(), "e1.vtt")})
	if err != nil {
		t.Fatal(err)
	}
	<-x.Done()
	if x.Err() == nil {
		t.Errorf("a stream cut short ended without error at %v s", x.Reached())
	}
}

// TestExtractStops checks that cancelling a run that waits for data ends
// its ffmpeg process.
func TestExtractStops(t *testing.T) {
	tools := realTools(t)
	video := cueVideo(t, tools, 20)
	ts := gatedServer(t, video, 4096, make(chan struct{}))
	out := filepath.Join(t.TempDir(), "e1.vtt")
	ctx, cancel := context.WithCancel(context.Background())
	x, err := tools.Extract(ctx, ts.URL, 0, 0, map[int]string{1: out})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "ffmpeg to start", func() bool { return x.pid() != 0 })
	pid := x.pid()
	cancel()
	select {
	case <-x.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the run did not stop")
	}
	if err := x.Err(); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want cancelled", err)
	}
	if p, err := os.FindProcess(pid); err == nil {
		if err := p.Signal(syscall.Signal(0)); err == nil {
			t.Errorf("ffmpeg (pid %d) is still running", pid)
		}
	}
}

// TestExtractSlots checks that runs past the limit wait for a free slot.
func TestExtractSlots(t *testing.T) {
	tools := realTools(t)
	video := cueVideo(t, tools, 5)
	ts := gatedServer(t, video, 4096, make(chan struct{}))
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(context.Background())
	var runs []*Extraction
	for i := range cap(tools.extract) + 1 {
		x, err := tools.Extract(ctx, ts.URL, 0, 0, map[int]string{1: filepath.Join(t.TempDir(), fmt.Sprintf("%d.vtt", i))})
		if err != nil {
			t.Fatal(err)
		}
		runs = append(runs, x)
	}
	started := func() int {
		n := 0
		for _, x := range runs {
			if x.pid() != 0 {
				n++
			}
		}
		return n
	}
	waitFor(t, "the first runs to start", func() bool { return started() == cap(tools.extract) })
	time.Sleep(200 * time.Millisecond)
	if n := started(); n != cap(tools.extract) {
		t.Errorf("%d runs started, want %d", n, cap(tools.extract))
	}
	cancel()
	for _, x := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-x.Done()
		}()
	}
	wg.Wait()
}
