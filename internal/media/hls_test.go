package media

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPlanConversion(t *testing.T) {
	h264 := Video{Index: 0, Codec: "h264", Profile: "High", Height: 1080, BitDepth: 8, PixelFormat: "yuv420p"}
	hi10 := Video{Index: 0, Codec: "h264", Profile: "High 10", Height: 1080, BitDepth: 10, PixelFormat: "yuv420p10le"}
	h264_444 := Video{Index: 0, Codec: "h264", Profile: "High 4:4:4 Predictive", Height: 1080, BitDepth: 8, PixelFormat: "yuv444p"}
	hevc := Video{Index: 0, Codec: "hevc", Profile: "Main 10", Height: 2160, BitDepth: 10}
	dovi := Video{Index: 0, Codec: "hevc", Profile: "Main 10", Height: 2160, BitDepth: 10, PixelFormat: "yuv420p10le", HDR: "Dolby Vision"}
	hevc422 := Video{Index: 0, Codec: "hevc", Profile: "Rext", Height: 1080, BitDepth: 10, PixelFormat: "yuv422p10le"}
	av1 := Video{Index: 0, Codec: "av1", Profile: "Main", Height: 1080, PixelFormat: "yuv420p"}
	asp := Video{Index: 0, Codec: "mpeg4", Profile: "Advanced Simple Profile", Height: 480, BitDepth: 8, PixelFormat: "yuv420p"}
	aac := Audio{Index: 1, Codec: "aac", Channels: 2}
	ac3 := Audio{Index: 1, Codec: "ac3", Channels: 6}
	flac := Audio{Index: 1, Codec: "flac", Channels: 2}
	dts := Audio{Index: 2, Codec: "dts", Channels: 8, Default: true}
	aac2 := Audio{Index: 2, Codec: "aac", Channels: 2}

	tests := []struct {
		name    string
		video   Video
		audio   []Audio
		track   int
		quality string
		plays   []string
		want    Plan
	}{
		{"H.264 and AAC are both copied", h264, []Audio{aac}, -1, original, nil,
			Plan{CopyVideo: true, AudioIndex: 1, CopyAudio: true}},
		{"AC-3 is transcoded, the video copied", h264, []Audio{ac3}, -1, original, nil,
			Plan{CopyVideo: true, AudioIndex: 1}},
		{"a lower quality transcodes H.264 too", h264, []Audio{aac}, -1, q720, nil,
			Plan{Height: 720, AudioIndex: 1, CopyAudio: true}},
		{"a quality at the source's height does not scale", h264, []Audio{aac}, -1, q1080, nil,
			Plan{AudioIndex: 1, CopyAudio: true}},
		{"10-bit H.264 is transcoded", hi10, []Audio{aac}, -1, original, nil,
			Plan{AudioIndex: 1, CopyAudio: true}},
		{"4:4:4 H.264 is transcoded", h264_444, []Audio{aac}, -1, original, nil,
			Plan{AudioIndex: 1, CopyAudio: true}},
		{"HEVC is transcoded to the chosen height", hevc, []Audio{ac3}, -1, q1080, nil,
			Plan{Height: 1080, AudioIndex: 1}},
		{"MPEG-4 ASP and AC-3 are both transcoded", asp, []Audio{ac3}, -1, original, nil,
			Plan{AudioIndex: 1}},
		{"a quality above the source keeps its height", asp, []Audio{ac3}, -1, q720, nil,
			Plan{AudioIndex: 1}},
		{"the default track is the one marked default", h264, []Audio{aac, dts}, -1, original, nil,
			Plan{CopyVideo: true, AudioIndex: 2}},
		{"a chosen AAC track is copied", h264, []Audio{ac3, aac2}, 2, original, nil,
			Plan{CopyVideo: true, AudioIndex: 2, CopyAudio: true}},
		{"no audio", h264, nil, -1, original, nil,
			Plan{CopyVideo: true, AudioIndex: -1}},
		{"HEVC the browser decodes is copied, as hvc1", hevc, []Audio{ac3}, -1, original, []string{"hevc:10"},
			Plan{CopyVideo: true, AudioIndex: 1, videoTag: "hvc1"}},
		{"not at another bit depth than it decodes", hevc, []Audio{aac}, -1, original, []string{"hevc:8", "av1:10"},
			Plan{AudioIndex: 1, CopyAudio: true}},
		{"nor at a lower quality", hevc, []Audio{aac}, -1, q1080, []string{"hevc:10"},
			Plan{Height: 1080, AudioIndex: 1, CopyAudio: true}},
		{"nor Dolby Vision", dovi, []Audio{aac}, -1, original, []string{"hevc:10"},
			Plan{AudioIndex: 1, CopyAudio: true}},
		{"nor 4:2:2", hevc422, []Audio{aac}, -1, original, []string{"hevc:10"},
			Plan{AudioIndex: 1, CopyAudio: true}},
		{"AV1 is copied under its own name", av1, []Audio{aac}, -1, original, []string{"av1:8"},
			Plan{CopyVideo: true, AudioIndex: 1, CopyAudio: true}},
		{"what the browser says of MPEG-4 ASP changes nothing", asp, []Audio{aac}, -1, original, []string{"mpeg4:8"},
			Plan{AudioIndex: 1, CopyAudio: true}},
		{"audio the browser decodes is copied", h264, []Audio{ac3}, -1, original, []string{"ac3"},
			Plan{CopyVideo: true, AudioIndex: 1, CopyAudio: true}},
		{"FLAC with the muxer's leave", h264, []Audio{flac}, -1, original, []string{"flac"},
			Plan{CopyVideo: true, AudioIndex: 1, CopyAudio: true, experimental: true}},
		{"DTS never is", h264, []Audio{dts}, -1, original, []string{"dts"},
			Plan{CopyVideo: true, AudioIndex: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := PlanConversion(Info{Video: &tt.video, Audio: tt.audio}, tt.track, tt.quality, tt.plays)
			if err != nil {
				t.Fatal(err)
			}
			tt.want.sourceHeight = tt.video.Height
			if got != tt.want {
				t.Errorf("plan = %+v, want %+v", got, tt.want)
			}
		})
	}

	for _, bad := range []struct {
		info    Info
		track   int
		quality string
	}{
		{Info{Video: &h264, Audio: []Audio{aac}}, 5, original},
		{Info{Video: &h264, Audio: []Audio{aac}}, -1, "4k"},
		{Info{Audio: []Audio{aac}}, -1, original},
	} {
		if _, err := PlanConversion(bad.info, bad.track, bad.quality, nil); err == nil {
			t.Errorf("PlanConversion(%+v, %d, %q) succeeded", bad.info, bad.track, bad.quality)
		}
	}
}

func TestHLSArgs(t *testing.T) {
	url := "http://127.0.0.1:1/stream/abc/0?session=s"
	args := hlsArgs(url, 12.5, Plan{VideoIndex: 0, Height: 720, AudioIndex: 2, sourceHeight: 1080}, "/tmp/s", x264)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-ss 12.500 -i " + url,
		"-map 0:0 -map 0:2",
		"-vf scale=-2:720,format=yuv420p -c:v libx264",
		"-maxrate 4M",
		"-c:a aac -b:a 160k -ac 2",
		"-protocol_whitelist http,tcp",
		"-hls_segment_type fmp4",
		"-hls_segment_filename /tmp/s/seg%d.m4s /tmp/s/index.m3u8",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args lack %q: %s", want, joined)
		}
	}
	tagged := strings.Join(hlsArgs(url, 0, Plan{CopyVideo: true, AudioIndex: 1, CopyAudio: true, videoTag: "hvc1", experimental: true}, "/tmp/s", x264), " ")
	if !strings.Contains(tagged, "-c:v copy -tag:v hvc1") || !strings.Contains(tagged, "-c:a copy -strict experimental") {
		t.Errorf("a copy of HEVC and FLAC: %s", tagged)
	}
	copied := hlsArgs(url, 0, Plan{CopyVideo: true, AudioIndex: -1}, "/tmp/s", hardwareFor("linux", []string{"/dev/dri/renderD128"})[2])
	// A copy has nothing for an encoder's device to do.
	if slices.Contains(copied, "-ss") || slices.Contains(copied, "-c:a") || !slices.Contains(copied, "copy") || slices.Contains(copied, "-vaapi_device") {
		t.Errorf("copy from the start: %v", copied)
	}

	// Apple's player: picture and sound as separate streams under a
	// multivariant playlist.
	separate := strings.Join(hlsArgs(url, 0, Plan{CopyVideo: true, AudioIndex: 1, CopyAudio: true, Separate: true}, "/tmp/s", x264), " ")
	for _, want := range []string{
		"-hls_fmp4_init_filename init_%v.mp4",
		"-var_stream_map v:0,agroup:aud,name:video a:0,agroup:aud,name:audio,default:yes",
		"-master_pl_name index.m3u8",
		"-hls_segment_filename /tmp/s/%v/seg%d.m4s /tmp/s/%v/index.m3u8",
	} {
		if !strings.Contains(separate, want) {
			t.Errorf("separate streams lack %q: %s", want, separate)
		}
	}
	// Without sound there is nothing to separate.
	silent := Plan{CopyVideo: true, AudioIndex: -1}
	loud := silent
	loud.Separate = true
	if a, b := hlsArgs(url, 0, silent, "/tmp/s", x264), hlsArgs(url, 0, loud, "/tmp/s", x264); !slices.Equal(a, b) {
		t.Errorf("separate without audio:\n%v\nwant\n%v", b, a)
	}
}

// A conversion into separate streams gives a multivariant playlist that
// names both, and each stream's init file holds no media of its own.
func TestConvertSeparateStreams(t *testing.T) {
	tools := realTools(t)
	dir := t.TempDir()
	video := filepath.Join(dir, "v.mkv")
	out, err := exec.Command(tools.ffmpeg, "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=duration=9:size=320x180:rate=24", "-f", "lavfi", "-i", "sine=duration=9",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-g", "48", "-c:a", "aac", "-y", video).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg could not make a test video: %v: %s", err, out)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, video)
	}))
	defer ts.Close()
	outDir := filepath.Join(dir, "out")
	if err := os.Mkdir(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	plan := Plan{CopyVideo: true, AudioIndex: 1, CopyAudio: true, Separate: true}
	if err := tools.ConvertHLS(context.Background(), ts.URL, 0, plan, outDir, func(Progress) {}); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	top := string(read("index.m3u8"))
	for _, want := range []string{"#EXT-X-STREAM-INF", "\nvideo/index.m3u8", `URI="audio/index.m3u8"`, `CODECS="avc1.`} {
		if !strings.Contains(top, want) {
			t.Errorf("multivariant playlist lacks %q:\n%s", want, top)
		}
	}
	for _, stream := range []string{"video", "audio"} {
		list := string(read(stream + "/index.m3u8"))
		if !strings.Contains(list, "\nseg0.m4s\n") || !strings.Contains(list, "#EXT-X-ENDLIST") {
			t.Errorf("%s playlist:\n%s", stream, list)
		}
		if n := countBoxes(read(stream+"/init_"+stream+".mp4"), "moof"); n != 0 {
			t.Errorf("%s init file holds %d fragments", stream, n)
		}
		if n := countBoxes(read(stream+"/seg0.m4s"), "moof"); n == 0 {
			t.Errorf("%s/seg0.m4s holds no fragment", stream)
		}
	}
}

// countBoxes counts the top-level MP4 boxes of the given type in data.
func countBoxes(data []byte, kind string) int {
	n := 0
	for len(data) >= 8 {
		size := int(binary.BigEndian.Uint32(data))
		if string(data[4:8]) == kind {
			n++
		}
		if size < 8 || size > len(data) {
			break
		}
		data = data[size:]
	}
	return n
}
