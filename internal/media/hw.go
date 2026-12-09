package media

import (
	"context"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"time"
)

// encoder is one way of making H.264: libx264 on the processor, or the
// video hardware of the machine through one of ffmpeg's interfaces to it.
type encoder struct {
	// name is what the interface is called ("vaapi"); "" for libx264.
	name string
	// input goes before the input: the device, and decoding on it.
	input []string
	// format ends the filter chain: the pixel format the encoder takes,
	// and the upload to the hardware where frames must be there.
	format string
	// codec selects the encoder and holds it to rate, a bit rate as ffmpeg
	// writes them ("8M").
	codec func(rate string) []string
}

// x264 is the software encoder. Its quality is constant and the rate only
// a cap, so a quiet scene costs little.
var x264 = encoder{format: "format=yuv420p", codec: func(rate string) []string {
	return []string{"-c:v", "libx264", "-preset", "veryfast", "-crf", "22",
		"-maxrate", rate, "-bufsize", rate, "-profile:v", "high"}
}}

// vbr is the rate control every hardware encoder has: aim at the rate, and
// never pass it.
func vbr(codec string, more ...string) func(string) []string {
	return func(rate string) []string {
		return append([]string{"-c:v", codec, "-b:v", rate, "-maxrate", rate, "-bufsize", rate, "-profile:v", "high"}, more...)
	}
}

// hardwareFor lists the hardware encoders worth trying on an operating
// system, best first. devices are the render nodes of the graphics chips
// (Linux). An encoder is used only once a trial has shown it works, so the
// list names what may be there, not what is.
//
// Segments are cut at forced keyframes, which must be IDR frames for a
// segment to play on its own: the encoders that need telling are told.
func hardwareFor(goos string, devices []string) []encoder {
	if goos == "darwin" {
		// VideoToolbox, on every Mac. It decodes too, where it knows the codec.
		return []encoder{{name: "videotoolbox", input: []string{"-hwaccel", "videotoolbox"},
			format: "format=nv12", codec: vbr("h264_videotoolbox")}}
	}
	list := []encoder{
		// Nvidia cards.
		{name: "nvenc", format: "format=yuv420p", codec: vbr("h264_nvenc", "-preset", "p4", "-forced-idr", "1")},
		// Intel graphics through Quick Sync.
		{name: "qsv", format: "format=nv12", codec: vbr("h264_qsv", "-forced_idr", "1")},
	}
	// Intel and AMD graphics on Linux through VA-API, a device at a time.
	for _, dev := range devices {
		list = append(list, encoder{name: "vaapi", input: []string{"-vaapi_device", dev},
			format: "format=nv12,hwupload", codec: vbr("h264_vaapi")})
	}
	if goos == "windows" {
		// AMD graphics on Windows.
		list = append(list, encoder{name: "amf", format: "format=nv12", codec: vbr("h264_amf", "-rc", "vbr_peak", "-forced_idr", "1")})
	}
	return list
}

// videoArgs are the filter and encoder arguments of a transcode with e to
// at most height lines (0 keeps the source's) at rate, with a keyframe at
// every segment boundary.
func (e encoder) videoArgs(height int, rate string) []string {
	filter := e.format
	if height > 0 {
		filter = "scale=-2:" + strconv.Itoa(height) + "," + filter
	}
	args := append([]string{"-vf", filter}, e.codec(rate)...)
	return append(args, "-force_key_frames", "expr:gte(t,n_forced*"+strconv.Itoa(SegmentSeconds)+")")
}

// trialTimeout bounds the trial of one encoder. A working one takes a
// fraction of a second.
const trialTimeout = 10 * time.Second

// maxHardwareFailures is how many conversions may fail on the hardware
// encoder before it is given up for good: a trial passing says the encoder
// works, not that it takes every video.
const maxHardwareFailures = 3

// hardware returns the hardware encoder to convert with, or nil when there
// is none. The first call tries the candidates in turn, each with a second
// of 720p video through the very arguments a conversion uses.
func (t *Tools) hardware() *encoder {
	t.hwOnce.Do(func() {
		if t.hwSet {
			return // a test chose
		}
		devices, _ := filepath.Glob("/dev/dri/renderD*")
		sort.Strings(devices)
		for _, e := range hardwareFor(runtime.GOOS, devices) {
			args := []string{"-nostdin", "-loglevel", "error"}
			args = append(args, e.input...)
			args = append(args, "-f", "lavfi", "-i", "color=c=gray:s=1280x720:r=24", "-frames:v", "24")
			args = append(args, e.videoArgs(480, "1500k")...)
			args = append(args, "-f", "null", "-")
			ctx, cancel := context.WithTimeout(context.Background(), trialTimeout)
			_, err := t.run(ctx, nil, trialTimeout, t.ffmpeg, args...)
			cancel()
			if err == nil {
				t.hw = &e
				return
			}
		}
	})
	if t.hw == nil || t.hwFailures.Load() >= maxHardwareFailures {
		return nil
	}
	return t.hw
}
