package library

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestLiveSubtitlesTwoPlayers checks that two players far apart in one
// video each keep a run of their own instead of replacing each other's,
// and that a fourth region waits while every run is in use, then takes
// the place of one that is not.
func TestLiveSubtitlesTwoPlayers(t *testing.T) {
	ffmpeg, _ := exec.LookPath("ffmpeg")
	video := liveVideo(t, ffmpeg, 300, 5)
	st, err := os.Stat(video)
	if err != nil {
		t.Fatal(err)
	}
	// The middle third never arrives, so neither run reaches the other.
	s, it := liveStack(t, video, st.Size()/3, st.Size()*2/3)
	a := &asker{lib: s.lib, id: it.ID, track: "e1", player: "a"}
	b := &asker{lib: s.lib, id: it.ID, track: "e1", player: "b"}
	runs := map[string]bool{}
	eventually(t, "cues for both players", func() bool {
		runs[a.ask(t, 20).Run] = true
		runs[b.ask(t, 250).Run] = true
		time.Sleep(100 * time.Millisecond)
		return strings.Contains(a.cues.String(), "Line 20\n") && strings.Contains(b.cues.String(), "Line 250\n")
	})
	if len(runs) != 2 || s.lib.liveRunCount(it.ID) != 2 {
		t.Errorf("runs used %v, running %d; want one each", runs, s.lib.liveRunCount(it.ID))
	}

	// A third player elsewhere: up to liveRuns runs.
	shared := liveShared
	liveShared = 200 * time.Millisecond // under liveIdle in these tests
	t.Cleanup(func() { liveShared = shared })
	a.ask(t, 20)
	c := &asker{lib: s.lib, id: it.ID, track: "e1", player: "c"}
	c.ask(t, 200)
	if n := s.lib.liveRunCount(it.ID); n != 3 {
		t.Fatalf("%d runs for three players, want 3", n)
	}
	hasRun := func(id string) bool {
		s.lib.mu.Lock()
		defer s.lib.mu.Unlock()
		for _, r := range s.lib.live[it.ID] {
			if r.id == id {
				return true
			}
		}
		return false
	}

	// A fourth while all three are in use: it waits, and no run in use
	// is stopped for it.
	b.ask(t, 250)
	d := &asker{lib: s.lib, id: it.ID, track: "e1", player: "d"}
	// Before the start of the first run. It is given nothing of the run
	// it waits on: no cues, no cursor, and the run "reached" where it is,
	// so it keeps waiting rather than taking another region's for its own.
	if got := d.ask(t, 5); got.State != liveQueued || len(got.Cues) != 0 || got.Run != "" || got.Reached != 5 {
		t.Errorf("fourth player: state %q, %d bytes of cues, run %q, reached %v; want queued, none, \"\", 5",
			got.State, len(got.Cues), got.Run, got.Reached)
	}
	if n := s.lib.liveRunCount(it.ID); n != 3 || !hasRun(a.run) || !hasRun(b.run) || !hasRun(c.run) {
		t.Errorf("%d runs, kept a %v b %v c %v; want the three in use", n, hasRun(a.run), hasRun(b.run), hasRun(c.run))
	}

	// Once one has not been asked for a moment, it makes way.
	time.Sleep(300 * time.Millisecond)
	a.ask(t, 20)
	c.ask(t, 200)
	d.ask(t, 5)
	if n := s.lib.liveRunCount(it.ID); n != 3 || hasRun(b.run) {
		t.Errorf("%d runs, b's kept %v; want b's to make way", n, hasRun(b.run))
	}
	// Its own run starts once b's has let go of its process slot.
	eventually(t, "the fourth player's run to start", func() bool {
		a.ask(t, 20)
		c.ask(t, 200)
		return d.ask(t, 5).State != liveQueued
	})
}

// TestLiveSubtitlesDeletedItem checks that an ask racing the item's
// deletion neither starts a run nor makes its folder again.
func TestLiveSubtitlesDeletedItem(t *testing.T) {
	ffmpeg, _ := exec.LookPath("ffmpeg")
	s, it := liveStack(t, liveVideo(t, ffmpeg, 20, 5), 0, 0)
	m, err := s.lib.mediaOf(t.Context(), it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.lib.DeleteItem(it.ID); err != nil {
		t.Fatal(err)
	}
	// As if the ask had read the item just before it was deleted.
	if _, err := s.lib.liveCues(it.Item, m.Info, 1, Cursor{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("ask for a deleted item: %v", err)
	}
	if s.lib.liveRunCount(it.ID) != 0 {
		t.Error("a run started for a deleted item")
	}
	if _, err := os.Stat(s.lib.itemDir(it.ID)); !os.IsNotExist(err) {
		t.Errorf("media folder made again: %v", err)
	}
}
