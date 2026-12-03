package library

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// makeVideo runs ffmpeg to write a Matroska file named name in a fresh
// folder, with srt (SubRip text) as its file "in.srt", and returns its path.
func makeVideo(t *testing.T, name, srt string, args ...string) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "in.srt")
	if err := os.WriteFile(in, []byte(srt), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, name)
	args = append([]string{"-loglevel", "error"}, args...)
	for i, a := range args {
		if a == "IN.SRT" {
			args[i] = in
		}
	}
	if msg, err := exec.Command(ffmpeg, append(args, "-y", out)...).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg could not make a test video: %v: %s", err, msg)
	}
	return out
}

// cues writes SubRip text with a line every second from first to last.
func cues(word string, first, last int) string {
	var b strings.Builder
	for i := first; i <= last; i++ {
		fmt.Fprintf(&b, "%d\n%s,100 --> %s,900\n%s %d\n\n", i+1, clock(i), clock(i), word, i)
	}
	return b.String()
}

// wholeTrack asks for a track at 0 until it comes whole, and returns it.
func wholeTrack(t *testing.T, s *stack, id int64, track string) string {
	t.Helper()
	a := &asker{lib: s.lib, id: id, track: track}
	var got SubtitleText
	eventually(t, "the whole track", func() bool {
		got = a.ask(t, 0)
		return got.File != ""
	})
	data, err := os.ReadFile(got.File)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestLiveSubtitlesForcedOnlyKept checks that a long video whose only text
// track has cues near the start only is extracted once, kept, and served
// whole from then on without another run.
func TestLiveSubtitlesForcedOnlyKept(t *testing.T) {
	window := liveWindow
	liveWindow = 1e6 // read on to the end without a player following
	t.Cleanup(func() { liveWindow = window })
	video := makeVideo(t, "Elephants.Dream.2006.mkv", cues("Sign", 0, 59),
		"-f", "lavfi", "-i", "testsrc2=duration=1320:size=160x90:rate=1", "-i", "IN.SRT",
		"-map", "0", "-map", "1", "-c:v", "libx264", "-g", "10", "-pix_fmt", "yuv420p", "-c:s", "srt",
		"-disposition:s:0", "forced")
	s, it := liveStack(t, video, 0, 0)

	if got := wholeTrack(t, s, it.ID, "e1"); !strings.Contains(got, "Sign 59") {
		t.Fatalf("whole track: %q", got)
	}
	eventually(t, "the run to end", func() bool { return s.lib.liveRunCount(it.ID) == 0 })
	for range 3 {
		got, err := s.lib.Subtitle(context.Background(), it.ID, "e1", Cursor{At: 30})
		if err != nil || got.File == "" {
			t.Fatalf("a kept track was not served whole: %+v, %v", got, err)
		}
		if n := s.lib.liveRunCount(it.ID); n != 0 {
			t.Fatalf("a kept track started %d runs", n)
		}
	}
}
