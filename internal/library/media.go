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
// browser can play it directly, the subtitle files that come with it, and
// the state of the extraction of its embedded subtitles.
type MediaInfo struct {
	media.Info
	Direct   media.Direct
	Sidecars []media.Sidecar
	// Extraction is nil when the file has no embedded text subtitles.
	Extraction *Extraction
}

// Extraction states.
const (
	ExtractNone    = "none"
	ExtractRunning = "running"
	ExtractReady   = "ready"
	ExtractFailed  = "failed"
)

// Extraction is the state of the job that extracts an item's embedded text
// subtitles. Progress (0 to 1) is how much of the file is downloaded, since
// the job has to read all of it; it is set while running.
type Extraction struct {
	State    string
	Progress float64
	Error    string
}

type probeFail struct {
	at  time.Time
	err error
}

// extraction is a running or failed extraction job.
type extraction struct {
	running bool
	err     string
	cancel  context.CancelFunc
	done    chan struct{}
}

// Media returns an item's media info, probing its file the first time. A
// probe reads the file's header (and for some files its end) through the
// torrent, so it may wait for peers.
func (l *Library) Media(ctx context.Context, id int64) (MediaInfo, error) {
	it, err := l.store.Item(id)
	if err != nil {
		return MediaInfo{}, mapErr(err)
	}
	m, err := l.probe(ctx, it)
	if err != nil {
		return MediaInfo{}, err
	}
	info, err := media.Parse(m.Probe, it.Path)
	if err != nil {
		return MediaInfo{}, err
	}
	t, err := l.store.Torrent(it.InfoHash)
	if err != nil {
		return MediaInfo{}, mapErr(err)
	}
	files, err := engine.ParseFiles(t.MetaInfo)
	if err != nil {
		return MediaInfo{}, err
	}
	out := MediaInfo{Info: info, Direct: media.DirectPlay(info), Sidecars: media.Sidecars(it.Path, files)}
	if len(textTracks(info)) > 0 {
		out.Extraction = l.extractionState(it, m)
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
	m, err := l.Media(ctx, id)
	if err != nil {
		return media.Info{}, "", err
	}
	it, err := l.store.Item(id)
	if err != nil {
		return media.Info{}, "", mapErr(err)
	}
	url, err := l.streamURL(it, false)
	if err != nil {
		return media.Info{}, "", err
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

// Subtitle returns the WebVTT file of one of an item's subtitle tracks (see
// SubtitleTrack). A subtitle file in the torrent is fetched and converted
// on first use; an embedded one is only there once ExtractSubtitles has
// finished.
func (l *Library) Subtitle(ctx context.Context, id int64, track string) (string, error) {
	m := trackRe.FindStringSubmatch(track)
	if m == nil {
		return "", ErrNotFound
	}
	n, _ := strconv.Atoi(m[2])
	info, err := l.Media(ctx, id)
	if err != nil {
		return "", err
	}
	file := l.subtitleFile(id, track)

	if m[1] == "e" {
		for _, s := range info.Subtitles {
			if s.Index != n {
				continue
			}
			if s.Kind != media.Text {
				return "", fmt.Errorf("%w: image-based subtitles (%s) cannot be shown as text", ErrUnsupported, s.Codec)
			}
			if _, err := os.Stat(file); err != nil {
				return "", fmt.Errorf("%w: embedded subtitles have not been extracted yet", ErrPending)
			}
			return file, nil
		}
		return "", ErrNotFound
	}

	for _, s := range info.Sidecars {
		if s.FileIndex != n {
			continue
		}
		if _, err := os.Stat(file); err == nil {
			return file, nil
		}
		it, err := l.store.Item(id)
		if err != nil {
			return "", mapErr(err)
		}
		err = l.probes.do(ctx, &l.wg, "sidecar:"+strconv.FormatInt(id, 10)+":"+track, func() error {
			return l.convertSidecar(it, s, file)
		})
		if err != nil {
			return "", err
		}
		return file, nil
	}
	return "", ErrNotFound
}

// convertSidecar fetches a subtitle file through the torrent and converts
// it to WebVTT. Files that are not valid UTF-8 are read as Windows-1252,
// which is what most such subtitle files are.
func (l *Library) convertSidecar(it store.Item, s media.Sidecar, out string) error {
	ctx, cancel := context.WithTimeout(l.ctx, sidecarFetch)
	defer cancel()
	r, err := l.Open(ctx, it.InfoHash, s.FileIndex)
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

// ExtractSubtitles starts extracting an item's embedded text subtitles in the
// background, unless that is done or under way, and returns the state.
//
// The job reads the whole file through the loopback stream, so the whole
// file is downloaded. While it runs its open stream protects the torrent
// from eviction, so the cache may grow past its limit by up to this file;
// afterwards the usual rules apply. The extracted files are kept when the
// torrent's data is evicted, since they are small and costly to make again,
// and are deleted with the item. A viewer watching at the same time shares
// the torrent's bandwidth with the job: the client fetches the pieces under
// both readers, so playback far from the job's position may buffer more
// until it is done. Only one job runs at a time; others wait their turn.
func (l *Library) ExtractSubtitles(ctx context.Context, id int64) (Extraction, error) {
	info, err := l.Media(ctx, id)
	if err != nil {
		return Extraction{}, err
	}
	tracks := textTracks(info.Info)
	if len(tracks) == 0 {
		return Extraction{}, fmt.Errorf("%w: the video has no embedded text subtitles", ErrInvalid)
	}
	if info.Extraction.State == ExtractReady || info.Extraction.State == ExtractRunning {
		return *info.Extraction, nil
	}
	it, err := l.store.Item(id)
	if err != nil {
		return Extraction{}, mapErr(err)
	}
	url, err := l.streamURL(it, false)
	if err != nil {
		return Extraction{}, err
	}
	outs := map[int]string{}
	for _, s := range tracks {
		outs[s.Index] = l.subtitleFile(id, "e"+strconv.Itoa(s.Index))
	}
	if err := os.MkdirAll(l.itemDir(id), 0o755); err != nil {
		return Extraction{}, err
	}

	l.mu.Lock()
	if j := l.jobs[id]; j != nil && j.running {
		l.mu.Unlock()
		return Extraction{State: ExtractRunning}, nil
	}
	jobCtx, cancel := context.WithCancel(l.ctx)
	job := &extraction{running: true, cancel: cancel, done: make(chan struct{})}
	l.jobs[id] = job
	l.mu.Unlock()

	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		defer close(job.done)
		defer cancel()
		err := l.tools.ExtractSubtitles(jobCtx, url, outs)
		if err == nil {
			err = l.store.SetSubtitlesExtracted(id, now())
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		switch {
		case err == nil:
			delete(l.jobs, id)
			l.log.Info("subtitles extracted", "item", id, "tracks", len(outs))
		case jobCtx.Err() != nil:
			delete(l.jobs, id) // deleted or shutting down
		default:
			l.log.Warn("subtitle extraction failed", "item", id, "error", err)
			job.running = false
			job.err = "the subtitles could not be extracted"
			if errors.Is(err, media.ErrUnavailable) {
				job.err = "subtitles need ffmpeg, which is not installed"
			}
		}
	}()
	return *l.extractionState(it, store.Media{}), nil
}

// extractionState reports an item's extraction job; m is its stored media
// row.
func (l *Library) extractionState(it store.Item, m store.Media) *Extraction {
	if m.SubtitlesAt != 0 {
		return &Extraction{State: ExtractReady, Progress: 1}
	}
	l.mu.Lock()
	j := l.jobs[it.ID]
	var state Extraction
	switch {
	case j == nil:
		state.State = ExtractNone
	case j.running:
		state.State = ExtractRunning
	default:
		state.State, state.Error = ExtractFailed, j.err
	}
	l.mu.Unlock()
	if state.State == ExtractRunning {
		if size, ranges, err := l.engine.FileRanges(it.InfoHash, it.FileIndex); err == nil && size > 0 {
			state.Progress = round4(float64(rangeBytes(ranges)) / float64(size))
		}
	}
	return &state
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
	j := l.jobs[id]
	delete(l.probeFailed, id)
	for k := range l.noPreview {
		if k.item == id {
			delete(l.noPreview, k)
		}
	}
	l.mu.Unlock()
	if j != nil && j.running {
		j.cancel()
		<-j.done
	}
	l.mu.Lock()
	delete(l.jobs, id)
	l.mu.Unlock()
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
