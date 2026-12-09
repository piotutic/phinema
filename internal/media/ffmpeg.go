package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ErrUnavailable is returned when ffmpeg or ffprobe is not installed.
var ErrUnavailable = errors.New("ffmpeg and ffprobe are not installed")

// ErrBusy is returned when a preview frame was asked for while as many are
// already being made as are allowed.
var ErrBusy = errors.New("too many requests for preview frames")

// Time limits per run. Probing and extraction read through the torrent, so
// they wait for peers; extraction may read the whole file.
const (
	probeTimeout   = 2 * time.Minute
	convertTimeout = 30 * time.Second
	frameTimeout   = 15 * time.Second
	extractTimeout = 4 * time.Hour
	// thumbTimeout is longer than frameTimeout: a thumbnail is made in the
	// background, and nobody is waiting for it.
	thumbTimeout = time.Minute
	// keyframeTimeout bounds finding where a conversion starts, which reads
	// a little of the file around that point.
	keyframeTimeout = time.Minute
)

// videoFormats are the demuxers allowed to read a video. Naming them keeps
// ffmpeg from treating a file that only claims to be a video as a playlist
// or a list of other files to open.
//
// loopbackProtocols is safe only because none of these demuxers opens
// another input: allowing http lets any such demuxer fetch other loopback
// URLs. Never add one that does (hls, concat, dash and the like), and never
// enable mov's external references (enable_drefs).
const videoFormats = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,mpegts,mpeg,asf,flv,ogg"

// loopbackProtocols are the protocols allowed to read a video at a loopback
// URL: what that URL needs and no more, so no input can make ffmpeg open a
// local file or another kind of URL. Every run that reads a video passes it
// with videoFormats.
const loopbackProtocols = "http,tcp"

// Tools runs ffprobe and ffmpeg with time limits and a bounded number of
// processes of each kind. Inputs are given as loopback URLs or paths of files
// the caller wrote; arguments never pass through a shell.
type Tools struct {
	ffmpeg, ffprobe string
	probe           chan struct{}
	convert         chan struct{}
	frame           chan struct{}
	extract         chan struct{}

	// The hardware encoder, found on first use (see hardware).
	hwOnce     sync.Once
	hw         *encoder
	hwSet      bool         // a test chose hw
	hwFailures atomic.Int32 // conversions that failed on it
}

// NewTools returns Tools for the given programs; either path may be "".
// Without ffmpeg every method returns ErrUnavailable; without ffprobe every
// method but Thumbnail does.
func NewTools(ffmpeg, ffprobe string) *Tools {
	return &Tools{
		ffmpeg: ffmpeg, ffprobe: ffprobe,
		probe:   make(chan struct{}, 2),
		convert: make(chan struct{}, 2),
		frame:   make(chan struct{}, 2),
		// Subtitle extraction has a bound of its own rather than sharing
		// the conversion setting: a run only demuxes, which costs little
		// processor time, and spends most of its life waiting for its
		// players (it is paced to them), so taking a conversion slot would
		// keep a conversion from starting for nothing. The bound is on
		// open streams and processes: a run per player region, a few
		// players at a time; more runs wait their turn, and say so.
		extract: make(chan struct{}, 4),
	}
}

// Available reports whether both programs are installed.
func (t *Tools) Available() bool {
	return t != nil && t.ffmpeg != "" && t.ffprobe != ""
}

// ThumbnailsAvailable reports whether ffmpeg is installed, which is all
// Thumbnail needs.
func (t *Tools) ThumbnailsAvailable() bool {
	return t != nil && t.ffmpeg != ""
}

// Probe runs ffprobe on a loopback URL and returns its JSON output, for
// Parse.
func (t *Tools) Probe(ctx context.Context, url string) ([]byte, error) {
	if !t.Available() {
		return nil, ErrUnavailable
	}
	out, err := t.run(ctx, t.probe, probeTimeout, t.ffprobe,
		"-v", "error", "-protocol_whitelist", loopbackProtocols, "-format_whitelist", videoFormats,
		"-print_format", "json", "-show_format", "-show_streams", url)
	if err != nil {
		return nil, err
	}
	if len(out) > maxProbeOutput {
		return nil, errors.New("ffprobe output is unreasonably large")
	}
	return out, nil
}

// maxProbeOutput bounds what is stored for one file; real output is a few KB.
const maxProbeOutput = 1 << 20

// ConvertSubtitle converts the subtitle file src, which the caller wrote, in
// the given format ("srt", "vtt" or "ass") to WebVTT at out. charenc names
// the file's character encoding when it is not UTF-8.
func (t *Tools) ConvertSubtitle(ctx context.Context, src, format, charenc, out string) error {
	if !t.Available() {
		return ErrUnavailable
	}
	demuxer, ok := map[string]string{"srt": "srt", "vtt": "webvtt", "ass": "ass"}[format]
	if !ok {
		return fmt.Errorf("unknown subtitle format %q", format)
	}
	args := []string{"-nostdin", "-loglevel", "error", "-protocol_whitelist", "file", "-f", demuxer}
	if charenc != "" {
		args = append(args, "-sub_charenc", charenc)
	}
	args = append(args, "-i", src, "-map", "0:s:0", "-c:s", "webvtt", "-f", "webvtt", "-y", out+".tmp")
	return t.write(ctx, t.convert, convertTimeout, args, map[string]string{out: out + ".tmp"})
}

// Frame writes one JPEG frame, width pixels wide, from at seconds into the
// video at a loopback URL. It does not wait for a free slot: when as many
// frames are being made as are allowed, it returns ErrBusy.
func (t *Tools) Frame(ctx context.Context, url string, at float64, width int, out string) error {
	select {
	case t.frame <- struct{}{}:
	default:
		return ErrBusy
	}
	defer func() { <-t.frame }()
	if !t.Available() {
		return ErrUnavailable
	}
	args := []string{"-nostdin", "-loglevel", "error",
		"-protocol_whitelist", loopbackProtocols, "-format_whitelist", videoFormats,
		"-ss", strconv.FormatFloat(at, 'f', 2, 64), "-i", url,
		"-frames:v", "1", "-vf", fmt.Sprintf("scale=%d:-2", width), "-q:v", "5", "-f", "image2", "-y", out + ".tmp"}
	return t.write(ctx, nil, frameTimeout, args, map[string]string{out: out + ".tmp"})
}

// Thumbnail writes an item's thumbnail: one JPEG frame, 640 pixels wide,
// from at seconds into the video at a loopback URL. It reads the video with
// the same limits as Frame; unlike Frame it needs only ffmpeg, has no limit
// on runs and waits up to a minute; the caller makes one at a time per item.
func (t *Tools) Thumbnail(ctx context.Context, url string, at float64, out string) error {
	if !t.ThumbnailsAvailable() {
		return ErrUnavailable
	}
	tmp := out + ".tmp.jpg"
	args := []string{"-nostdin", "-loglevel", "error",
		"-protocol_whitelist", loopbackProtocols, "-format_whitelist", videoFormats,
		"-ss", strconv.FormatFloat(at, 'f', 2, 64), "-i", url,
		"-frames:v", "1", "-vf", "scale=640:-2", "-q:v", "4", "-y", tmp}
	return t.write(ctx, nil, thumbTimeout, args, map[string]string{out: tmp})
}

// write runs ffmpeg to produce files: tmps maps each final path to the
// temporary one that args tell ffmpeg to write. On success every temporary
// file is renamed into place; on failure all are removed.
func (t *Tools) write(ctx context.Context, slots chan struct{}, limit time.Duration, args []string, tmps map[string]string) error {
	cleanup := func() {
		for _, tmp := range tmps {
			os.Remove(tmp)
		}
	}
	if _, err := t.run(ctx, slots, limit, t.ffmpeg, args...); err != nil {
		cleanup()
		return err
	}
	for final, tmp := range tmps {
		if err := os.Rename(tmp, final); err != nil {
			cleanup()
			return err
		}
	}
	return nil
}

// run waits for a slot (when slots is not nil), then runs a program with a
// time limit and returns its standard output. The caller checks first that
// the programs it needs are installed.
func (t *Tools) run(ctx context.Context, slots chan struct{}, limit time.Duration, prog string, args ...string) ([]byte, error) {
	if t == nil || prog == "" {
		return nil, ErrUnavailable
	}
	if slots != nil {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, prog, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s: %w", prog, ctx.Err())
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 500 {
			msg = msg[:500]
		}
		return nil, fmt.Errorf("%s: %v: %s", prog, err, msg)
	}
	return stdout.Bytes(), nil
}
