package media

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Extraction is one ffmpeg run that reads a video from a loopback URL,
// starting From seconds in, and writes embedded text subtitle streams as
// WebVTT while it reads. Each cue is flushed to its file as soon as ffmpeg
// has it, so the files grow as the run goes and ReadCues can serve what is
// there; a run that ends without error has written whole files.
//
// Besides the subtitles, the run copies one other stream (the video,
// normally) to nowhere: ffmpeg then reports how far into the file it has
// read, which Reached returns. Subtitle streams alone would only say where
// the last cue was, which says little in a long silence.
type Extraction struct {
	From float64

	done chan struct{}

	mu      sync.Mutex
	reached float64
	err     error
	proc    int // ffmpeg's process id, once started
}

// Done is closed when ffmpeg has exited (or never started).
func (x *Extraction) Done() <-chan struct{} { return x.done }

// Err is why the run ended: nil when it read the whole file, the context's
// error when it was stopped. It is only meaningful once Done is closed.
func (x *Extraction) Err() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.err
}

// Reached is how far into the file, in seconds, the run has read.
func (x *Extraction) Reached() float64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.reached
}

// Started says whether ffmpeg has started: a run waits for a free slot
// first.
func (x *Extraction) Started() bool { return x.pid() != 0 }

func (x *Extraction) pid() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.proc
}

// Extract starts extracting the text subtitle streams in outs (stream index
// to WebVTT file) from the video at url, from seconds in. clock is the
// stream copied to measure progress; it must exist (the video stream, or a
// subtitle stream when there is no video). The run waits for a free slot,
// then runs until it reaches the end of the file, fails, or ctx is done;
// cancelling ctx kills ffmpeg. The files are left where they are.
//
// Cue times are the file's own, whatever from is: a run from part-way
// writes the same times as one from the start.
func (t *Tools) Extract(ctx context.Context, url string, from float64, clock int, outs map[int]string) (*Extraction, error) {
	if !t.Available() {
		return nil, ErrUnavailable
	}
	if len(outs) == 0 {
		return nil, errors.New("no subtitle streams to extract")
	}
	streams := make([]int, 0, len(outs))
	for s := range outs {
		streams = append(streams, s)
	}
	sort.Ints(streams)
	// No -xerror: one malformed subtitle event would end the whole run.
	// ffmpeg ends cleanly when its input ends early, so whether the file
	// was read to its end is the caller's to check.
	args := []string{"-nostdin", "-nostats", "-loglevel", "error",
		"-protocol_whitelist", loopbackProtocols, "-format_whitelist", videoFormats}
	at := strconv.FormatFloat(from, 'f', 3, 64)
	if from > 0 {
		args = append(args, "-ss", at)
	}
	args = append(args, "-i", url)
	for _, s := range streams {
		args = append(args, "-map", "0:"+strconv.Itoa(s), "-c:s", "webvtt")
		if from > 0 {
			// The seek made times start at 0; this puts them back.
			args = append(args, "-output_ts_offset", at)
		}
		args = append(args, "-flush_packets", "1", "-f", "webvtt", "-y", outs[s])
	}
	args = append(args, "-map", "0:"+strconv.Itoa(clock), "-c", "copy", "-f", "null", "-",
		"-progress", "pipe:1", "-stats_period", "1")

	x := &Extraction{From: from, reached: from, done: make(chan struct{})}
	go func() {
		defer close(x.done)
		err := t.extract1(ctx, x, args)
		x.mu.Lock()
		x.err = err
		x.mu.Unlock()
	}()
	return x, nil
}

// extract1 runs ffmpeg for x once a slot is free, following its progress
// report on standard output.
func (t *Tools) extract1(ctx context.Context, x *Extraction, args []string) error {
	select {
	case t.extract <- struct{}{}:
		defer func() { <-t.extract }()
	case <-ctx.Done():
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, extractTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.ffmpeg, args...)
	// Once ffmpeg is killed, do not wait long for its pipes.
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	x.mu.Lock()
	x.proc = cmd.Process.Pid
	x.mu.Unlock()

	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		us, ok := strings.CutPrefix(sc.Text(), "out_time_us=")
		if !ok {
			continue
		}
		if n, err := strconv.ParseInt(us, 10, 64); err == nil {
			x.mu.Lock()
			x.reached = max(x.reached, x.From+float64(n)/1e6)
			x.mu.Unlock()
		}
	}
	// Drain what is left if the scanner gave up, so ffmpeg never blocks.
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%s: %w", t.ffmpeg, ctx.Err())
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 500 {
			msg = msg[:500]
		}
		return fmt.Errorf("%s: %v: %s", t.ffmpeg, err, msg)
	}
	return nil
}

// maxCueRead bounds one read of a growing subtitle file; a whole film's
// subtitles are a few hundred KB.
const maxCueRead = 8 << 20

// ReadCues returns the cues of a WebVTT file that an Extraction may still
// be writing, from byte offset from, the offset to ask from next time, and
// the size of the file as read, to pass as settled to the next call.
//
// ffmpeg writes each cue whole, in one write, but a reader may still catch
// a write half done. So a cue is handed out once the next one has begun
// (ffmpeg starts every cue with a blank line), once the run has finished,
// or once the file ends with a line break and has not grown since the last
// look (settled is the size then; -1 for none). The last of these means a
// line after a long silence comes at the next look, not with the next line.
// A file that does not exist yet has nothing in it.
func ReadCues(path string, from int64, finished bool, settled int64) ([]byte, int64, int64, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, from, -1, nil
	}
	if err != nil {
		return nil, from, -1, err
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return nil, from, -1, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCueRead))
	if err != nil {
		return nil, from, -1, err
	}
	size := from + int64(len(data))
	if finished || (size == settled && bytes.HasSuffix(data, []byte("\n"))) {
		return data, size, size, nil
	}
	end := bytes.LastIndex(data, []byte("\n\n"))
	if end < 0 {
		return nil, from, size, nil
	}
	return data[:end+1], from + int64(end+1), size, nil
}
