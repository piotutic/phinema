package library

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// TestLiveSubtitlesLongerThanVideo checks that a run is kept, and never
// reported failed, when the sound goes on after the picture and the
// subtitles end: the run's progress stops short of the file's length.
func TestLiveSubtitlesLongerThanVideo(t *testing.T) {
	video := makeVideo(t, "Pioneer.One.2010.mkv", cues("Line", 0, 50),
		"-f", "lavfi", "-i", "testsrc2=duration=60:size=160x90:rate=5", "-f", "lavfi", "-i", "sine=duration=75",
		"-i", "IN.SRT", "-map", "0", "-map", "1", "-map", "2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-c:s", "srt")
	s, it := liveStack(t, video, 0, 0)
	// The exact times are not checked: with a sound track, some ffmpeg
	// versions start the file a few milliseconds late (the encoder's lead-in)
	// and every cue moves with it.
	last := regexp.MustCompile(`00:50\.\d{3} --> 00:50\.\d{3}\nLine 50`)
	if got := wholeTrack(t, s, it.ID, "e2"); !last.MatchString(got) {
		t.Fatalf("whole track: %q", got)
	}
	if m, err := s.lib.Media(context.Background(), it.ID); err != nil || m.Extraction.State != extractReady {
		t.Errorf("extraction: %+v, %v", m.Extraction, err)
	}
}

// notKept asks for a track from the start until its run's ffmpeg has ended,
// checks that nothing was kept as the whole track and that the run, which
// did not read the whole file, never said it was done; it returns the
// asker, which followed that run.
func notKept(t *testing.T, s *stack, id int64) *asker {
	t.Helper()
	a := &asker{lib: s.lib, id: id, track: "e1"}
	var r *liveRun
	eventually(t, "the run to end", func() bool {
		got := a.ask(t, 0)
		if got.File != "" {
			t.Fatal("a run that did not read the whole file was kept")
		}
		if got.State == liveDone {
			t.Fatal("a run that did not read the whole file is done")
		}
		if r = s.lib.liveRunOf(id); r == nil {
			return false
		}
		select {
		case <-r.x.Done():
			return true
		default:
			return false
		}
	})
	if got := a.ask(t, 0); got.State == liveDone || r.failed() {
		t.Errorf("after its ffmpeg ended cleanly: state %q, failed %v", got.State, r.failed())
	}
	if _, err := os.Stat(s.lib.subtitleFile(id, "e1")); !os.IsNotExist(err) {
		t.Errorf("subtitle file: %v", err)
	}
	if m, _ := s.lib.Media(context.Background(), id); m.Extraction.State == extractReady {
		t.Error("reported extracted")
	}
	return a
}

// TestLiveSubtitlesCutShortNotKept checks that a run whose stream ended
// early, as when the server goes away, is not kept, though ffmpeg ends
// without error.
func TestLiveSubtitlesCutShortNotKept(t *testing.T) {
	ffmpeg, _ := exec.LookPath("ffmpeg")
	video := liveVideo(t, ffmpeg, 20, 5)
	st, err := os.Stat(video)
	if err != nil {
		t.Fatal(err)
	}
	streamCut.Store(st.Size() / 2)
	t.Cleanup(func() { streamCut.Store(0) })
	s, it := liveStack(t, video, 0, 0)
	notKept(t, s, it.ID)
}

// TestLiveSubtitlesReadErrorNotKept checks that a run whose stream failed
// part-way is not kept, and that once the stream is healthy again a player
// past the failure gets a new run and its cues.
func TestLiveSubtitlesReadErrorNotKept(t *testing.T) {
	ffmpeg, _ := exec.LookPath("ffmpeg")
	video := liveVideo(t, ffmpeg, 60, 5)
	st, err := os.Stat(video)
	if err != nil {
		t.Fatal(err)
	}
	streamFail.Store(st.Size() / 2)
	t.Cleanup(func() { streamFail.Store(0) })
	s, it := liveStack(t, video, 0, 0)
	a := notKept(t, s, it.ID)
	cut := a.run

	streamFail.Store(0)
	eventually(t, "cues past the failure", func() bool {
		got := a.ask(t, 45)
		if got.Run == cut && got.State == liveDone {
			t.Fatal("the cut run answered done past the failure")
		}
		return strings.Contains(a.cues.String(), "00:45.100 --> 00:45.900\nLine 45\n")
	})
	if a.run == cut {
		t.Error("the cues past the failure came from the cut run")
	}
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
