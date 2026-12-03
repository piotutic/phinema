package library

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestWholeEnough(t *testing.T) {
	for _, c := range []struct {
		reached, duration float64
		want              bool
	}{
		{19.8, 20, true},
		{5.833, 6.023, true}, // the last packets start before the stated end
		{3, 6, false},
		{9.9, 20, false},
		{7180, 7200, true},
		{7150, 7200, false}, // within 2 % but 50 s short
		{100, 0, true},      // length unknown
	} {
		if got := wholeEnough(c.reached, c.duration); got != c.want {
			t.Errorf("wholeEnough(%v, %v) = %v", c.reached, c.duration, got)
		}
	}
}

// TestStopSubtitles checks that stopping extraction, which the server does
// before it closes its streams, stops every run, keeps nothing and refuses
// new runs.
func TestStopSubtitles(t *testing.T) {
	ffmpeg, _ := exec.LookPath("ffmpeg")
	video := liveVideo(t, ffmpeg, 300, 5)
	st, err := os.Stat(video)
	if err != nil {
		t.Fatal(err)
	}
	s, it := liveStack(t, video, st.Size()/3, st.Size()*2/3)
	en := &asker{lib: s.lib, id: it.ID, track: "e1"}
	en.ask(t, 0)
	r := s.lib.liveRunOf(it.ID)
	s.lib.StopSubtitles()
	select {
	case <-r.done:
	default:
		t.Fatal("a run outlived StopSubtitles")
	}
	if _, err := s.lib.Subtitle(context.Background(), it.ID, "e1", Cursor{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("ask after stopping: %v", err)
	}
	if _, err := os.Stat(s.lib.subtitleFile(it.ID, "e1")); !os.IsNotExist(err) {
		t.Errorf("a stopped run was kept: %v", err)
	}
}
