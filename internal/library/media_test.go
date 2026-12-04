package library

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/store"
	"github.com/piotutic/phinema/internal/testutil"
)

func TestCapRanges(t *testing.T) {
	rs := []engine.Range{{Start: 0, End: 10}, {Start: 12, End: 20}, {Start: 100, End: 110}, {Start: 111, End: 120}, {Start: 200, End: 210}}
	if got := capRanges(rs, 5); !reflect.DeepEqual(got, rs) {
		t.Errorf("under the cap: %v", got)
	}
	// The two smallest gaps (1 byte, then 2) close first.
	want := []engine.Range{{Start: 0, End: 20}, {Start: 100, End: 120}, {Start: 200, End: 210}}
	if got := capRanges(rs, 3); !reflect.DeepEqual(got, want) {
		t.Errorf("capped to 3: %v, want %v", got, want)
	}
	if got := capRanges(rs, 1); !reflect.DeepEqual(got, []engine.Range{{Start: 0, End: 210}}) {
		t.Errorf("capped to 1: %v", got)
	}
	if !covered(rs, 100, 110) || covered(rs, 100, 111) || covered(nil, 0, 1) {
		t.Error("covered")
	}
	if rangeBytes(rs) != 10+8+10+9+10 {
		t.Errorf("rangeBytes = %d", rangeBytes(rs))
	}
}

func TestNextEpisodes(t *testing.T) {
	ep := func(id int64, title int64, hash string, season *int, episode int) store.Item {
		return store.Item{ID: id, TitleID: title, InfoHash: hash, Kind: "episode", Season: season, Episode: &episode}
	}
	s1, s2 := ptr(1), ptr(2)
	items := []store.Item{
		ep(1, 10, "a", s1, 1),
		ep(2, 10, "b", s1, 2), // the same episode in two torrents
		ep(3, 10, "a", s1, 2),
		ep(4, 10, "a", s2, 1),
		ep(5, 10, "a", s1, 3),
		ep(6, 10, "c", nil, 7), // no season: before season 1
		ep(7, 20, "d", s1, 2),  // another show
		{ID: 8, TitleID: 30, Kind: "movie"},
	}
	want := map[int64]int64{
		6: 1,
		1: 3, // same torrent preferred
		2: 5, 3: 5,
		5: 4,
	}
	if got := nextEpisodes(items); !reflect.DeepEqual(got, want) {
		t.Errorf("next = %v, want %v", got, want)
	}

	// After a file of episodes 1 and 2 comes episode 3, not episode 2.
	double := ep(1, 10, "a", s1, 1)
	double.EpisodeEnd = ptr(2)
	items = []store.Item{double, ep(2, 10, "b", s1, 2), ep(3, 10, "b", s1, 3)}
	want = map[int64]int64{1: 3, 2: 3}
	if got := nextEpisodes(items); !reflect.DeepEqual(got, want) {
		t.Errorf("next after a double episode = %v, want %v", got, want)
	}
}

// TestMediaFilesFollowTheData checks that eviction deletes an item's preview
// frames but keeps its subtitles, and that deleting the item deletes both.
func TestMediaFilesFollowTheData(t *testing.T) {
	bytesPerGB = 1 << 20
	t.Cleanup(func() { bytesPerGB = 1 << 30 })
	data := testutil.RandomBytes(20, 1_500_000)
	seed := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{"Sintel.2010.mp4": data})
	s := open(t, t.TempDir())
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	it := s.items(t)[0]
	s.readAll(t, seed, it.FileIndex)

	preview := filepath.Join(s.lib.previewDir(it.ID), "0.jpg")
	sub := s.lib.subtitleFile(it.ID, "e2")
	for _, f := range []string{preview, sub} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.settings.Update(map[string]json.RawMessage{"cache.limit_gb": json.RawMessage("1")}); err != nil {
		t.Fatal(err)
	}
	s.lib.Evict()
	if _, err := os.Stat(s.cacheDir(it.InfoHash)); !os.IsNotExist(err) {
		t.Fatal("the torrent was not evicted")
	}
	if _, err := os.Stat(preview); !os.IsNotExist(err) {
		t.Error("preview frames survived eviction")
	}
	if _, err := os.Stat(sub); err != nil {
		t.Errorf("subtitles were deleted by eviction: %v", err)
	}

	if err := s.lib.DeleteItem(it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.lib.itemDir(it.ID)); !os.IsNotExist(err) {
		t.Error("the item's media folder survived its deletion")
	}
}

func TestMediaWithoutFFmpeg(t *testing.T) {
	seed := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{"Sintel.2010.mp4": testutil.RandomBytes(21, 300_000)})
	s := open(t, t.TempDir())
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	id := s.items(t)[0].ID
	ctx := context.Background()
	if _, err := s.lib.Media(ctx, id); !errors.Is(err, ErrUnavailable) {
		t.Errorf("media: %v", err)
	}
	if _, err := s.lib.Subtitle(ctx, id, "s1", Cursor{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("subtitle: %v", err)
	}
	if _, err := s.lib.Subtitle(ctx, id, "e2", Cursor{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("embedded subtitle: %v", err)
	}
	if _, err := s.lib.Preview(ctx, id, 10); !errors.Is(err, ErrUnavailable) {
		t.Errorf("preview: %v", err)
	}
	if st, err := s.lib.ItemStats(id); err != nil || !st.Loaded || st.Size != 300_000 {
		t.Errorf("stats: %+v, %v", st, err)
	}
	if _, err := s.lib.Activity(); err != nil {
		t.Errorf("activity: %v", err)
	}
	if s.lib.Status().Media {
		t.Error("status reports media tools")
	}
}

// TestShapeMediaInfo checks what Media adds to a probe: a verdict per
// stream, and one subtitle list with track ids, codecs and support.
func TestShapeMediaInfo(t *testing.T) {
	p := probed{
		Info: media.Info{
			Container: "mkv", Duration: 60, Bitrate: 1000,
			Video: &media.Video{Index: 0, Codec: "hevc"},
			Audio: []media.Audio{{Index: 1, Codec: "aac"}, {Index: 2, Codec: "ac3"}},
			Subtitles: []media.Subtitle{
				{Index: 3, Codec: "subrip", Kind: media.Text, Language: "en", Default: true},
				{Index: 4, Codec: "hdmv_pgs_subtitle", Kind: media.Image, Forced: true},
			},
		},
		sidecars: []media.Sidecar{
			{FileIndex: 7, Path: "Subs/x.de.ass", Format: "ass", Language: "de", HearingImpaired: true, Title: "x.de"},
			{FileIndex: 5, Path: "x.en.srt", Format: "srt", Title: "x.en"},
			{FileIndex: 6, Path: "x.vtt", Format: "vtt", Title: "x"},
		},
		extraction: &Extraction{State: ExtractNone},
	}
	got := p.shape()
	if got.Container != "mkv" || got.Duration != 60 || got.Bitrate != 1000 || got.Extraction != p.extraction ||
		!reflect.DeepEqual(got.Direct, media.DirectPlay(p.Info)) {
		t.Errorf("file: %+v", got)
	}
	if got.Video == nil || got.Video.Codec != "hevc" || got.Video.Direct != media.VideoHint(*p.Video) {
		t.Errorf("video: %+v", got.Video)
	}
	if len(got.Audio) != 2 || got.Audio[0].Direct != media.AudioHint(p.Audio[0]) || got.Audio[1].Direct != media.AudioHint(p.Audio[1]) {
		t.Errorf("audio: %+v", got.Audio)
	}
	n := func(v int) *int { return &v }
	want := []Subtitle{
		{ID: "e3", Index: n(3), Codec: "subrip", Kind: media.Text, Supported: true, Language: "en", Default: true},
		{ID: "e4", Index: n(4), Codec: "hdmv_pgs_subtitle", Kind: media.Image, Forced: true},
		{ID: "s7", File: true, FileIndex: n(7), Path: "Subs/x.de.ass", Codec: "ass", Kind: media.Text, Supported: true,
			Language: "de", Title: "x.de", HearingImpaired: true},
		{ID: "s5", File: true, FileIndex: n(5), Path: "x.en.srt", Codec: "subrip", Kind: media.Text, Supported: true, Title: "x.en"},
		{ID: "s6", File: true, FileIndex: n(6), Path: "x.vtt", Codec: "webvtt", Kind: media.Text, Supported: true, Title: "x"},
	}
	if !reflect.DeepEqual(got.Subtitles, want) {
		t.Errorf("subtitles:\n got  %+v\n want %+v", got.Subtitles, want)
	}
	for _, s := range want {
		if trackRe.FindStringSubmatch(s.ID) == nil {
			t.Errorf("Subtitle cannot read the id %q", s.ID)
		}
	}

	empty := probed{}.shape()
	if empty.Video != nil || empty.Audio == nil || empty.Subtitles == nil || empty.Extraction != nil {
		t.Errorf("no streams: %+v", empty)
	}
}
