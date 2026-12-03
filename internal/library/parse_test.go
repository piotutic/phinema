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

func TestParseDoubleEpisodes(t *testing.T) {
	cases := []struct {
		path                 string
		title                string
		season, episode, end int // end 0 = a single episode
	}{
		{"Pioneer.One.S01E01E02.720p.mkv", "Pioneer One", 1, 1, 2},
		{"Pioneer One S01E01E02 Arrival (1080p x265 10bit).mkv", "Pioneer One", 1, 1, 2},
		{"Pioneer One - S07E25-E26 - Finale.mkv", "Pioneer One", 7, 25, 26},
		{"Pioneer.One.S01E01-02.mkv", "Pioneer One", 1, 1, 2},
		{"Pioneer.One.S01E03-1080p.mkv", "Pioneer One", 1, 3, 0},
		{"Pioneer.One.S01E05-E03.mkv", "Pioneer One", 1, 5, 0},
		{"Pioneer.One.S01E05.mkv", "Pioneer One", 1, 5, 0},
		{"Pioneer.One.S01E01-E04.mkv", "Pioneer One", 1, 1, 4},
		// Not double episodes: too long a range, a different digit width,
		// a codec number or a copy's number.
		{"Pioneer.One.S01E01-264.mkv", "Pioneer One", 1, 1, 0},
		{"Pioneer.One.S01E01E99.mkv", "Pioneer One", 1, 1, 0},
		{"Pioneer.One.S01E01-100.mkv", "Pioneer One", 1, 1, 0},
		{"Pioneer.One.S01E01-E05.mkv", "Pioneer One", 1, 1, 0},
		{"Pioneer.One.S01E01-2.mkv", "Pioneer One", 1, 1, 0},
		{"Pioneer.One.S01E01-02x264.mkv", "Pioneer One", 1, 1, 0},
	}
	for _, c := range cases {
		got := ParseName(c.path, "")
		if got.Title != c.title || got.Kind != "episode" || deref(got.Season) != c.season ||
			deref(got.Episode) != c.episode || deref(got.EpisodeEnd) != c.end {
			t.Errorf("ParseName(%q) = {%q %s S%dE%d-%d}, want {%q S%dE%d-%d}", c.path,
				got.Title, got.Kind, deref(got.Season), deref(got.Episode), deref(got.EpisodeEnd),
				c.title, c.season, c.episode, c.end)
		}
	}
}

func TestParseFiles(t *testing.T) {
	type want struct {
		title           string
		kind            string
		season, episode int // 0 = none
	}
	ep := func(title string, s, e int) want { return want{title, "episode", s, e} }
	mv := func(title string) want { return want{title, "movie", 0, 0} }
	cases := []struct {
		name    string
		paths   []string
		torrent string
		known   string // a show already in the library
		want    []want
	}{
		{"compact numbers with siblings",
			[]string{"s1/Pioneer One - 101 - Arrival.avi", "s1/Pioneer One - 102 - Quarantine.avi", "s4/Pioneer One - 422 - Day Off.mpg", "s4/Pioneer One - 423 - Night Off.mpg"},
			"Pioneer One", "",
			[]want{ep("Pioneer One", 1, 1), ep("Pioneer One", 1, 2), ep("Pioneer One", 4, 22), ep("Pioneer One", 4, 23)}},
		{"compact numbers next to tagged episodes",
			[]string{"s1/Pioneer One - 101 - Arrival.avi", "s1/Pioneer One - 102 - Quarantine.avi", "s2/Pioneer.One.S02E01.avi"},
			"Pioneer One", "",
			[]want{ep("Pioneer One", 1, 1), ep("Pioneer One", 1, 2), ep("Pioneer One", 2, 1)}},
		{"one compact number next to tagged episodes",
			[]string{"Pioneer One - 101 - Arrival.avi", "Pioneer.One.S02E01.avi"}, "", "",
			[]want{ep("Pioneer One", 1, 1), ep("Pioneer One", 2, 1)}},
		{"four-digit numbers",
			[]string{"Pioneer One - 1201 - Return.mkv", "Pioneer One - 1202 - Signal.mkv"},
			"Pioneer One", "",
			[]want{ep("Pioneer One", 12, 1), ep("Pioneer One", 12, 2)}},
		{"no episode name",
			[]string{"Pioneer One - 301.mkv", "Pioneer One - 302.mkv"},
			"Pioneer One", "",
			[]want{ep("Pioneer One", 3, 1), ep("Pioneer One", 3, 2)}},
		{"single file without siblings",
			[]string{"Pioneer One - 101 - Arrival.avi"}, "", "",
			[]want{mv("Pioneer One - 101 - Arrival")}},
		{"single file of a known show",
			[]string{"Pioneer One - 101 - Arrival.avi"}, "", "Pioneer One",
			[]want{ep("Pioneer One", 1, 1)}},
		{"resolutions are not episodes",
			[]string{"Elephants Dream - 720 - Preview.mkv", "Elephants Dream - 1080 - Preview.mkv"}, "", "",
			[]want{mv("Elephants Dream - 720 - Preview"), mv("Elephants Dream - 1080 - Preview")}},
		{"years are not episodes",
			[]string{"Sintel - 2010 - Teaser.mkv", "Sintel - 2011 - Trailer.mkv"}, "", "",
			[]want{mv("Sintel"), mv("Sintel")}},
		{"a number in a film title",
			[]string{"Tears of Steel - 404 - Directors Cut.mkv", "Big Buck Bunny.mkv"}, "", "",
			[]want{mv("Tears of Steel - 404 - Directors Cut"), mv("Big Buck Bunny")}},
		{"numbers of different seasons are no evidence",
			[]string{"Station - 101.mkv", "Station - 205.mkv"}, "", "",
			[]want{mv("Station - 101"), mv("Station - 205")}},
		{"numbered collection",
			[]string{
				"Pioneer Saga Collection/01 Pioneer Saga 1 - Family Comedy 1990 Eng Subs [H264-mp4].mp4",
				"Pioneer Saga Collection/02 Pioneer Saga 2 Lost In Town - Family Comedy 1992 Eng Subs [h264-mp4]-1.mp4",
				"Pioneer Saga Collection/03. Pioneer Saga 3.mp4",
			}, "Pioneer Saga Collection", "",
			[]want{mv("Pioneer Saga 1 - Family Comedy"), mv("Pioneer Saga 2 Lost In Town - Family Comedy"), mv("Pioneer Saga 3")}},
		{"numbers not in sequence are kept",
			[]string{"12 Paper Lanterns.mkv", "13 Quiet Harbours.mkv"}, "", "",
			[]want{mv("12 Paper Lanterns"), mv("13 Quiet Harbours")}},
		{"a single numbered file is kept",
			[]string{"01 Lantern Walk.mkv"}, "", "",
			[]want{mv("01 Lantern Walk")}},
		{"numbers that are part of the titles are kept",
			[]string{"1 Lantern Walk.mkv", "2 Lantern Nights.mkv", "3 Lantern Hours.mkv"}, "", "",
			[]want{mv("1 Lantern Walk"), mv("2 Lantern Nights"), mv("3 Lantern Hours")}},
		{"dotted names keep their numbers",
			[]string{"1.Lantern.Walk.2001.mkv", "2.Lantern.Walk.2003.mkv"}, "", "",
			[]want{mv("1 Lantern Walk"), mv("2 Lantern Walk")}},
		{"numbers set off by a dash",
			[]string{"1 - Lantern Walk.mkv", "2 - Lantern Nights.mkv"}, "", "",
			[]want{mv("Lantern Walk"), mv("Lantern Nights")}},
		{"numbers set off by a dot or a bracket",
			[]string{"1. Lantern Walk.mkv", "2) Lantern Nights.mkv"}, "", "",
			[]want{mv("Lantern Walk"), mv("Lantern Nights")}},
		{"numbered files in a season folder",
			[]string{"Pioneer One/Season 2/03 - Signal.mkv", "Pioneer One/Season 2/04 Return.mkv"}, "Pioneer One", "",
			[]want{ep("Pioneer One", 2, 3), ep("Pioneer One", 2, 4)}},
		{"compact numbers in a season folder",
			[]string{"Pioneer One/Season 1/101 - Arrival.avi", "Pioneer One/Season 12/1203 - Return.avi"}, "Pioneer One", "",
			[]want{ep("Pioneer One", 1, 1), ep("Pioneer One", 12, 3)}},
		{"large numbers in a season folder are no episodes",
			[]string{"Pioneer One/Season 2/101 - Signal.avi", "Pioneer One/Season 2/2019 Reunion.mkv"}, "Pioneer One", "",
			[]want{mv("101 - Signal"), mv("2019 Reunion")}},
		{"season folders named after the show",
			[]string{"Pioneer One S01/01 - Arrival.mkv", "Pioneer.One.Season.2/03. Signal.mkv"}, "pack", "",
			[]want{ep("Pioneer One", 1, 1), ep("Pioneer One", 2, 3)}},
		{"a folder ending in a number is no season",
			[]string{"Lantern Classics2/01 - Lantern Walk.mkv", "Lantern Classics2/02 - Lantern Nights.mkv"}, "", "",
			[]want{mv("Lantern Walk"), mv("Lantern Nights")}},
		{"extras in a season folder",
			[]string{
				"Pioneer One/Season 1/01 - Arrival.mkv",
				"Pioneer One/Season 1/02 - Trailer Park.mkv",
				"Pioneer One/Season 1/03 - The Interview.mkv",
				"Pioneer One/Season 1/04 - Deleted Scenes 2.mkv",
				"Pioneer One/Behind the Scenes/Season 1/05 - Arrival.mkv",
			}, "Pioneer One", "",
			[]want{ep("Pioneer One", 1, 1), ep("Pioneer One", 1, 2), ep("Pioneer One", 1, 3), mv("04 - Deleted Scenes 2"), mv("05 - Arrival")}},
		{"specials are season 0",
			[]string{"Pioneer One/Specials/01 - Special.mkv", "Pioneer One/Season 0/02 - Another Special.mkv"}, "Pioneer One", "",
			[]want{ep("Pioneer One", 0, 1), ep("Pioneer One", 0, 2)}},
		{"a numbered file in a season folder of a torrent",
			[]string{"S01/05. Return.mkv"}, "Pioneer.One.S01.720p", "",
			[]want{ep("Pioneer One", 1, 5)}},
		{"copy markers",
			[]string{"Sintel (1).mp4", "Big Buck Bunny 2008 (2).mkv"}, "", "",
			[]want{mv("Sintel"), mv("Big Buck Bunny")}},
		{"a confirmed show's other seasons",
			[]string{"Pioneer One - 101.mkv", "Pioneer One - 102.mkv", "Pioneer One - 201.mkv"}, "", "",
			[]want{ep("Pioneer One", 1, 1), ep("Pioneer One", 1, 2), ep("Pioneer One", 2, 1)}},
		{"a known show's name with only a number",
			[]string{"Pioneer One - 451.mkv"}, "", "Pioneer One",
			[]want{mv("Pioneer One - 451")}},
		{"a resolution among episodes",
			[]string{"Pioneer One - 719 - Signal.mkv", "Pioneer One - 720 - Return.mkv", "Pioneer One - 720.mkv", "Pioneer One - 1080 - x264.mkv"}, "", "",
			[]want{ep("Pioneer One", 7, 19), ep("Pioneer One", 7, 20), mv("Pioneer One - 720"), mv("Pioneer One - 1080")}},
		{"episode zero is not an episode",
			[]string{"Pioneer One - 100.mkv", "Pioneer One - 101.mkv"}, "", "",
			[]want{mv("Pioneer One - 100"), mv("Pioneer One - 101")}},
	}
	for _, c := range cases {
		known := func(name string) bool { return name == c.known }
		got := parseFiles(c.paths, c.torrent, known)
		for i, w := range c.want {
			g := got[i]
			if g.Title != w.title || g.Kind != w.kind || deref(g.Season) != w.season || deref(g.Episode) != w.episode {
				t.Errorf("%s: %q = {%q %s S%dE%d}, want %+v", c.name, c.paths[i],
					g.Title, g.Kind, deref(g.Season), deref(g.Episode), w)
			}
		}
	}
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
