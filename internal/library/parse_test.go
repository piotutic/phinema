package library

import "testing"

func TestParseName(t *testing.T) {
	type want struct {
		title           string
		year            int // 0 = none
		kind            string
		season, episode int // 0 = none
	}
	cases := []struct {
		path, torrent string
		want          want
	}{
		{"Big.Buck.Bunny.2008.1080p.x264.mkv", "", want{"Big Buck Bunny", 2008, "movie", 0, 0}},
		{"Sintel (2010) [1080p].mp4", "", want{"Sintel", 2010, "movie", 0, 0}},
		{"Night_of_the_Living_Dead_1968.mp4", "", want{"Night of the Living Dead", 1968, "movie", 0, 0}},
		{"tears_of_steel_720p.mov", "", want{"tears of steel", 0, "movie", 0, 0}},
		{"test-pattern.mp4", "", want{"test-pattern", 0, "movie", 0, 0}},
		{"Pioneer.One.S01E02.720p.x264.mkv", "", want{"Pioneer One", 0, "episode", 1, 2}},
		{"Pioneer One - 1x03 - Alone in the Night.mkv", "", want{"Pioneer One", 0, "episode", 1, 3}},
		{"Pioneer One/Season 1/S01E04.mkv", "Pioneer One", want{"Pioneer One", 0, "episode", 1, 4}},
		{"Pioneer.One.S01.720p/S01E05.mkv", "Pioneer.One.S01.720p", want{"Pioneer One", 0, "episode", 1, 5}},
		{"Cosmos Laundromat/movie.mp4", "Cosmos Laundromat", want{"movie", 0, "movie", 0, 0}},
		{"2001.A.Space.Odyssey.1968.mkv", "", want{"2001 A Space Odyssey", 1968, "movie", 0, 0}},
		{"1080p.mkv", "Elephants.Dream.2006", want{"Elephants Dream", 2006, "movie", 0, 0}},
	}
	for _, c := range cases {
		got := ParseName(c.path, c.torrent)
		if got.Title != c.want.title || got.Kind != c.want.kind ||
			deref(got.Year) != c.want.year || deref(got.Season) != c.want.season ||
			deref(got.Episode) != c.want.episode {
			t.Errorf("ParseName(%q, %q) = {%q %d %s S%dE%d}, want %+v",
				c.path, c.torrent, got.Title, deref(got.Year), got.Kind,
				deref(got.Season), deref(got.Episode), c.want)
		}
	}
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
