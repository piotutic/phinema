package library

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestLiveSubtitlesMP4 checks MP4 with timed text the way
// TestLiveSubtitlesFollowThePlayer checks Matroska: cues come while the
// middle third of the file never arrives, and a seek far ahead starts a
// run there that does not read the gap.
func TestLiveSubtitlesMP4(t *testing.T) {
	ffmpeg, _ := exec.LookPath("ffmpeg")
	video := liveVideoAs(t, ffmpeg, 300, 5, "mp4")
	st, err := os.Stat(video)
	if err != nil {
		t.Fatal(err)
	}
	s, it := liveStack(t, video, st.Size()/3, st.Size()*2/3)

	en := &asker{lib: s.lib, id: it.ID, track: "e1"}
	eventually(t, "cues from the first third", func() bool {
		got := en.ask(t, 5)
		return strings.Contains(en.cues.String(), "00:20.100 --> 00:20.900\nLine 20\n") && got.Reached > 20
	})
	if strings.Contains(en.cues.String(), "Line 200\n") {
		t.Fatal("cues from past the gap")
	}
	first := s.lib.liveRunOf(it.ID)

	eventually(t, "cues after the seek", func() bool {
		en.ask(t, 250)
		return strings.Contains(en.cues.String(), "04:10.100 --> 04:10.900\nLine 250\n")
	})
	second := s.lib.liveRunOf(it.ID)
	if second == first || second.x.From != 240 {
		t.Fatalf("run after the seek: from %v", second.x.From)
	}
	if strings.Contains(en.cues.String(), "Line 150\n") {
		t.Error("the run after the seek read the gap")
	}
}
