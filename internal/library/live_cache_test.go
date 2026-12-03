package library

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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

func TestCutShort(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	early := write("early.vtt", "WEBVTT\n\n00:01.000 --> 00:02.000\nOne\n\n05:00.000 --> 05:02.500\nTwo\n")
	late := write("late.vtt", "WEBVTT\n\n01:58:00.000 --> 01:58:02.000 align:start\nEnd\n")
	forced := write("forced.vtt", "WEBVTT\n\n10:00.000 --> 10:02.000\nSign\n")
	empty := write("empty.vtt", "WEBVTT\n")
	for _, c := range []struct {
		name     string
		files    []string
		duration float64
		want     bool
	}{
		{"every track ends long before the end", []string{early, forced}, 7200, true},
		{"one track reaches the end", []string{early, late}, 7200, false},
		{"a video under 20 minutes", []string{early}, 15 * 60, false},
		{"no cues at all", []string{empty}, 7200, false},
		{"a missing file", []string{filepath.Join(dir, "none.vtt")}, 7200, false},
		{"length unknown", []string{early}, 0, false},
	} {
		if got := cutShort(c.files, c.duration); got != c.want {
			t.Errorf("%s: cutShort = %v", c.name, got)
		}
	}
}

// TestLiveSubtitlesDistrustCutCache checks that whole tracks that all stop
// far before the end, as an extraction cut short by an older version left
// them, are thrown away and extracted again.
func TestLiveSubtitlesDistrustCutCache(t *testing.T) {
	ffmpeg, _ := exec.LookPath("ffmpeg")
	s, it := liveStack(t, liveVideo(t, ffmpeg, 25*60, 1), 0, 0)
	if _, err := s.lib.Media(context.Background(), it.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.lib.itemDir(it.ID), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, track := range []string{"e1", "e2"} {
		if err := os.WriteFile(s.lib.subtitleFile(it.ID, track), []byte("WEBVTT\n\n00:59.100 --> 00:59.900\nLine 59\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.store.SetSubtitlesExtracted(it.ID, 1); err != nil {
		t.Fatal(err)
	}
	got, err := s.lib.Subtitle(context.Background(), it.ID, "e1", Cursor{At: 0})
	if err != nil || got.File != "" || got.Run == "" {
		t.Fatalf("a cut cache was served: %+v, %v", got, err)
	}
	for _, track := range []string{"e1", "e2"} {
		if _, err := os.Stat(s.lib.subtitleFile(it.ID, track)); !os.IsNotExist(err) {
			t.Errorf("%s: cut file kept: %v", track, err)
		}
	}
	if m, _ := s.lib.Media(context.Background(), it.ID); m.Extraction.State == ExtractReady {
		t.Error("still reported extracted")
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
