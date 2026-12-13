package convert

import (
	"bufio"
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

// segment is one entry of a session's playlist.
type segment struct {
	index int
	// start and end are seconds from the session's start.
	start, end float64
}

// playlist is what a session's index.m3u8 lists so far.
type playlist struct {
	segments []segment
	// ended says ffmpeg wrote the whole file (EXT-X-ENDLIST).
	ended bool
}

// produced is how many seconds the playlist lists.
func (p playlist) produced() float64 {
	if n := len(p.segments); n > 0 {
		return p.segments[n-1].end
	}
	return 0
}

// find returns the segment with the given index.
func (p playlist) find(index int) (segment, bool) {
	for _, s := range p.segments {
		if s.index == index {
			return s, true
		}
	}
	return segment{}, false
}

var segmentName = regexp.MustCompile(`^seg(\d{1,6})\.m4s$`)

// fileKind names what a file of a track is, by its name and the track's
// init file's name; any other name is refused, so a request can never reach
// outside the track's folder.
func fileKind(name, init string) (kind string, segmentIndex int) {
	switch name {
	case "index.m3u8":
		return "playlist", -1
	case init:
		return "init", -1
	}
	if m := segmentName.FindStringSubmatch(name); m != nil {
		n, _ := strconv.Atoi(m[1])
		return "segment", n
	}
	return "", -1
}

// parsePlaylist reads the media playlist ffmpeg writes. Lines it does not
// need are skipped; a segment it cannot name is not listed.
func parsePlaylist(data []byte) playlist {
	var p playlist
	var t, dur float64
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "#EXTINF:"):
			v, _, _ := strings.Cut(strings.TrimPrefix(line, "#EXTINF:"), ",")
			dur, _ = strconv.ParseFloat(v, 64)
		case line == "#EXT-X-ENDLIST":
			p.ended = true
		case line != "" && !strings.HasPrefix(line, "#"):
			if kind, n := fileKind(line, ""); kind == "segment" && dur > 0 {
				p.segments = append(p.segments, segment{index: n, start: t, end: t + dur})
				t += dur
			}
			dur = 0
		}
	}
	return p
}

// startTag makes players begin at the start of the playlist. Without it an
// event playlist that is still growing may be started near its end, as
// live streams are.
const startTag = "#EXT-X-START:TIME-OFFSET=0,PRECISE=YES"

// withStart adds startTag after the playlist's first line.
func withStart(data []byte) []byte {
	first, rest, ok := bytes.Cut(data, []byte("\n"))
	if !ok {
		return data
	}
	out := make([]byte, 0, len(data)+len(startTag)+1)
	out = append(out, first...)
	out = append(out, '\n')
	out = append(out, startTag...)
	out = append(out, '\n')
	return append(out, rest...)
}

// namesStream reports whether a multivariant playlist names a stream: an
// EXT-X-STREAM-INF line followed by its URI. Until then it may be only
// partly written.
func namesStream(data []byte) bool {
	inf := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			inf = true
		case inf && line != "" && !strings.HasPrefix(line, "#"):
			return true
		}
	}
	return false
}
