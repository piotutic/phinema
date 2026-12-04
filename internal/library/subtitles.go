package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"unicode/utf8"

	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/store"
)

// Subtitle track ids: "e" and a stream index for embedded subtitles, "s"
// and a file index for subtitle files in the torrent.
var trackRe = regexp.MustCompile(`^([es])(\d{1,6})$`)

// Cursor is what a player says when it asks for an embedded track whose
// extraction is not complete: At is its playback position in seconds, Run
// and From the run and Next of its last answer ("" and 0 the first time),
// and Player a name it keeps for as long as it is open, which tells players
// on the same item apart.
type Cursor struct {
	At     float64
	Run    string
	From   int64
	Player string
}

// SubtitleText is a subtitle track, whole or as far as it is extracted.
type SubtitleText struct {
	// File is the whole track as WebVTT, when there is one.
	File string
	// Otherwise Cues are the cues extracted since the cursor (since the
	// start of Run, when the cursor names another run), Next is the
	// cursor's next From, and Reached is how far into the file, in
	// seconds, the run has read.
	Cues    []byte
	Run     string
	Next    int64
	Reached float64
	// State is "queued", "running" or "done" (liveQueued and so on).
	State string
}

// States of the run behind a SubtitleText that is not whole.
const (
	// liveQueued: as many runs as allowed are under way; this one waits.
	liveQueued  = "queued"
	liveRunning = "running"
	// liveDone: the run read to the end of the file; nothing more comes
	// unless the player moves before where it started.
	liveDone = "done"
)

// Subtitle returns one of an item's subtitle tracks (see SubtitleTrack). A
// subtitle file in the torrent is fetched and converted on first use. An
// embedded one is whole once it has been extracted from start to end;
// until then it is extracted while it is asked for, from near c.At, and
// each answer has the cues extracted since the last (see live.go).
func (l *Library) Subtitle(ctx context.Context, id int64, track string, c Cursor) (SubtitleText, error) {
	m := trackRe.FindStringSubmatch(track)
	if m == nil {
		return SubtitleText{}, ErrNotFound
	}
	n, _ := strconv.Atoi(m[2])
	info, err := l.mediaOf(ctx, id)
	if err != nil {
		return SubtitleText{}, mapErr(err)
	}
	file := l.subtitleFile(id, track)

	if m[1] == "e" {
		for _, s := range info.Subtitles {
			if s.Index != n {
				continue
			}
			if s.Kind != media.Text {
				return SubtitleText{}, fmt.Errorf("%w: image-based subtitles (%s) cannot be shown as text", ErrUnsupported, s.Codec)
			}
			if _, err := os.Stat(file); err == nil {
				return SubtitleText{File: file}, nil
			}
			it, err := l.store.Item(id)
			if err != nil {
				return SubtitleText{}, mapErr(err)
			}
			text, err := l.liveCues(it, info.Info, s.Index, c)
			return text, mapErr(err)
		}
		return SubtitleText{}, ErrNotFound
	}

	for _, s := range info.sidecars {
		if s.FileIndex != n {
			continue
		}
		if _, err := os.Stat(file); err == nil {
			return SubtitleText{File: file}, nil
		}
		it, err := l.store.Item(id)
		if err != nil {
			return SubtitleText{}, mapErr(err)
		}
		err = l.probes.do(ctx, &l.wg, "sidecar:"+strconv.FormatInt(id, 10)+":"+track, func() error {
			return l.convertSidecar(it, s, file)
		})
		if err != nil {
			return SubtitleText{}, mapErr(err)
		}
		return SubtitleText{File: file}, nil
	}
	return SubtitleText{}, ErrNotFound
}

// convertSidecar fetches a subtitle file through the torrent and converts
// it to WebVTT. Files that are not valid UTF-8 are read as Windows-1252,
// which is what most such subtitle files are.
func (l *Library) convertSidecar(it store.Item, s media.Sidecar, out string) error {
	ctx, cancel := context.WithTimeout(l.ctx, sidecarFetch)
	defer cancel()
	r, err := l.Open(ctx, it.InfoHash, s.FileIndex, false)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(r, maxSidecar+1))
	r.Close()
	if err != nil {
		return fmt.Errorf("%w: could not fetch the subtitle file: %v", ErrUnavailable, err)
	}
	if len(data) > maxSidecar {
		return fmt.Errorf("%w: the subtitle file is too large", ErrUnsupported)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	src := out + ".src"
	if err := os.WriteFile(src, data, 0o644); err != nil {
		return err
	}
	defer os.Remove(src)
	charenc := ""
	if !utf8.Valid(data) {
		charenc = "CP1252"
	}
	if err := l.tools.ConvertSubtitle(l.ctx, src, s.Format, charenc, out); err != nil {
		if errors.Is(err, media.ErrUnavailable) {
			return fmt.Errorf("%w: subtitles need ffmpeg, which is not installed", ErrUnavailable)
		}
		l.log.Warn("subtitle conversion failed", "item", it.ID, "file", s.FileIndex, "error", err)
		return fmt.Errorf("%w: the subtitle file could not be converted", ErrUnsupported)
	}
	l.dropIfDeleted(it.ID)
	return nil
}

// subtitleFile is where a track's WebVTT is kept; track has been checked
// against trackRe.
func (l *Library) subtitleFile(id int64, track string) string {
	return filepath.Join(l.itemDir(id), "sub-"+track+".vtt")
}
