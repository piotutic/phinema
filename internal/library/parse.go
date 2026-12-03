package library

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/piotutic/phinema/internal/metadata"
)

// Parsed is what a file name tells us about a video.
type Parsed struct {
	Title   string
	Year    *int
	Kind    string // "movie" or "episode"
	Season  *int
	Episode *int
	// EpisodeEnd is the last episode of a file holding several (S01E01E02);
	// nil for a single episode.
	EpisodeEnd *int

	// compact is a season and episode written as one number between dashes
	// ("Show - 101 - Pilot"), which a name alone does not settle: see
	// parseFiles.
	compact *compactTag
}

// compactTag is what a file would be if its compact number is an episode.
type compactTag struct {
	title           string
	year            *int
	season, episode int
	// named says an episode name follows the number.
	named bool
}

// maxDoubleSpan is how many episodes a file of several may run past its first.
const maxDoubleSpan = 3

var (
	// An episode tag, S01E02, with an optional last episode of a double
	// episode (S01E01E02, S01E01-E02, S01E01-02), or 1x02.
	episodeRe = regexp.MustCompile(`(?i)\bs(\d{1,2})[ ._-]?e(\d{1,3})(?:-?e(\d{1,3})|-(\d{1,3}))?\b|\b(\d{1,2})x(\d{2,3})\b`)
	yearRe    = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	// Tokens that mark the end of the title and the start of release details.
	junkRe = regexp.MustCompile(`(?i)\b(\d{3,4}p|4k|uhd|hdr|x26[45]|h ?26[45]|hevc|avc|av1|xvid|divx|` +
		`blu-?ray|bdrip|brrip|web-?dl|web-?rip|webrip|hdtv|dvdrip|dvd|remux|proper|repack|` +
		`aac|ac3|dts|flac|opus|10bit|8bit)\b`)
	// A season tag without an episode, as found in folder names.
	seasonTagRe = regexp.MustCompile(`(?i)\b(s\d{1,2}|season ?\d{1,2})\b`)
	spaceRe     = regexp.MustCompile(`\s+`)
	// A season and episode as one number, SEE or SSEE, set off by dashes:
	// "Show - 101 - Pilot" or "Show - 1201".
	compactRe = regexp.MustCompile(`^(.*?\S)\s+-\s+(\d{3,4})(?:\s+-\s+(.*?))?\s*$`)
	// Numbers that are as likely a resolution or codec as an episode.
	mediaNumbers = map[string]bool{"264": true, "265": true, "480": true, "576": true, "720": true, "1080": true, "2160": true}
	// A running number in front of a name: "01 Name", "1 - Name", "1. Name",
	// "1) Name" (see leadingIndex).
	indexRe = regexp.MustCompile(`^(\d{1,4})(\s*-\s+|\.\s+|\)\s*|[ ._-]+)(\S.*)$`)
	// The separators that set a running number off from a name.
	indexSepRe = regexp.MustCompile(`^(\s*-\s+|\.\s+|\)\s*)$`)
	// A copy's number at the end of a name: "Name (1)".
	copyRe = regexp.MustCompile(`\s*\(\d\)\s*$`)
)

// parseFiles parses the video files of one torrent together. A compact
// episode number ("Show - 101 - Pilot") is only read as season 1, episode 1
// when there is evidence for it, because a number between dashes may as well
// be part of a film's name:
//
//   - two files of the torrent have compact numbers of the same show and
//     season, for different episodes: that confirms the show, and all its
//     compact files in the torrent, whatever their season, are episodes;
//   - another file of the torrent is a tagged episode (S02E01) of that show; or
//   - knownShow says the library already has a show of that name, and the
//     file names an episode after the number ("Show - 101 - Pilot"): a film
//     called "Show - 451" stays a film.
//
// A number that looks like a year (19xx, 20xx) is never an episode, and
// neither is episode 0 or season 0. A resolution or codec number (720, 1080,
// 264...) is one only when an episode name follows it. Release details after
// a number ("Show - 101 - 1080p") are not an episode name: such a file counts
// on the torrent's evidence, but not on knownShow alone. knownShow may be nil.
//
// A running number in front of the names ("01 Name", "02 Name") is left out
// of the titles when the files are numbered in sequence from 0 or 1, as in a
// collection of films; a lone number may belong to the title.
func parseFiles(paths []string, torrentName string, knownShow func(name string) bool) []Parsed {
	paths = dropIndexes(paths)
	out := make([]Parsed, len(paths))
	type seasonKey struct {
		show   string
		season int
	}
	episodes := map[seasonKey]map[int]bool{}
	shows := map[string]bool{} // shows with tagged episodes in the torrent
	for i, p := range paths {
		out[i] = ParseName(p, torrentName)
		if out[i].Kind == "episode" {
			shows[metadata.Normalize(out[i].Title)] = true
		}
		if c := out[i].compact; c != nil {
			k := seasonKey{metadata.Normalize(c.title), c.season}
			if episodes[k] == nil {
				episodes[k] = map[int]bool{}
			}
			episodes[k][c.episode] = true
		}
	}
	confirmed := map[string]bool{} // shows with two compact episodes of a season
	for k, eps := range episodes {
		if len(eps) > 1 {
			confirmed[k.show] = true
		}
	}
	for i := range out {
		c := out[i].compact
		if c == nil {
			continue
		}
		key := metadata.Normalize(c.title)
		if confirmed[key] || shows[key] || (c.named && knownShow != nil && knownShow(c.title)) {
			season, episode := c.season, c.episode
			out[i] = Parsed{Title: c.title, Year: c.year, Kind: "episode", Season: &season, Episode: &episode}
		}
	}
	return out
}

// leadingIndex reads a running number in front of a name. Unless any is
// set, only a number that cannot be part of a title counts: one written with
// a leading zero ("01 Name") or set off by a separator ("1 - Name", "1.
// Name", "1) Name"), so that "2 Lantern Nights" keeps its number.
func leadingIndex(base string, any bool) (n int, rest string, ok bool) {
	m := indexRe.FindStringSubmatch(base)
	if m == nil {
		return 0, "", false
	}
	if !any && (len(m[1]) > 3 || !(len(m[1]) > 1 && m[1][0] == '0') && !indexSepRe.MatchString(m[2])) {
		return 0, "", false
	}
	n, _ = strconv.Atoi(m[1])
	return n, m[3], true
}

// dropIndexes returns the paths without the running numbers in front of the
// file names, when the files are numbered in sequence (see parseFiles).
// Files in a season folder keep theirs: there they are episode numbers.
func dropIndexes(paths []string) []string {
	rests := make([]string, len(paths))
	var nums []int
	for i, p := range paths {
		base := strings.TrimSuffix(path.Base(p), path.Ext(p))
		if _, ok := seasonEpisode(p, base, ""); ok {
			continue
		}
		if n, rest, ok := leadingIndex(base, false); ok {
			nums = append(nums, n)
			rests[i] = rest
		}
	}
	if len(nums) < 2 {
		return paths
	}
	slices.Sort(nums)
	if nums[0] > 1 {
		return paths
	}
	for i := 1; i < len(nums); i++ {
		if nums[i] != nums[i-1]+1 {
			return paths
		}
	}
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = p
		if rests[i] != "" {
			out[i] = path.Join(path.Dir(p), rests[i]+path.Ext(p))
		}
	}
	return out
}

// ParseName guesses title, year and episode numbers from a file path. When
// the file name carries no title (for example "S01E02.mkv"), the name of the
// enclosing folder or torrent is used. A copy's number at the end ("Name
// (1)") is ignored.
func ParseName(filePath, torrentName string) Parsed {
	base := strings.TrimSuffix(path.Base(filePath), path.Ext(filePath))
	base = copyRe.ReplaceAllString(base, "")
	p := parse(base)
	if p.Kind == "movie" {
		if e, ok := seasonEpisode(filePath, base, torrentName); ok {
			return e
		}
	}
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
		season, episode, end := group(name, m, 1), group(name, m, 2), group(name, m, 3)+group(name, m, 4)
		if season == "" {
			season, episode = group(name, m, 5), group(name, m, 6)
		}
		p.Kind = "episode"
		p.Season, p.Episode = atoi(season), atoi(episode)
		// A last episode is believed only when it is written like the first
		// and close after it: "S01E01-264" is a codec, "S01E01-2" a copy.
		if e := atoi(end); e != nil && *e > *p.Episode && *e-*p.Episode <= maxDoubleSpan && len(end) == len(episode) {
			p.EpisodeEnd = e
		}
		cut = m[0]
	} else {
		p.compact = parseCompact(name)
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

// parseCompact reads a compact episode number, if the name has one that
// could be an episode.
func parseCompact(name string) *compactTag {
	m := compactRe.FindStringSubmatch(name)
	if m == nil || yearRe.MatchString(m[2]) {
		return nil
	}
	split := len(m[2]) - 2
	season, _ := strconv.Atoi(m[2][:split])
	episode, _ := strconv.Atoi(m[2][split:])
	if season == 0 || episode == 0 {
		return nil
	}
	show := parse(m[1])
	if show.Title == "" {
		return nil
	}
	// What follows the number is an episode name unless it is release details.
	named := m[3] != ""
	if j := junkRe.FindStringIndex(m[3]); j != nil && j[0] == 0 {
		named = false
	}
	if mediaNumbers[m[2]] && !named {
		return nil
	}
	return &compactTag{title: show.Title, year: show.Year, season: season, episode: episode, named: named}
}

func clean(s string) string {
	s = strings.NewReplacer(".", " ", "_", " ").Replace(s)
	s = spaceRe.ReplaceAllString(s, " ")
	return strings.Trim(s, " -([{")
}

// A season folder: "Season 2", "S02", or the same after the show's name,
// "Show S02", "Show.Season.2".
var seasonDirRe = regexp.MustCompile(`(?i)^(?:(.*?\S)[ ._-]+)?(?:(?:season|series)[ ._-]?(\d+)|s(\d{1,2}))$`)

// The name of a bonus video rather than an episode ("Deleted Scenes 2"), as
// a whole: "Trailer Park" is an episode. And the folders of bonus videos;
// "Specials" is not one, its videos are episodes of season 0.
var (
	extrasRe       = regexp.MustCompile(`(?i)^(making[ ._-]of|deleted[ ._-]scenes?|behind[ ._-]the[ ._-]scenes|featurettes?|trailers?|interviews?|bloopers?|sample)([ ._-]*\d+)?$`)
	extrasFolderRe = regexp.MustCompile(`(?i)^(extras|featurettes|bonus|behind[ ._-]the[ ._-]scenes)$`)
)

// seasonEpisode reads "Season 2/03 - Name" as episode 3 of season 2 of the
// show named by the season folder ("Show S02"), else by the folder above
// it, else by the torrent. An index of 3 or 4 digits counts only when it is
// compact for that season: "Season 1/101 - Name" is episode 1. Bonus
// videos, by their name or their folder, are not episodes. A "Specials"
// folder is season 0.
func seasonEpisode(filePath, base, torrentName string) (Parsed, bool) {
	dir := path.Dir(filePath)
	if dir == "." || dir == "/" {
		return Parsed{}, false
	}
	folder := strings.TrimSpace(path.Base(dir))
	m := seasonDirRe.FindStringSubmatch(folder)
	if strings.EqualFold(folder, "specials") {
		// Season 0, of the show named by the folder above.
		m = []string{folder, "", "0", ""}
	}
	if m == nil {
		return Parsed{}, false
	}
	season, _ := strconv.Atoi(m[2] + m[3])
	n, rest, ok := leadingIndex(base, true)
	if !ok || n == 0 || extrasRe.MatchString(strings.TrimSpace(rest)) {
		return Parsed{}, false
	}
	for _, part := range strings.Split(dir, "/") {
		if extrasFolderRe.MatchString(strings.TrimSpace(part)) {
			return Parsed{}, false
		}
	}
	// A large index is an episode only as a compact one; "2019 Reunion" is
	// no episode 2019.
	if n >= 100 {
		if n/100 != season || n%100 == 0 {
			return Parsed{}, false
		}
		n %= 100
	}
	show := m[1]
	if show == "" {
		show = torrentName
		if up := path.Dir(dir); up != "." && up != "/" {
			show = path.Base(up)
		}
	}
	sp := parse(show)
	if sp.Title == "" {
		return Parsed{}, false
	}
	return Parsed{Title: sp.Title, Year: sp.Year, Kind: "episode", Season: &season, Episode: &n}, true
}

// seasonDir reports a bare "Season 1" or "S01" folder, which names no show.
func seasonDir(name string) bool {
	m := seasonDirRe.FindStringSubmatch(strings.TrimSpace(name))
	return m != nil && m[1] == ""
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
