package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/store"
)

const (
	// probeRetry is how long a failed probe is remembered before the next
	// request may try again.
	probeRetry = time.Minute
	// maxSidecar is the largest subtitle file that is converted. Real ones
	// are well under 1 MB.
	maxSidecar = 4 << 20
	// sidecarFetch bounds the wait for a subtitle file's pieces.
	sidecarFetch = time.Minute
)

// MediaInfo is what is known about an item's file: its streams, whether a
// browser can play the file and each stream directly, its subtitle tracks,
// and the state of the extraction of its embedded subtitles.
type MediaInfo struct {
	// Container, Duration and Bitrate are as in media.Info.
	Container string
	Duration  float64
	Bitrate   int64
	// Video is the main video stream; nil when there is none.
	Video *Video
	Audio []Audio
	// Subtitles are the embedded subtitle streams, then the subtitle files
	// that come with the video.
	Subtitles []Subtitle
	Direct    media.Direct
	// Extraction is nil when the file has no embedded text subtitles.
	Extraction *Extraction
}

// Video is a video stream and whether browsers play it.
type Video struct {
	media.Video
	Direct media.Hint
}

// Audio is an audio stream and whether browsers play it.
type Audio struct {
	media.Audio
	Direct media.Hint
}

// Subtitle is a subtitle track: a stream of the video, or a subtitle file in
// the torrent.
type Subtitle struct {
	// ID names the track for Subtitle: "e" and the stream index, or "s" and
	// the file index.
	ID string
	// File says the track is a subtitle file, not a stream.
	File bool
	// Index is a stream's index in the video; nil for a file.
	Index *int
	// FileIndex and Path are a file's index and path in the torrent; nil
	// and "" for a stream.
	FileIndex *int
	Path      string
	// Codec is ffprobe's name for the format ("subrip", "webvtt", "ass" for
	// files).
	Codec string
	// Kind is media.Text, "image" or "unknown" (see media.Subtitle).
	Kind string
	// Supported says Subtitle can serve the track as WebVTT.
	Supported       bool
	Language        string
	Title           string
	Default         bool
	Forced          bool
	HearingImpaired bool
}

// sidecarCodecs names subtitle file formats as ffprobe names the codecs.
var sidecarCodecs = map[string]string{"srt": "subrip", "vtt": "webvtt", "ass": "ass"}

// probed is what Media learns of an item's file, before it is shaped.
type probed struct {
	media.Info
	sidecars   []media.Sidecar
	extraction *Extraction
}

// shape turns what was probed into a MediaInfo.
func (p probed) shape() MediaInfo {
	out := MediaInfo{
		Container: p.Container, Duration: p.Duration, Bitrate: p.Bitrate,
		Audio: []Audio{}, Subtitles: []Subtitle{}, Direct: media.DirectPlay(p.Info), Extraction: p.extraction,
	}
	if v := p.Video; v != nil {
		out.Video = &Video{Video: *v, Direct: media.VideoHint(*v)}
	}
	for _, a := range p.Audio {
		out.Audio = append(out.Audio, Audio{Audio: a, Direct: media.AudioHint(a)})
	}
	for _, s := range p.Subtitles {
		out.Subtitles = append(out.Subtitles, Subtitle{
			ID: "e" + strconv.Itoa(s.Index), Index: &s.Index, Codec: s.Codec, Kind: s.Kind,
			Supported: s.Kind == media.Text, Language: s.Language, Title: s.Title,
			Default: s.Default, Forced: s.Forced, HearingImpaired: s.HearingImpaired,
		})
	}
	for _, s := range p.sidecars {
		out.Subtitles = append(out.Subtitles, Subtitle{
			ID: "s" + strconv.Itoa(s.FileIndex), File: true, FileIndex: &s.FileIndex, Path: s.Path,
			Codec: sidecarCodecs[s.Format], Kind: media.Text, Supported: true,
			Language: s.Language, Title: s.Title, Forced: s.Forced, HearingImpaired: s.HearingImpaired,
		})
	}
	return out
}

// Extraction states.
const (
	extractNone    = "none"
	extractRunning = "running"
	extractReady   = "ready"
	extractFailed  = "failed"
)

// Extraction is the state of the extraction of an item's embedded text
// subtitles (see live.go): ready once they have all been extracted, running
// while a player is being given them as they are read. Progress (0 to 1) is
// how far into the file the running extraction has read.
type Extraction struct {
	// State is "none", "running", "ready" or "failed".
	State    string
	Progress float64
	Error    string
}

type probeFail struct {
	at  time.Time
	err error
}

// Media returns an item's media info, probing its file the first time. A
// probe reads the file's header (and for some files its end) through the
// torrent, so it may wait for peers.
func (l *Library) Media(ctx context.Context, id int64) (MediaInfo, error) {
	p, err := l.mediaOf(ctx, id)
	if err != nil {
		return MediaInfo{}, err
	}
	return p.shape(), nil
}

// mediaOf is Media before the result is shaped.
func (l *Library) mediaOf(ctx context.Context, id int64) (probed, error) {
	it, err := l.store.Item(id)
	if err != nil {
		return probed{}, mapErr(err)
	}
	m, err := l.probe(ctx, it)
	if err != nil {
		return probed{}, mapErr(err)
	}
	info, err := media.Parse(m.Probe, it.Path)
	if err != nil {
		return probed{}, mapErr(err)
	}
	t, err := l.store.Torrent(it.InfoHash)
	if err != nil {
		return probed{}, mapErr(err)
	}
	files, err := engine.ParseFiles(t.MetaInfo)
	if err != nil {
		return probed{}, mapErr(err)
	}
	list := make([]media.File, len(files))
	for i, f := range files {
		list[i] = media.File{Index: f.Index, Path: f.Path, Video: f.Video}
	}
	out := probed{Info: info, sidecars: media.Sidecars(it.Path, list)}
	if len(textTracks(info)) > 0 {
		out.extraction = l.extractionState(it, m, info.Duration)
	}
	return out, nil
}

// probe returns the stored probe of an item, running ffprobe first when
// there is none. A failure is remembered for a minute, so a client that
// keeps asking does not keep ffprobe busy.
func (l *Library) probe(ctx context.Context, it store.Item) (store.Media, error) {
	if m, err := l.store.Media(it.ID); err == nil {
		return m, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.Media{}, err
	}
	if !l.tools.Available() {
		return store.Media{}, fmt.Errorf("%w: media info needs ffmpeg and ffprobe, which are not installed", ErrUnavailable)
	}
	l.mu.Lock()
	failed, ok := l.probeFailed[it.ID]
	l.mu.Unlock()
	if ok && timeNow().Sub(failed.at) < probeRetry {
		return store.Media{}, failed.err
	}
	url, err := l.streamURL(it, false)
	if err != nil {
		return store.Media{}, err
	}
	err = l.probes.do(ctx, &l.wg, "probe:"+strconv.FormatInt(it.ID, 10), func() error {
		out, err := l.tools.Probe(l.ctx, url)
		if err == nil {
			// A file ffprobe can read but not make sense of is a failure too.
			if _, err = media.Parse(out, it.Path); err == nil {
				return mapErr(l.store.SetProbe(it.ID, out, now()))
			}
		}
		l.log.Warn("probe failed", "item", it.ID, "error", err)
		err = fmt.Errorf("%w: could not read the video's media info", ErrUnavailable)
		l.mu.Lock()
		l.probeFailed[it.ID] = probeFail{at: timeNow(), err: err}
		l.mu.Unlock()
		return err
	})
	if err != nil {
		return store.Media{}, err
	}
	return l.store.Media(it.ID)
}

// ConvertSource returns an item's media info, probing it first if need be,
// and the loopback URL a conversion reads the item's file from.
func (l *Library) ConvertSource(ctx context.Context, id int64) (media.Info, string, error) {
	m, err := l.mediaOf(ctx, id)
	if err != nil {
		return media.Info{}, "", mapErr(err)
	}
	it, err := l.store.Item(id)
	if err != nil {
		return media.Info{}, "", mapErr(err)
	}
	url, err := l.streamURL(it, false)
	if err != nil {
		return media.Info{}, "", mapErr(err)
	}
	return m.Info, url, nil
}

// streamURL is the loopback URL ffmpeg reads an item's file from. With
// cached, reads of data that is not downloaded fail instead of fetching it.
func (l *Library) streamURL(it store.Item, cached bool) (string, error) {
	l.mu.Lock()
	base := l.loopback
	l.mu.Unlock()
	if base == "" {
		return "", fmt.Errorf("%w: the server's own address is not known yet", ErrUnavailable)
	}
	u := fmt.Sprintf("%s/stream/%s/%d", base, it.InfoHash, it.FileIndex)
	if cached {
		u += "?cached=1"
	}
	return u, nil
}

// textTracks returns the embedded subtitle streams that can become WebVTT.
func textTracks(info media.Info) []media.Subtitle {
	var out []media.Subtitle
	for _, s := range info.Subtitles {
		if s.Kind == media.Text {
			out = append(out, s)
		}
	}
	return out
}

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

// itemDir is the folder of an item's converted subtitles and previews. Its
// name is the item's id: nothing from a torrent goes into these paths.
func (l *Library) itemDir(id int64) string {
	return filepath.Join(l.mediaDir, strconv.FormatInt(id, 10))
}

// subtitleFile is where a track's WebVTT is kept; track has been checked
// against trackRe.
func (l *Library) subtitleFile(id int64, track string) string {
	return filepath.Join(l.itemDir(id), "sub-"+track+".vtt")
}

// forgetMedia stops an item's extraction and deletes its converted
// subtitles and previews; the item is gone.
func (l *Library) forgetMedia(id int64) {
	l.mu.Lock()
	runs := slices.Clone(l.live[id])
	delete(l.probeFailed, id)
	for k := range l.noPreview {
		if k.item == id {
			delete(l.noPreview, k)
		}
	}
	l.mu.Unlock()
	stopRuns(runs)
	if err := os.RemoveAll(l.itemDir(id)); err != nil {
		l.log.Warn("could not delete media files", "item", id, "error", err)
	}
}

// dropIfDeleted deletes an item's media folder when the item was deleted
// while something was being written into it.
func (l *Library) dropIfDeleted(id int64) {
	if _, err := l.store.Item(id); errors.Is(err, store.ErrNotFound) {
		os.RemoveAll(l.itemDir(id))
	}
}
