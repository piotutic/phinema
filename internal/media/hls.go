package media

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Qualities a conversion can aim for. original keeps the source's size and,
// where the browser can decode it, its video stream as it is.
const (
	original = "original"
	q1080    = "1080p"
	q720     = "720p"
	q480     = "480p"
)

// qualityHeight is the picture height of a quality; 0 for original or an
// unknown quality.
func qualityHeight(q string) int {
	switch q {
	case q1080:
		return 1080
	case q720:
		return 720
	case q480:
		return 480
	}
	return 0
}

// validQuality reports whether q is one of the qualities.
func validQuality(q string) bool {
	return q == original || qualityHeight(q) > 0
}

// SegmentSeconds is the target length of an HLS segment. Transcoded video
// gets a keyframe at every boundary, so its segments are this long; copied
// video can only be cut at its own keyframes.
const SegmentSeconds = 4

// Plan says how a file is turned into HLS a browser can play: which streams
// are used, and whether each is copied or re-encoded.
type Plan struct {
	VideoIndex int
	// CopyVideo keeps the video stream as it is; otherwise it becomes 8-bit
	// 4:2:0 H.264 of at most Height lines.
	CopyVideo bool
	// Height caps a transcoded picture's height; 0 keeps the source's.
	Height int
	// AudioIndex is the audio stream used, or -1 when there is none.
	AudioIndex int
	// CopyAudio keeps the audio stream as it is; otherwise it becomes
	// stereo AAC.
	CopyAudio bool
	// Software keeps a transcode on the processor even where the machine
	// has video hardware for it.
	Software bool
	// Separate writes picture and sound as separate streams under a
	// multivariant playlist, for Apple's player (see hlsArgs). It needs
	// audio and is ignored without.
	Separate bool
	// sourceHeight sets the bit rate cap of a transcode at original quality.
	sourceHeight int
	// videoTag is the sample entry a copied video stream is written with,
	// where the muxer's own choice is not one browsers take; "" leaves it.
	videoTag string
	// experimental says the copied audio needs the muxer's leave to be put
	// in MP4 by older ffmpeg versions.
	experimental bool
}

// PlanConversion decides how to convert a file. audio is the stream index
// of the wanted audio track, or -1 for the file's default track; quality is
// one of the qualities. Streams the browser can already decode are copied,
// which costs next to nothing and loses nothing: H.264 that is 8-bit 4:2:0,
// at original quality, and AAC audio, which every browser plays; and the
// codecs in plays, which is what the asking browser says it decodes beyond
// those: video as codec and bit depth ("hevc:10", "av1:8"), audio as the
// codec ("eac3"), in ffprobe's names. Names it does not know are ignored.
func PlanConversion(info Info, audio int, quality string, plays []string) (Plan, error) {
	if info.Video == nil {
		return Plan{}, errors.New("the file has no video")
	}
	if !validQuality(quality) {
		return Plan{}, fmt.Errorf("unknown quality %q", quality)
	}
	v := *info.Video
	p := Plan{VideoIndex: v.Index, AudioIndex: -1, sourceHeight: v.Height}
	if quality == original {
		switch {
		case browserH264(v):
			p.CopyVideo = true
		case copyable(v) && slices.Contains(plays, videoToken(v)):
			p.CopyVideo = true
			if v.Codec == "hevc" {
				// Safari takes HEVC in MP4 only as hvc1; ffmpeg writes hev1.
				p.videoTag = "hvc1"
			}
		}
	}
	if !p.CopyVideo {
		if h := qualityHeight(quality); h > 0 && (v.Height == 0 || v.Height > h) {
			p.Height = h
		}
	}
	var a *Audio
	if audio < 0 {
		a = info.defaultAudio()
	} else {
		for k := range info.Audio {
			if info.Audio[k].Index == audio {
				a = &info.Audio[k]
			}
		}
		if a == nil {
			return Plan{}, fmt.Errorf("the file has no audio stream %d", audio)
		}
	}
	if a != nil {
		p.AudioIndex = a.Index
		p.CopyAudio = a.Codec == "aac" || (mp4Audio[a.Codec] && slices.Contains(plays, a.Codec))
		p.experimental = p.CopyAudio && a.Codec == "flac"
	}
	return p, nil
}

// mp4Audio are the audio codecs besides AAC that fragmented MP4 carries
// and some browsers decode.
var mp4Audio = map[string]bool{"ac3": true, "eac3": true, "opus": true, "flac": true, "mp3": true}

// browserH264 reports whether a video stream is H.264 every browser decodes.
func browserH264(v Video) bool {
	if v.Codec != "h264" || VideoHint(v).Verdict != yes {
		return false
	}
	switch v.PixelFormat {
	case "", "yuv420p", "yuvj420p":
		return true
	}
	return false
}

// copyable reports whether a video stream could be copied for a browser
// that decodes its codec: HEVC or AV1 in 4:2:0, which is all browsers
// decode of them. Dolby Vision is left out: without its enhancement layer
// read, some of it shows in false colours.
func copyable(v Video) bool {
	if (v.Codec != "hevc" && v.Codec != "av1") || v.HDR == "Dolby Vision" {
		return false
	}
	switch v.PixelFormat {
	case "", "yuv420p", "yuvj420p", "yuv420p10le":
		return true
	}
	return false
}

// videoToken names a video stream as browsers are asked about it: the
// codec and its bit depth, 8 when that is not known.
func videoToken(v Video) string {
	depth := v.BitDepth
	if depth == 0 {
		depth = 8
	}
	return v.Codec + ":" + strconv.Itoa(depth)
}

// maxRate caps a transcode's bit rate by picture height, so a CRF encode of
// a busy scene cannot outrun a home network.
func maxRate(height int) string {
	switch {
	case height > 1440:
		return "25M"
	case height > 1080:
		return "14M"
	case height > 720:
		return "8M"
	case height > 480:
		return "4M"
	}
	return "1500k"
}

// hlsArgs returns the ffmpeg arguments that convert the video at a loopback
// URL from start seconds (relative to the file's start) into an HLS event
// playlist with fragmented MP4 segments in dir: index.m3u8, init.mp4 and
// seg<n>.m4s from 0. Progress goes to standard output as key=value lines.
//
// With p.Separate and audio, picture and sound are separate streams
// instead: dir holds the multivariant index.m3u8, which names them, and a
// folder for each, video/ and audio/, with its own index.m3u8,
// init_<stream>.mp4 and seg<n>.m4s. Apple's player refuses fragmented MP4
// segments that carry both: it loads the first again and again and never
// plays.
//
// Video that is not copied is encoded with enc. Seeking is on the input.
// Re-encoded streams start exactly at start;
// copied video starts at the keyframe at or before it, so callers that copy
// video pass a keyframe's time (see Keyframe).
func hlsArgs(url string, start float64, p Plan, dir string, enc encoder) []string {
	// -y: a second attempt (see ConvertHLS) writes over what the first left.
	args := []string{"-nostdin", "-y", "-loglevel", "error", "-nostats", "-progress", "pipe:1", "-stats_period", "1",
		"-protocol_whitelist", loopbackProtocols, "-format_whitelist", videoFormats}
	if !p.CopyVideo {
		args = append(args, enc.input...)
	}
	if start > 0 {
		args = append(args, "-ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	args = append(args, "-i", url, "-map", "0:"+strconv.Itoa(p.VideoIndex))
	if p.AudioIndex >= 0 {
		args = append(args, "-map", "0:"+strconv.Itoa(p.AudioIndex))
	}
	args = append(args, "-map_metadata", "-1", "-map_chapters", "-1", "-sn", "-dn")
	if p.CopyVideo {
		args = append(args, "-c:v", "copy")
		if p.videoTag != "" {
			args = append(args, "-tag:v", p.videoTag)
		}
	} else {
		height := p.Height
		if height == 0 {
			height = p.sourceHeight
		}
		args = append(args, enc.videoArgs(p.Height, maxRate(height))...)
	}
	if p.AudioIndex >= 0 {
		if p.CopyAudio {
			args = append(args, "-c:a", "copy")
			if p.experimental {
				args = append(args, "-strict", "experimental")
			}
		} else {
			// -ac 2 downmixes with libswresample's ITU-R BS.775 matrix: centre
			// and surrounds at -3 dB, LFE left out, scaled so nothing clips.
			args = append(args, "-c:a", "aac", "-b:a", "160k", "-ac", "2")
		}
	}
	args = append(args, "-max_muxing_queue_size", "4096",
		"-f", "hls", "-hls_time", strconv.Itoa(SegmentSeconds), "-hls_list_size", "0",
		"-hls_playlist_type", "event", "-hls_segment_type", "fmp4",
		"-hls_flags", "temp_file+independent_segments", "-start_number", "0")
	if p.Separate && p.AudioIndex >= 0 {
		// The mapped video is output stream v:0 and the audio a:0; %v is
		// each stream's name.
		return append(args, "-hls_fmp4_init_filename", "init_%v.mp4",
			"-var_stream_map", "v:0,agroup:aud,name:video a:0,agroup:aud,name:audio,default:yes",
			"-master_pl_name", "index.m3u8",
			"-hls_segment_filename", dir+"/%v/seg%d.m4s", dir+"/%v/index.m3u8")
	}
	return append(args, "-hls_fmp4_init_filename", "init.mp4",
		"-hls_segment_filename", dir+"/seg%d.m4s", dir+"/index.m3u8")
}

// Progress is what ffmpeg reports about a running conversion about once a
// second.
type Progress struct {
	// Out is how much media has been written, in seconds.
	Out float64
	// At is when the report arrived.
	At time.Time
	// Hardware names the video hardware interface the video is encoded
	// with ("vaapi", "videotoolbox"...); "" when the processor does it or
	// the video is copied.
	Hardware string
}

// ConvertHLS converts the video at a loopback URL from start seconds into an
// HLS playlist in dir, as p says (see hlsArgs), until ffmpeg finishes or ctx
// ends; ending ctx kills the process. progress is called for each report.
// There is no time limit: the caller owns the conversion's lifetime.
//
// Video is encoded on the machine's video hardware when it has some that
// works (see hardware) and p allows it. A conversion that fails there
// before it has made anything is started again on the processor: hardware
// refuses some videos the trial did not, such as sizes it cannot take.
func (t *Tools) ConvertHLS(ctx context.Context, url string, start float64, p Plan, dir string, progress func(Progress)) error {
	if !t.Available() {
		return ErrUnavailable
	}
	if !p.CopyVideo && !p.Software {
		if hw := t.hardware(); hw != nil {
			made, err := t.runHLS(ctx, hlsArgs(url, start, p, dir, *hw), hw.name, progress)
			if err == nil || made || ctx.Err() != nil {
				return err
			}
			t.hwFailures.Add(1)
		}
	}
	_, err := t.runHLS(ctx, hlsArgs(url, start, p, dir, x264), "", progress)
	return err
}

// runHLS runs one ffmpeg conversion and reports whether it made any video
// before it ended.
func (t *Tools) runHLS(ctx context.Context, args []string, hardware string, progress func(Progress)) (made bool, err error) {
	cmd := exec.CommandContext(ctx, t.ffmpeg, args...)
	cmd.WaitDelay = 5 * time.Second
	stderr := &limitedBuffer{max: 4 << 10}
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("ffmpeg: %w", err)
	}
	readProgress(out, func(p Progress) {
		made = made || p.Out > 0
		p.Hardware = hardware
		if progress != nil {
			progress(p)
		}
	})
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return made, fmt.Errorf("ffmpeg: %w", ctx.Err())
		}
		return made, fmt.Errorf("ffmpeg: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return made, nil
}

// readProgress reads ffmpeg's -progress output until it ends.
func readProgress(r io.Reader, progress func(Progress)) {
	sc := bufio.NewScanner(r)
	var p Progress
	for sc.Scan() {
		key, value, _ := strings.Cut(sc.Text(), "=")
		switch key {
		case "out_time_us":
			if us, err := strconv.ParseInt(value, 10, 64); err == nil && us >= 0 {
				p.Out = float64(us) / 1e6
			}
		case "progress":
			p.At = time.Now()
			if progress != nil {
				progress(p)
			}
		}
	}
	io.Copy(io.Discard, r)
}

// limitedBuffer keeps the first max bytes written to it.
type limitedBuffer struct {
	max int
	buf []byte
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - len(b.buf); room > 0 {
		b.buf = append(b.buf, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return string(b.buf) }

// Keyframe returns the time, in seconds from the file's start, of the video
// keyframe at or before at in the video at a loopback URL: where a
// conversion that copies the video really starts.
func (t *Tools) Keyframe(ctx context.Context, url string, at float64) (float64, error) {
	if !t.Available() {
		return 0, ErrUnavailable
	}
	out, err := t.run(ctx, t.probe, keyframeTimeout, t.ffprobe,
		"-v", "error", "-protocol_whitelist", loopbackProtocols, "-format_whitelist", videoFormats,
		"-read_intervals", strconv.FormatFloat(at, 'f', 3, 64)+"%+#1", "-select_streams", "v:0",
		"-show_entries", "packet=pts_time,flags:format=start_time", "-print_format", "json", url)
	if err != nil {
		return 0, err
	}
	var res struct {
		Packets []struct {
			PTS   string `json:"pts_time"`
			Flags string `json:"flags"`
		} `json:"packets"`
		Format struct {
			Start string `json:"start_time"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return 0, fmt.Errorf("read ffprobe output: %w", err)
	}
	if len(res.Packets) == 0 || !strings.HasPrefix(res.Packets[0].Flags, "K") {
		return 0, errors.New("no keyframe found")
	}
	pts, err := strconv.ParseFloat(res.Packets[0].PTS, 64)
	if err != nil {
		return 0, fmt.Errorf("keyframe time: %w", err)
	}
	k := pts - parseFloat(res.Format.Start)
	if k < 0 || k > at+0.001 {
		return 0, fmt.Errorf("keyframe at %.3f s is not at or before %.3f s", k, at)
	}
	return k, nil
}
