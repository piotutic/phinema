package convert

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

// track is one media playlist of a session, with its init file and
// segments in one folder.
type track struct {
	dir       string // holds index.m3u8, the init file and the segments
	init      string // the init file's name
	list      playlist
	pruned    int // leading segments deleted
	requested int // latest segment asked for; -1 before the first
	sizes     map[int]int64
}

// layout returns a session's tracks in its folder dir: the muxed stream in
// dir itself, or, with separate streams, video and audio in folders of
// their own (see media.Plan.Separate).
func layout(dir string, separate bool) (main track, audio *track) {
	if !separate {
		return track{dir: dir, init: "init.mp4", requested: -1, sizes: map[int]int64{}}, nil
	}
	return track{dir: filepath.Join(dir, "video"), init: "init_video.mp4", requested: -1, sizes: map[int]int64{}},
		&track{dir: filepath.Join(dir, "audio"), init: "init_audio.mp4", requested: -1, sizes: map[int]int64{}}
}

// serves reports whether segment n is listed and not deleted.
func (t *track) serves(n int) bool {
	for i := t.pruned; i < len(t.list.segments); i++ {
		if t.list.segments[i].index == n {
			return true
		}
	}
	return false
}

// size returns how many bytes the track's kept segments take.
func (t *track) size() int64 {
	var bytes int64
	for _, seg := range t.list.segments[min(t.pruned, len(t.list.segments)):] {
		size, ok := t.sizes[seg.index]
		if !ok {
			if fi, err := os.Stat(t.segmentPath(seg.index)); err == nil {
				size = fi.Size()
				t.sizes[seg.index] = size
			}
		}
		bytes += size
	}
	return bytes
}

// prune deletes the oldest kept segment and returns its size; false when it
// could not be deleted.
func (t *track) prune() (int64, bool) {
	seg := t.list.segments[t.pruned]
	if err := os.Remove(t.segmentPath(seg.index)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, false
	}
	n := t.sizes[seg.index]
	delete(t.sizes, seg.index)
	t.pruned++
	return n, true
}

func (t *track) segmentPath(n int) string {
	return filepath.Join(t.dir, "seg"+strconv.Itoa(n)+".m4s")
}

// track returns a session's track for a stream name: "" is a muxed
// session's only track, and nil, its multivariant playlist, with separate
// streams; "video" and "audio" are the separate ones. false for any other.
func (s *session) track(stream string) (*track, bool) {
	switch {
	case stream == "" && s.audio == nil:
		return &s.main, true
	case stream == "":
		return nil, true
	case stream == "video" && s.audio != nil:
		return &s.main, true
	case stream == "audio" && s.audio != nil:
		return s.audio, true
	}
	return nil, false
}
