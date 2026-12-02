package library

import (
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Parsed is what a file name tells us about a video.
type Parsed struct {
	Title   string
	Year    *int
	Kind    string // "movie" or "episode"
	Season  *int
	Episode *int
}

var (
	episodeRe = regexp.MustCompile(`(?i)\bs(\d{1,2})[ ._-]?e(\d{1,3})\b|\b(\d{1,2})x(\d{2,3})\b`)
	yearRe    = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	// Tokens that mark the end of the title and the start of release details.
	junkRe = regexp.MustCompile(`(?i)\b(\d{3,4}p|4k|uhd|hdr|x26[45]|h ?26[45]|hevc|avc|av1|xvid|divx|` +
		`blu-?ray|bdrip|brrip|web-?dl|web-?rip|webrip|hdtv|dvdrip|dvd|remux|proper|repack|` +
		`aac|ac3|dts|flac|opus|10bit|8bit)\b`)
	// A season tag without an episode, as found in folder names.
	seasonTagRe = regexp.MustCompile(`(?i)\b(s\d{1,2}|season ?\d{1,2})\b`)
	spaceRe     = regexp.MustCompile(`\s+`)
)

// ParseName guesses title, year and episode numbers from a file path. When
// the file name carries no title (for example "S01E02.mkv"), the name of the
// enclosing folder or torrent is used.
func ParseName(filePath, torrentName string) Parsed {
	base := strings.TrimSuffix(path.Base(filePath), path.Ext(filePath))
	p := parse(base)
	if p.Title == "" {
		fallback := torrentName
		if dir := path.Dir(filePath); dir != "." && dir != "/" {
			fallback = path.Base(dir)
		}
		// A "Season 1" folder says nothing about the show; go one level up.
		if seasonDir(fallback) {
			fallback = torrentName
		}
		fp := parse(fallback)
		p.Title = fp.Title
		if p.Year == nil {
			p.Year = fp.Year
		}
	}
	if p.Title == "" {
		p.Title = clean(base)
	}
	return p
}

func parse(name string) Parsed {
	p := Parsed{Kind: "movie"}
	// Dots and underscores stand in for spaces; normalise so word boundaries work.
	name = strings.NewReplacer(".", " ", "_", " ").Replace(name)
	// Cut at the earliest marker: episode tag, year, or release details.
	cut := len(name)
	if m := episodeRe.FindStringSubmatchIndex(name); m != nil {
		season, episode := group(name, m, 1), group(name, m, 2)
		if season == "" {
			season, episode = group(name, m, 3), group(name, m, 4)
		}
		p.Kind = "episode"
		p.Season, p.Episode = atoi(season), atoi(episode)
		cut = m[0]
	}
	// The last year in the name is the release year; an earlier one may be
	// part of the title. A year at the very start is always title.
	if all := yearRe.FindAllStringIndex(name, -1); len(all) > 0 {
		last := all[len(all)-1]
		if last[0] > 0 {
			p.Year = atoi(name[last[0]:last[1]])
			if last[0] < cut {
				cut = last[0]
			}
		}
	}
	for _, re := range []*regexp.Regexp{junkRe, seasonTagRe} {
		if m := re.FindStringIndex(name); m != nil && m[0] < cut {
			cut = m[0]
		}
	}
	p.Title = clean(name[:cut])
	return p
}

func clean(s string) string {
	s = strings.NewReplacer(".", " ", "_", " ").Replace(s)
	s = spaceRe.ReplaceAllString(s, " ")
	return strings.Trim(s, " -([{")
}

var seasonDirRe = regexp.MustCompile(`(?i)^(season|series)[ ._-]?\d+$|^s\d{1,2}$`)

func seasonDir(name string) bool {
	return seasonDirRe.MatchString(strings.TrimSpace(name))
}

func group(s string, m []int, n int) string {
	if m[2*n] < 0 {
		return ""
	}
	return s[m[2*n]:m[2*n+1]]
}

func atoi(s string) *int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	return &n
}
