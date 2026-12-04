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

// TestLiveSubtitlesPacedToPresentPlayers checks that a player who asked
// once further on and left does not keep pulling the run ahead of the one
// still watching.
func TestLiveSubtitlesPacedToPresentPlayers(t *testing.T) {
	window := liveWindow
	liveWindow = 20
	streamRate = 200 << 10
	t.Cleanup(func() { liveWindow, streamRate = window, 0 })
	ffmpeg, _ := exec.LookPath("ffmpeg")
	s, it := liveStack(t, liveVideo(t, ffmpeg, 300, 5), 0, 0)

	b := &asker{lib: s.lib, id: it.ID, track: "e1", player: "b"}
	eventually(t, "the run to reach the window", func() bool { return b.ask(t, 10).Reached >= 25 })
	// Another player asks once, within the run's reach, and goes.
	a := &asker{lib: s.lib, id: it.ID, track: "e1", player: "a"}
	if got := a.ask(t, 50); got.Run != b.run {
		t.Fatalf("the passing player got another run")
	}
	for range 20 {
		b.ask(t, 10)
		time.Sleep(100 * time.Millisecond)
	}
	// Held at 10 + 20, give or take a second of reading between progress
	// reports; the player who left would allow 50 + 20.
	if r := b.ask(t, 10).Reached; r >= 62 {
		t.Errorf("reached %v: the player who left still paces the run", r)
	}
	s.lib.mu.Lock()
	defer s.lib.mu.Unlock()
	for _, r := range s.lib.live[it.ID] {
		if _, ok := r.players["a"]; ok {
			t.Error("the player who left is still listed")
		}
	}
}
