package library

import (
	"os/exec"
	"testing"
	"time"
)

// TestLiveSubtitlesPaced checks that a run reads no further than the pacing
// window past its players, follows them as they move on, and that a jump
// past the window starts a new run there instead of reading the gap.
func TestLiveSubtitlesPaced(t *testing.T) {
	window := liveWindow
	liveWindow = 20
	streamRate = 200 << 10 // about 25 s of this video a second
	t.Cleanup(func() { liveWindow, streamRate = window, 0 })
	ffmpeg, _ := exec.LookPath("ffmpeg")
	s, it := liveStack(t, liveVideo(t, ffmpeg, 300, 5), 0, 0)

	en := &asker{lib: s.lib, id: it.ID, track: "e1"}
	var got SubtitleText
	eventually(t, "the run to reach the window", func() bool {
		got = en.ask(t, 5)
		return got.Reached >= 20
	})
	first := s.lib.liveRunOf(it.ID)
	for range 15 {
		en.ask(t, 5)
		time.Sleep(100 * time.Millisecond)
	}
	// ffmpeg reads a little past what it has handled; a few seconds of
	// this video is a few KB.
	if got = en.ask(t, 5); got.Reached > 5+20+15 || got.State != "running" {
		t.Fatalf("held run: reached %v, state %q; want held near %v", got.Reached, got.State, 5+20)
	}

	// The player moves on, and the run with it.
	eventually(t, "the run to follow the player", func() bool {
		got = en.ask(t, 40)
		return got.Reached >= 55
	})
	if s.lib.liveRunOf(it.ID) != first {
		t.Fatal("a move within reach started a new run")
	}

	// A jump past the window: a new run there.
	got = en.ask(t, 200)
	second := s.lib.liveRunOf(it.ID)
	if second == first || second.x.From != 190 {
		t.Fatalf("after a jump: run from %v", second.x.From)
	}

	// A run that reads to the end says so.
	eventually(t, "the run to finish", func() bool {
		got = en.ask(t, 290)
		return got.State == "done"
	})
}
