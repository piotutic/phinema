package media

import (
	"path"
	"sort"
	"strings"
)

// File is a file of a torrent, as much of it as Sidecars needs. The caller
// converts its own file list, so media knows nothing of the torrent engine.
type File struct {
	// Index is the file's index in the torrent.
	Index int
	Path  string
	Video bool
}

// Sidecar is a subtitle file that belongs to a video in the same torrent.
type Sidecar struct {
	// FileIndex is the subtitle file's index in the torrent.
	FileIndex int
	Path      string
	// Format is the subtitle format: "srt", "vtt" or "ass" (ASS and SSA).
	Format string
	// Language is a BCP 47 tag read from the file name, or "".
	Language        string
	Forced          bool
	HearingImpaired bool
	// Title is the file's name without its extension.
	Title string
}

var sidecarFormats = map[string]string{".srt": "srt", ".vtt": "vtt", ".ass": "ass", ".ssa": "ass"}

// subsDirs are the names of folders that hold a release's subtitles.
var subsDirs = map[string]bool{"subs": true, "sub": true, "subtitles": true, "subtitle": true}

// Sidecars finds the subtitle files in files that belong to the video at
// videoPath. A subtitle file belongs to it when it sits in the video's
// folder or in a Subs folder next to it and
//
//   - its name starts with the video's name ("Show.S01E01.en.srt" for
//     "Show.S01E01.mkv"), or
//   - it is in a folder named after the video ("Subs/Show.S01E01/2_English.srt"), or
//   - the video is the only one in its folder ("Subs/English.srt").
//
// Language and the forced and hearing-impaired flags are read from the rest
// of the name.
func Sidecars(videoPath string, files []File) []Sidecar {
	dir := path.Dir(videoPath)
	stem := strings.TrimSuffix(path.Base(videoPath), path.Ext(videoPath))
	videos := 0
	for _, f := range files {
		if f.Video && path.Dir(f.Path) == dir {
			videos++
		}
	}
	alone := videos == 1

	out := []Sidecar{}
	for _, f := range files {
		format, ok := sidecarFormats[strings.ToLower(path.Ext(f.Path))]
		if !ok {
			continue
		}
		fdir := path.Dir(f.Path)
		name := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
		inSubs := path.Dir(fdir) == dir && subsDirs[strings.ToLower(path.Base(fdir))]
		inOwnFolder := strings.EqualFold(path.Base(fdir), stem) && path.Dir(fdir) != dir &&
			subsDirs[strings.ToLower(path.Base(path.Dir(fdir)))] && path.Dir(path.Dir(fdir)) == dir

		var rest string
		var named bool // rest is what follows the video's name
		switch {
		case fdir != dir && !inSubs && !inOwnFolder:
			continue
		case strings.EqualFold(name, stem):
			named = true
		case len(name) > len(stem) && strings.EqualFold(name[:len(stem)], stem) && strings.ContainsRune("._ -", rune(name[len(stem)])):
			rest, named = name[len(stem)+1:], true
		case inOwnFolder || alone:
			rest = name
		default:
			continue
		}
		s := Sidecar{FileIndex: f.Index, Path: f.Path, Format: format, Title: name}
		s.Language, s.Forced, s.HearingImpaired = readTags(rest, named)
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Language != out[j].Language {
			return out[i].Language < out[j].Language
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// readTags reads a language and flags from the words of a subtitle file
// name. When the words follow the video's name they are all tags; when they
// are a whole file name ("2_English", "It.Follows"), two-letter codes are
// believed only as the last word, since short words like "it" are common.
func readTags(rest string, named bool) (lang string, forced, hi bool) {
	var words []string
	for _, w := range strings.FieldsFunc(rest, func(r rune) bool { return strings.ContainsRune("._ ()[]", r) }) {
		// A hyphen joins a region ("pt-BR") or separates words ("movie-eng").
		if knownLanguage(w) == "" {
			words = append(words, strings.FieldsFunc(w, func(r rune) bool { return r == '-' })...)
		} else {
			words = append(words, w)
		}
	}
	for i := len(words) - 1; i >= 0; i-- {
		w := strings.ToLower(words[i])
		switch w {
		case "forced", "foreign":
			forced = true
			continue
		case "sdh", "hi", "cc":
			hi = true
			continue
		}
		if lang != "" {
			continue
		}
		if len(w) == 2 && !named && i != len(words)-1 {
			continue
		}
		lang = knownLanguage(w)
	}
	return lang, forced, hi
}
