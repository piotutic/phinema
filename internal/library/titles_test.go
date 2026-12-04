package library

import (
	"reflect"
	"slices"
	"testing"

	"github.com/piotutic/phinema/internal/store"
	"github.com/piotutic/phinema/internal/testutil"
)

// TestTitleGenres checks that titles are listed with film genres only.
func TestTitleGenres(t *testing.T) {
	got := toTitle(store.Title{Kind: store.Show, Genres: []string{"Sci-Fi & Fantasy", "Action & Adventure", "Action"}}).Genres
	if want := []string{"Science Fiction", "Fantasy", "Action", "Adventure"}; !slices.Equal(got, want) {
		t.Errorf("genres = %q, want %q", got, want)
	}
	if got := toTitle(store.Title{}).Genres; got == nil || len(got) != 0 {
		t.Errorf("no genres = %#v, want []", got)
	}
}

// TestTitleCounts checks that only a show has season and episode counts.
func TestTitleCounts(t *testing.T) {
	show := toTitle(store.Title{Kind: store.Show, SeasonCount: 2, EpisodeCount: 9, AvailableCount: 3})
	if show.SeasonCount == nil || *show.SeasonCount != 2 || *show.EpisodeCount != 9 || *show.AvailableCount != 3 {
		t.Errorf("show counts: %v %v %v", show.SeasonCount, show.EpisodeCount, show.AvailableCount)
	}
	film := toTitle(store.Title{Kind: store.Movie, SeasonCount: 1})
	if film.SeasonCount != nil || film.EpisodeCount != nil || film.AvailableCount != nil {
		t.Errorf("a film has counts: %+v", film)
	}
}

// TestSeasons checks how episodes and files are grouped: every known
// episode, an episode only a file knows, a file of two episodes under both,
// and seasons and episodes in order.
func TestSeasons(t *testing.T) {
	n := func(v int) *int { return &v }
	known := []store.Episode{
		{Season: 1, Episode: 2, Name: "Two"},
		{Season: 1, Episode: 1, Name: "One"},
		{Season: 1, Episode: 3, Name: "Three"},
	}
	items := []Item{
		{Item: store.Item{ID: 10, Season: n(1), Episode: n(1), EpisodeEnd: n(2)}},
		{Item: store.Item{ID: 11, Season: n(2), Episode: n(4)}},
		{Item: store.Item{ID: 12, Season: n(1), Episode: n(2)}},
		{Item: store.Item{ID: 13}}, // not an episode
		{Item: store.Item{ID: 14, Season: n(0), Episode: n(1), EpisodeEnd: n(1)}},
	}
	ep := func(season, episode int, name string, ids ...int64) Episode {
		return Episode{Episode: store.Episode{Season: season, Episode: episode, Name: name}, ItemIDs: append([]int64{}, ids...)}
	}
	want := []Season{
		{Season: 0, Episodes: []Episode{ep(0, 1, "", 14)}},
		{Season: 1, Episodes: []Episode{ep(1, 1, "One", 10), ep(1, 2, "Two", 10, 12), ep(1, 3, "Three")}},
		{Season: 2, Episodes: []Episode{ep(2, 4, "", 11)}},
	}
	if got := seasons(known, items); !reflect.DeepEqual(got, want) {
		t.Errorf("seasons:\n got  %+v\n want %+v", got, want)
	}
	if got := seasons(nil, nil); got == nil || len(got) != 0 {
		t.Errorf("no episodes = %#v, want []", got)
	}
}

// TestUpdateTitlePatch checks that what a patch leaves out keeps its value.
func TestUpdateTitlePatch(t *testing.T) {
	seed := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{"Sintel.2010.mp4": testutil.RandomBytes(12, 300_000)})
	s := open(t, t.TempDir())
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	titles, err := s.lib.Titles()
	if err != nil || len(titles) != 1 {
		t.Fatalf("titles: %+v, %v", titles, err)
	}
	id := titles[0].ID
	year := func(y *int) any {
		if y == nil {
			return nil
		}
		return *y
	}
	d, err := s.lib.UpdateTitle(id, TitlePatch{SetYear: true, Year: ptr(2011)})
	if err != nil || d.LocalTitle != "Sintel" || year(d.LocalYear) != 2011 {
		t.Fatalf("year only: %q %v, %v", d.LocalTitle, year(d.LocalYear), err)
	}
	d, err = s.lib.UpdateTitle(d.ID, TitlePatch{Title: ptr("Sintel Redux")})
	if err != nil || d.LocalTitle != "Sintel Redux" || year(d.LocalYear) != 2011 {
		t.Fatalf("title only: %q %v, %v", d.LocalTitle, year(d.LocalYear), err)
	}
	d, err = s.lib.UpdateTitle(d.ID, TitlePatch{SetYear: true})
	if err != nil || d.LocalTitle != "Sintel Redux" || d.LocalYear != nil {
		t.Fatalf("null year: %q %v, %v", d.LocalTitle, year(d.LocalYear), err)
	}
	if _, err := s.lib.UpdateTitle(9999, TitlePatch{Title: ptr("  ")}); err != ErrNotFound {
		t.Errorf("missing title with a blank name: %v, want ErrNotFound", err)
	}
}
