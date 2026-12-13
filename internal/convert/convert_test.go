package convert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/settings"
)

// tools returns the paths of ffmpeg and ffprobe, or skips the test.
func tools(t *testing.T) (ffmpeg, ffprobe string) {
	t.Helper()
	ffmpeg, err1 := exec.LookPath("ffmpeg")
	ffprobe, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		t.Skip("ffmpeg or ffprobe not installed")
	}
	return ffmpeg, ffprobe
}

// makeVideo writes a synthetic video with ffmpeg, or skips the test when
// the local ffmpeg cannot (it lacks an encoder).
func makeVideo(t *testing.T, name string, args ...string) string {
	t.Helper()
	ffmpeg, _ := tools(t)
	out := filepath.Join(t.TempDir(), name)
	args = append(append([]string{"-loglevel", "error"}, args...), "-y", out)
	if msg, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg could not make %s: %v: %s", name, err, msg)
	}
	return out
}

// Synthetic sources: a test picture and tones.
func picture(seconds int, size string) []string {
	return []string{"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=duration=%d:size=%s:rate=24", seconds, size)}
}

func tone(seconds, freq int) []string {
	return []string{"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:duration=%d", freq, seconds)}
}

// aspAC3 is MPEG-4 ASP video with 5.1 AC-3 sound in Matroska: neither
// stream plays in Chromium or Firefox.
func aspAC3(t *testing.T, seconds int) string {
	args := append(picture(seconds, "320x240"), tone(seconds, 440)...)
	return makeVideo(t, "asp-ac3.mkv", append(args,
		"-c:v", "mpeg4", "-q:v", "5", "-c:a", "ac3", "-ac", "6", "-b:a", "192k")...)
}

// h264AC3 is H.264 with a keyframe every two seconds and AC-3 sound.
func h264AC3(t *testing.T, seconds int) string {
	args := append(picture(seconds, "320x240"), tone(seconds, 440)...)
	return makeVideo(t, "h264-ac3.mkv", append(args,
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "48", "-pix_fmt", "yuv420p", "-c:a", "ac3")...)
}

// fileSource serves video files the way the server's stream endpoint does,
// pacing reads that name a session.
type fileSource struct {
	m       *Manager
	ffprobe string
	files   map[int64]string
	srv     *httptest.Server
}

func (f *fileSource) ConvertSource(ctx context.Context, item int64) (media.Info, string, error) {
	file, ok := f.files[item]
	if !ok {
		return media.Info{}, "", errors.New("no such item")
	}
	out, err := exec.CommandContext(ctx, f.ffprobe, "-v", "error", "-print_format", "json",
		"-show_format", "-show_streams", file).Output()
	if err != nil {
		return media.Info{}, "", err
	}
	info, err := media.Parse(out, file)
	return info, f.srv.URL + "/" + strconv.FormatInt(item, 10), err
}

func (f *fileSource) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	item, _ := strconv.ParseInt(strings.Trim(r.URL.Path, "/"), 10, 64)
	file, err := os.Open(f.files[item])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	var content io.ReadSeeker = file
	if sid := r.URL.Query().Get("session"); sid != "" {
		if content, err = f.m.Pace(r.Context(), sid, file); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	http.ServeContent(w, r, "", time.Time{}, content)
}

// startManager starts a Manager over the given files (item ids from 1) with
// the given environment for its settings.
func startManager(t *testing.T, lim limits, files []string, env ...string) (*Manager, string) {
	t.Helper()
	ffmpeg, ffprobe := tools(t)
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
	src := &fileSource{ffprobe: ffprobe, files: map[int64]string{}}
	for i, f := range files {
		src.files[int64(i+1)] = f
	}
	dir := filepath.Join(t.TempDir(), "sessions")
	m, err := newManager(Options{
		Tools: media.NewTools(ffmpeg, ffprobe), Source: src, Dir: dir, Settings: cfg,
		Logger: slog.New(slog.DiscardHandler),
	}, lim)
	if err != nil {
		t.Fatal(err)
	}
	src.m = m
	src.srv = httptest.NewServer(src)
	t.Cleanup(func() {
		m.Close()
		src.srv.Close()
	})
	return m, dir
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// ready waits for a session's first segment.
func ready(t *testing.T, m *Manager, id string) Info {
	t.Helper()
	var in Info
	eventually(t, "the first segment", func() bool {
		var err error
		in, err = m.Status(id)
		if err != nil || in.State == stateFailed {
			t.Fatalf("status: %+v, %v", in, err)
		}
		return in.Ready
	})
	return in
}

type stream struct {
	Codec    string `json:"codec_name"`
	Type     string `json:"codec_type"`
	Profile  string `json:"profile"`
	PixFmt   string `json:"pix_fmt"`
	Height   int    `json:"height"`
	Channels int    `json:"channels"`
}

// output probes a session's init segment and first media segment joined,
// the way a player reads them.
func output(t *testing.T, m *Manager, id string) []stream {
	t.Helper()
	return streamOutput(t, m, id, "", "init.mp4")
}

// streamOutput is output for one stream of a session: "" for the muxed
// layout, "video" or "audio" for separate streams, with its init file.
func streamOutput(t *testing.T, m *Manager, id, which, init string) []stream {
	t.Helper()
	_, ffprobe := tools(t)
	var data []byte
	for _, name := range []string{init, "seg0.m4s"} {
		file, err := m.File(id, which, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, b...)
	}
	joined := filepath.Join(t.TempDir(), "first.mp4")
	if err := os.WriteFile(joined, data, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(ffprobe, "-v", "error", "-print_format", "json", "-show_streams", joined).Output()
	if err != nil {
		t.Fatal(err)
	}
	var res struct{ Streams []stream }
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	return res.Streams
}

func TestTranscodesVideoAndAudio(t *testing.T) {
	m, _ := startManager(t, defaultLimits, []string{aspAC3(t, 30)})
	for _, start := range []float64{0, 13} {
		in, err := m.Start(context.Background(), Request{Item: 1, Start: start, Audio: -1})
		if err != nil {
			t.Fatal(err)
		}
		if in.Start != start || in.Video != "transcode" || in.Audio != "transcode" || in.Height != 0 {
			t.Errorf("start %v: %+v", start, in)
		}
		in = ready(t, m, in.ID)
		if in.From != start || in.To <= start {
			t.Errorf("start %v: serves %v to %v", start, in.From, in.To)
		}
		streams := output(t, m, in.ID)
		if len(streams) != 2 || streams[0].Codec != "h264" || streams[0].PixFmt != "yuv420p" ||
			streams[1].Codec != "aac" || streams[1].Channels != 2 {
			t.Errorf("start %v: output streams %+v, want H.264 and stereo AAC", start, streams)
		}
		if err := m.Stop(in.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCopiesVideoFromAKeyframe(t *testing.T) {
	m, _ := startManager(t, defaultLimits, []string{h264AC3(t, 30)})
	in, err := m.Start(context.Background(), Request{Item: 1, Start: 7, Audio: -1})
	if err != nil {
		t.Fatal(err)
	}
	// Keyframes are two seconds apart, so the copy starts at 6.
	if math.Abs(in.Start-6) > 0.01 || in.Video != "copy" || in.Audio != "transcode" {
		t.Errorf("session: %+v, want copied video from 6 s and transcoded audio", in)
	}
	ready(t, m, in.ID)
	streams := output(t, m, in.ID)
	if len(streams) != 2 || streams[0].Codec != "h264" || streams[1].Codec != "aac" || streams[1].Channels != 2 {
		t.Errorf("output streams %+v", streams)
	}

	// A lower quality converts the video as well.
	low, err := m.Start(context.Background(), Request{Item: 1, Start: 7, Audio: -1, Quality: "480p", Replace: in.ID})
	if err != nil {
		t.Fatal(err)
	}
	if low.Start != 7 || low.Video != "transcode" || low.Height != 0 {
		t.Errorf("480p of 240p video: %+v, want a transcode at the source's height", low)
	}
}

func TestAudioTrackSelection(t *testing.T) {
	// Track 1: mono AAC, the default. Track 2: 5.1 AC-3 with a tone in the
	// centre channel only.
	args := append(picture(12, "320x240"), tone(12, 440)...)
	args = append(args, tone(12, 1000)...)
	file := makeVideo(t, "two-tracks.mkv", append(args,
		"-filter_complex", "[2:a]pan=5.1|FC=c0[surround]",
		"-map", "0:v", "-map", "1:a", "-map", "[surround]",
		"-c:v", "mpeg4", "-c:a:0", "aac", "-ac:a:0", "1", "-c:a:1", "ac3")...)
	m, _ := startManager(t, defaultLimits, []string{file})

	def, err := m.Start(context.Background(), Request{Item: 1, Audio: -1})
	if err != nil {
		t.Fatal(err)
	}
	if def.Audio != "copy" {
		t.Errorf("default track: audio %q, want the AAC copied", def.Audio)
	}
	ready(t, m, def.ID)
	if s := output(t, m, def.ID); len(s) != 2 || s[1].Channels != 1 {
		t.Errorf("default track: %+v, want the mono track", s)
	}

	second, err := m.Start(context.Background(), Request{Item: 1, Audio: 2, Replace: def.ID})
	if err != nil {
		t.Fatal(err)
	}
	if second.Audio != "transcode" {
		t.Errorf("second track: audio %q", second.Audio)
	}
	ready(t, m, second.ID)
	streams := output(t, m, second.ID)
	if len(streams) != 2 || streams[1].Channels != 2 {
		t.Fatalf("second track: %+v, want stereo", streams)
	}
	// The centre channel lands in both front channels, equally.
	left, right := channelLevels(t, m, second.ID)
	if left < -30 || math.Abs(left-right) > 0.5 {
		t.Errorf("centre-only 5.1 downmixed to %.1f dB left, %.1f dB right", left, right)
	}

	if _, err := m.Start(context.Background(), Request{Item: 1, Audio: 7}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a track that does not exist: %v", err)
	}
}

// channelLevels measures the RMS level of the two channels of a session's
// first segment, in dB.
func channelLevels(t *testing.T, m *Manager, id string) (left, right float64) {
	t.Helper()
	ffmpeg, _ := tools(t)
	init, _ := m.File(id, "", "init.mp4")
	seg, _ := m.File(id, "", "seg0.m4s")
	a, _ := os.ReadFile(init)
	b, _ := os.ReadFile(seg)
	joined := filepath.Join(t.TempDir(), "audio.mp4")
	if err := os.WriteFile(joined, append(a, b...), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(ffmpeg, "-nostdin", "-i", joined, "-map", "0:a", "-af", "astats=measure_overall=none",
		"-f", "null", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	levels := regexp.MustCompile(`RMS level dB: (-?[\d.]+|-inf)`).FindAllStringSubmatch(string(out), -1)
	if len(levels) != 2 {
		t.Fatalf("astats: %s", out)
	}
	parse := func(s string) float64 {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return math.Inf(-1)
		}
		return f
	}
	return parse(levels[0][1]), parse(levels[1][1])
}

func TestThrottleHoldsNearThePlayer(t *testing.T) {
	// High bit rate, so the input outgrows what sockets and ffmpeg buffer.
	args := append(picture(150, "640x360"), tone(150, 440)...)
	file := makeVideo(t, "busy.mkv", append(args, "-c:v", "mpeg4", "-b:v", "8M", "-c:a", "ac3")...)
	lim := defaultLimits
	lim.ahead = 12
	m, _ := startManager(t, lim, []string{file})
	in, err := m.Start(context.Background(), Request{Item: 1, Audio: -1, Quality: "480p"})
	if err != nil {
		t.Fatal(err)
	}
	ready(t, m, in.ID)

	// Nobody asks for segments: the session stops a little past the limit.
	var held Info
	eventually(t, "the conversion to be held back", func() bool {
		before, _ := m.Status(in.ID)
		time.Sleep(1500 * time.Millisecond)
		held, _ = m.Status(in.ID)
		return held.To == before.To && held.To > 0
	})
	t.Logf("held at %.0f s", held.To)
	if held.To > 60 || held.State != stateRunning || held.Slow != "" {
		t.Fatalf("held at %+v, want well short of the file's 150 s", held)
	}

	// Asking for the last segment made lets it go on, as far again.
	last := int(held.To/media.SegmentSeconds) - 1
	if _, err := m.File(in.ID, "", fmt.Sprintf("seg%d.m4s", last)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the conversion to go on", func() bool {
		now, _ := m.Status(in.ID)
		return now.To >= held.To+lim.ahead-media.SegmentSeconds
	})
}

// A held session for Apple's player goes on adding segments, a little
// faster than real time, rather than stopping or running free.
func TestNativeSessionGrowsWhileHeld(t *testing.T) {
	args := append(picture(150, "640x360"), tone(150, 440)...)
	file := makeVideo(t, "busy.mkv", append(args, "-c:v", "mpeg4", "-b:v", "8M", "-c:a", "ac3")...)
	lim := defaultLimits
	lim.ahead = 12
	m, _ := startManager(t, lim, []string{file})
	in, err := m.Start(context.Background(), Request{Item: 1, Audio: -1, Quality: "480p", Native: true})
	if err != nil {
		t.Fatal(err)
	}
	ready(t, m, in.ID)
	if _, err := m.File(in.ID, "video", "seg0.m4s"); err != nil {
		t.Fatal(err)
	}

	// Once past the limit, every few seconds adds a segment or two.
	growth := func() float64 {
		before, _ := m.Status(in.ID)
		time.Sleep(5 * time.Second)
		after, _ := m.Status(in.ID)
		return after.To - before.To
	}
	eventually(t, "the session to be held but growing", func() bool {
		first := growth()
		if first <= 0 || first > 10 {
			return false
		}
		second := growth()
		t.Logf("grew %.1f s, then %.1f s, in 5 s each", first, second)
		return second > 0 && second <= 10
	})
}

func TestOldSegmentsAreDeleted(t *testing.T) {
	lim := defaultLimits
	lim.behind = 8
	m, dir := startManager(t, lim, []string{aspAC3(t, 40)})
	in, err := m.Start(context.Background(), Request{Item: 1, Audio: -1})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the whole file", func() bool {
		in, _ = m.Status(in.ID)
		return in.State == stateDone
	})
	if _, err := m.File(in.ID, "", "seg8.m4s"); err != nil {
		t.Fatal(err)
	}
	// Segment 8 starts at 32 s: segments that ended before 24 s go, the
	// one from 20 s to 24 s stays.
	eventually(t, "old segments to be deleted", func() bool {
		in, _ = m.Status(in.ID)
		return in.From > 0
	})
	if math.Abs(in.From-20) > 0.1 {
		t.Errorf("serves from %v s, want 20", in.From)
	}
	for n := 0; n < 5; n++ {
		if _, err := os.Stat(filepath.Join(dir, in.ID, fmt.Sprintf("seg%d.m4s", n))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("segment %d still there: %v", n, err)
		}
	}
	if _, err := m.File(in.ID, "", "seg2.m4s"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted segment: %v", err)
	}
	if _, err := m.File(in.ID, "", "seg5.m4s"); err != nil {
		t.Errorf("a kept segment: %v", err)
	}
}

func TestSessionsEnd(t *testing.T) {
	lim := defaultLimits
	lim.idle = 600 * time.Millisecond
	m, dir := startManager(t, lim, []string{aspAC3(t, 600)})

	// Explicitly, in the middle of converting.
	in, err := m.Start(context.Background(), Request{Item: 1, Audio: -1})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := m.get(in.ID)
	ready(t, m, in.ID)
	if err := m.Stop(in.ID); err != nil {
		t.Fatal(err)
	}
	assertEnded(t, m, s, dir)

	// When nobody asks about it.
	in, err = m.Start(context.Background(), Request{Item: 1, Audio: -1})
	if err != nil {
		t.Fatal(err)
	}
	s, _ = m.get(in.ID)
	eventually(t, "the idle session to end", func() bool {
		_, err := m.get(in.ID) // unlike Status, does not keep it alive
		return errors.Is(err, ErrNotFound)
	})
	assertEnded(t, m, s, dir)

	// All of them at shutdown, and the folder with them.
	in, err = m.Start(context.Background(), Request{Item: 1, Audio: -1})
	if err != nil {
		t.Fatal(err)
	}
	s, _ = m.get(in.ID)
	m.Close()
	assertEnded(t, m, s, dir)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("session folder after Close: %v", err)
	}
}

// assertEnded checks that a session's ffmpeg has exited, its files are
// gone and it no longer counts against the limit.
func assertEnded(t *testing.T, m *Manager, s *session, dir string) {
	t.Helper()
	select {
	case <-s.done:
	default:
		t.Error("ffmpeg still running")
	}
	if _, err := os.Stat(filepath.Join(dir, s.id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("session files: %v", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running != 0 {
		t.Errorf("%d conversions counted as running", m.running)
	}
}

func TestStartupClearsOldSessions(t *testing.T) {
	_, ffprobe := tools(t)
	dir := filepath.Join(t.TempDir(), "sessions")
	stale := filepath.Join(dir, "0123", "seg0.m4s")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _ := settings.New(func(string) (string, bool) { return "", false })
	m, err := New(Options{Tools: media.NewTools("", ffprobe), Dir: dir, Settings: cfg})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file from an earlier run: %v", err)
	}
}

func TestConcurrencyCap(t *testing.T) {
	m, _ := startManager(t, defaultLimits, []string{aspAC3(t, 600)}, "PHINEMA_MAX_CONVERSIONS", "1")
	first, err := m.Start(context.Background(), Request{Item: 1, Audio: -1})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Start(context.Background(), Request{Item: 1, Start: 60, Audio: -1})
	if !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "1 video is already converting") {
		t.Fatalf("over the limit: %v", err)
	}
	// Replacing one's own session is a switch, not a second conversion.
	second, err := m.Start(context.Background(), Request{Item: 1, Start: 60, Audio: -1, Replace: first.ID})
	if err != nil {
		t.Fatalf("replacing: %v", err)
	}
	if _, err := m.Status(first.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the replaced session: %v", err)
	}
	if err := m.Stop(second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(context.Background(), Request{Item: 1, Audio: -1}); err != nil {
		t.Errorf("after stopping: %v", err)
	}
}

func TestWithoutFFmpegOrWhenOff(t *testing.T) {
	cfg, _ := settings.New(func(string) (string, bool) { return "", false })
	m, err := New(Options{Tools: media.NewTools("", ""), Dir: filepath.Join(t.TempDir(), "s"), Settings: cfg})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if m.Available() {
		t.Error("available without ffmpeg")
	}
	if _, err := m.Start(context.Background(), Request{Item: 1, Audio: -1}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("start without ffmpeg: %v", err)
	}

	off, _ := startManager(t, defaultLimits, nil, "PHINEMA_CONVERSION", "false")
	if off.Available() {
		t.Error("available when turned off")
	}
	if _, err := off.Start(context.Background(), Request{Item: 1, Audio: -1}); !errors.Is(err, ErrOff) {
		t.Errorf("start when off: %v", err)
	}
}

func TestFileNames(t *testing.T) {
	m, _ := startManager(t, defaultLimits, []string{aspAC3(t, 10)})
	in, err := m.Start(context.Background(), Request{Item: 1, Audio: -1})
	if err != nil {
		t.Fatal(err)
	}
	ready(t, m, in.ID)
	for _, name := range []string{"init.mp4", "seg0.m4s"} {
		if _, err := m.File(in.ID, "", name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"", "index.m3u8", "../index.m3u8", "..", "seg0.m4s/..", "seg-1.m4s", "seg0.ts",
		"seg1234567.m4s", "seg999.m4s", "/etc/passwd", "init.mp4.tmp", "seg0.m4s\x00"} {
		if _, err := m.File(in.ID, "", name); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if _, err := m.File("../"+in.ID, "", "init.mp4"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a session id that is a path: %v", err)
	}
	// A muxed session has no separate streams.
	if _, err := m.File(in.ID, "video", "seg0.m4s"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a video stream of a muxed session: %v", err)
	}
	if _, err := m.Playlist(context.Background(), in.ID, "audio"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an audio playlist of a muxed session: %v", err)
	}
	pl, err := m.Playlist(context.Background(), in.ID, "")
	if err != nil || !strings.HasPrefix(string(pl), "#EXTM3U\n"+startTag+"\n") {
		t.Errorf("playlist: %v\n%s", err, pl)
	}
}

func TestParsePlaylist(t *testing.T) {
	p := parsePlaylist([]byte("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-MAP:URI=\"init.mp4\"\n" +
		"#EXTINF:4.000000,\nseg0.m4s\n#EXTINF:3.5,\nseg1.m4s\n#EXTINF:4,\n../evil\n#EXTINF:2,\nseg3.m4s\n#EXT-X-ENDLIST\n"))
	want := []segment{{0, 0, 4}, {1, 4, 7.5}, {3, 7.5, 9.5}}
	if !p.ended || len(p.segments) != len(want) {
		t.Fatalf("%+v", p)
	}
	for i, s := range want {
		if p.segments[i] != s {
			t.Errorf("segment %d = %+v, want %+v", i, p.segments[i], s)
		}
	}
	if p.produced() != 9.5 {
		t.Errorf("produced %v", p.produced())
	}
}

// Apple's player gets picture and sound as separate streams, each with its
// own playlist, init file and segments, under a multivariant playlist.
func TestSeparateStreams(t *testing.T) {
	m, _ := startManager(t, defaultLimits, []string{h264AC3(t, 20)})
	ctx := context.Background()
	in, err := m.Start(ctx, Request{Item: 1, Audio: -1, Native: true, Plays: []string{"ac3"}})
	if err != nil {
		t.Fatal(err)
	}
	in = ready(t, m, in.ID)
	if in.Video != "copy" || in.Audio != "copy" {
		t.Errorf("session: %+v", in)
	}
	top, err := m.Playlist(ctx, in.ID, "")
	if err != nil || !strings.Contains(string(top), "#EXT-X-STREAM-INF") || strings.Contains(string(top), startTag) {
		t.Errorf("multivariant playlist: %v\n%s", err, top)
	}
	for _, stream := range []string{"video", "audio"} {
		pl, err := m.Playlist(ctx, in.ID, stream)
		if err != nil || !strings.HasPrefix(string(pl), "#EXTM3U\n"+startTag+"\n") || !strings.Contains(string(pl), "\nseg0.m4s\n") {
			t.Errorf("%s playlist: %v\n%s", stream, err, pl)
		}
	}
	if s := streamOutput(t, m, in.ID, "video", "init_video.mp4"); len(s) != 1 || s[0].Codec != "h264" {
		t.Errorf("video stream: %+v", s)
	}
	if s := streamOutput(t, m, in.ID, "audio", "init_audio.mp4"); len(s) != 1 || s[0].Codec != "ac3" {
		t.Errorf("audio stream: %+v", s)
	}
	for _, bad := range [][2]string{{"", "init.mp4"}, {"", "seg0.m4s"}, {"video", "init_audio.mp4"},
		{"video", "init.mp4"}, {"video", "index.m3u8"}, {"subs", "seg0.m4s"}, {"../x", "seg0.m4s"}, {"video/..", "seg0.m4s"}} {
		if _, err := m.File(in.ID, bad[0], bad[1]); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s/%s: %v", bad[0], bad[1], err)
		}
	}
	if _, err := m.Playlist(ctx, in.ID, "subs"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown stream's playlist: %v", err)
	}
}

// The video stream paces and prunes a session with separate streams; the
// audio stream, cut on its own timeline, follows it by time.
func TestSeparateAudioFollowsVideo(t *testing.T) {
	lim := defaultLimits
	lim.behind = 8
	m, dir := startManager(t, lim, []string{h264AC3(t, 40)})
	in, err := m.Start(context.Background(), Request{Item: 1, Audio: -1, Native: true})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the whole file", func() bool {
		in, _ = m.Status(in.ID)
		return in.State == stateDone
	})
	s, err := m.get(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	requested := func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.main.requested
	}

	if _, err := m.File(in.ID, "audio", "seg9.m4s"); err != nil {
		t.Fatal(err)
	}
	s.refresh()
	if now, _ := m.Status(in.ID); requested() != -1 || now.From != in.From {
		t.Fatalf("an audio request moved the player: requested %d, from %v", requested(), now.From)
	}

	if _, err := m.File(in.ID, "video", "seg8.m4s"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "old segments to be deleted", func() bool {
		in, _ = m.Status(in.ID)
		return in.From > 0
	})
	from := in.From - in.Start
	data, err := os.ReadFile(filepath.Join(dir, in.ID, "audio", "index.m3u8"))
	if err != nil {
		t.Fatal(err)
	}
	deleted := 0
	for _, seg := range parsePlaylist(data).segments {
		_, err := os.Stat(filepath.Join(dir, in.ID, "audio", fmt.Sprintf("seg%d.m4s", seg.index)))
		gone := errors.Is(err, os.ErrNotExist)
		switch {
		case gone && seg.end > from+0.01:
			t.Errorf("audio segment %d (%.2f-%.2f s) deleted, video kept from %.2f s", seg.index, seg.start, seg.end, from)
		case !gone && seg.end <= from-0.01:
			t.Errorf("audio segment %d (%.2f-%.2f s) kept, video kept from %.2f s", seg.index, seg.start, seg.end, from)
		}
		if gone {
			deleted++
		}
	}
	if deleted == 0 {
		t.Error("no audio segment deleted")
	}
}

// A session with separate streams is ready once both streams list a
// segment and the multivariant playlist names a stream, not before.
func TestReadyWaitsForEveryPlaylist(t *testing.T) {
	dir := t.TempDir()
	s := &session{dir: dir, lim: defaultLimits, state: stateStarting, plan: media.Plan{AudioIndex: 1}}
	s.main, s.audio = layout(dir, true)
	list := "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4.000000,\nseg0.m4s\n"
	for _, step := range []struct {
		file, data string
		ready      bool
	}{
		{"video/index.m3u8", list, false},
		{"index.m3u8", "#EXTM3U\n", false},
		{"index.m3u8", "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\n", false},
		// The sound may lag the picture: not ready while it lists nothing.
		{"index.m3u8", "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nvideo/index.m3u8\n", false},
		{"audio/index.m3u8", list, true},
	} {
		path := filepath.Join(dir, step.file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(step.data), 0o644); err != nil {
			t.Fatal(err)
		}
		s.refresh()
		if got := s.info().Ready; got != step.ready {
			t.Errorf("after %s %q: ready %v, want %v", step.file, step.data, got, step.ready)
		}
	}
}

// Over the disk limit, video is cut up to the segment the player asked for
// last. Apple's player fetches sound on its own, so sound it has not asked
// for yet stays, however far the video was cut.
func TestDiskLimitKeepsUnfetchedAudio(t *testing.T) {
	dir := t.TempDir()
	lim := defaultLimits
	lim.maxBytes = 1
	s := &session{dir: dir, lim: lim, state: stateStarting, plan: media.Plan{AudioIndex: 1}}
	s.main, s.audio = layout(dir, true)
	var list strings.Builder
	list.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:4\n")
	for n := range 6 {
		fmt.Fprintf(&list, "#EXTINF:4.000000,\nseg%d.m4s\n", n)
	}
	files := map[string]string{"index.m3u8": "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nvideo/index.m3u8\n"}
	for _, stream := range []string{"video", "audio"} {
		files[stream+"/index.m3u8"] = list.String()
		for n := range 6 {
			files[fmt.Sprintf("%s/seg%d.m4s", stream, n)] = strings.Repeat("x", 100)
		}
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.refresh()
	if !s.segment(s.audio, 2) || !s.segment(&s.main, 5) {
		t.Fatal("segments not served")
	}
	s.refresh()
	for n := range 6 {
		_, err := os.Stat(filepath.Join(dir, "audio", fmt.Sprintf("seg%d.m4s", n)))
		if n >= 2 && err != nil {
			t.Errorf("audio segment %d, not fetched yet, was deleted: %v", n, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "video", "seg4.m4s")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("video before the one asked for is kept over the limit: %v", err)
	}
}

// A conversion that ends with picture but no sound, as when the chosen
// audio track ends before the start, fails; with separate streams it would
// otherwise never be ready, and the player would wait for it forever.
func TestSeparateWithoutAudioFails(t *testing.T) {
	dir := t.TempDir()
	s := &session{dir: dir, lim: defaultLimits, state: stateStarting, plan: media.Plan{AudioIndex: 1}, ctx: context.Background()}
	s.main, s.audio = layout(dir, true)
	for name, data := range map[string]string{
		"index.m3u8":       "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nvideo/index.m3u8\n",
		"video/index.m3u8": "#EXTM3U\n#EXTINF:4.000000,\nseg0.m4s\n#EXT-X-ENDLIST\n",
		"audio/index.m3u8": "#EXTM3U\n#EXT-X-ENDLIST\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.finish(nil)
	if in := s.info(); in.State != stateFailed || in.Error == "" || in.Ready {
		t.Errorf("ended without audio: %+v", in)
	}
}

// While held, a session for Apple's player may still read its input at a set
// rate, with at most a second's worth saved up.
func TestHeldSessionTrickles(t *testing.T) {
	for _, tc := range []struct {
		name      string
		rate      float64 // bytes a second; 0 unless Apple's player
		requested int
		full      bool // over the disk limit
		spent     int
		since     time.Duration
		want      bool
	}{
		{"hls.js player", 0, 10, false, 0, time.Second, false},
		{"Apple's player that never asked", 1000, -1, false, 0, time.Second, false},
		{"Apple's player, over the disk limit", 1000, 10, true, 0, time.Second, false},
		{"Apple's player, a second later", 1000, 10, false, 0, time.Second, true},
		{"Apple's player, read more than it earned", 1000, 10, false, 5000, time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &session{lim: defaultLimits, trickle: tc.rate}
			s.main.requested = tc.requested
			if tc.full {
				s.bytes = s.lim.maxBytes + 1
			}
			s.budgetAt = time.Now().Add(-tc.since)
			s.spend(tc.spent)
			if got := s.trickles(); got != tc.want {
				t.Errorf("trickles = %v, want %v", got, tc.want)
			}
		})
	}

	// An hour held saves up only a second's worth.
	s := &session{lim: defaultLimits, trickle: 1000, budgetAt: time.Now().Add(-time.Hour)}
	s.main.requested = 10
	if !s.trickles() {
		t.Fatal("no reading after an hour held")
	}
	s.spend(1500)
	if s.trickles() {
		t.Error("read 1.5 s worth at once after an hour held")
	}
}

func TestTrickleRate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		native  bool
		bitrate int64
		want    float64
	}{
		{"hls.js player", false, 8000, 0},
		{"Apple's player", true, 8000, 1250},
		{"Apple's player, bit rate unknown", true, 0, 0},
	} {
		if got := trickleRate(Request{Native: tc.native}, media.Info{Bitrate: tc.bitrate}); got != tc.want {
			t.Errorf("%s: %v bytes a second, want %v", tc.name, got, tc.want)
		}
	}
}
