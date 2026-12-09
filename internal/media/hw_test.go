package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHardwareFor(t *testing.T) {
	names := func(list []encoder) string {
		var out []string
		for _, e := range list {
			out = append(out, e.name)
		}
		return strings.Join(out, " ")
	}
	tests := []struct {
		goos    string
		devices []string
		want    string
	}{
		{"darwin", nil, "videotoolbox"},
		{"linux", nil, "nvenc qsv"},
		{"linux", []string{"/dev/dri/renderD128", "/dev/dri/renderD129"}, "nvenc qsv vaapi vaapi"},
		{"windows", nil, "nvenc qsv amf"},
	}
	for _, tt := range tests {
		if got := names(hardwareFor(tt.goos, tt.devices)); got != tt.want {
			t.Errorf("%s with %d devices: %q, want %q", tt.goos, len(tt.devices), got, tt.want)
		}
	}
}

// Each encoder's arguments, as a conversion to 720p passes them.
func TestHardwareArgs(t *testing.T) {
	url := "http://127.0.0.1:1/stream/abc/0"
	plan := Plan{VideoIndex: 0, Height: 720, AudioIndex: -1, sourceHeight: 1080}
	byName := map[string]encoder{}
	for _, e := range append(hardwareFor("linux", []string{"/dev/dri/renderD128"}), append(hardwareFor("darwin", nil), hardwareFor("windows", nil)...)...) {
		byName[e.name] = e
	}
	tests := []struct {
		name string
		want []string
	}{
		{"vaapi", []string{"-vaapi_device /dev/dri/renderD128 -ss 5.000 -i " + url,
			"-vf scale=-2:720,format=nv12,hwupload -c:v h264_vaapi -b:v 4M -maxrate 4M"}},
		{"qsv", []string{"-vf scale=-2:720,format=nv12 -c:v h264_qsv -b:v 4M", "-forced_idr 1"}},
		{"nvenc", []string{"-vf scale=-2:720,format=yuv420p -c:v h264_nvenc -b:v 4M", "-forced-idr 1"}},
		{"amf", []string{"-c:v h264_amf -b:v 4M", "-forced_idr 1"}},
		{"videotoolbox", []string{"-hwaccel videotoolbox -ss 5.000 -i " + url, "-vf scale=-2:720,format=nv12 -c:v h264_videotoolbox"}},
	}
	for _, tt := range tests {
		e, ok := byName[tt.name]
		if !ok {
			t.Errorf("no encoder %q", tt.name)
			continue
		}
		joined := strings.Join(hlsArgs(url, 5, plan, "/tmp/s", e), " ")
		for _, want := range append(tt.want, "-force_key_frames expr:gte(t,n_forced*4)", "-profile:v high") {
			if !strings.Contains(joined, want) {
				t.Errorf("%s: args lack %q: %s", tt.name, want, joined)
			}
		}
	}
}

// convertSample converts a short synthetic video with tools and returns the
// hardware named in the last progress report and the playlist.
func convertSample(t *testing.T, tools *Tools, p Plan) (hardware, playlist string) {
	t.Helper()
	dir := t.TempDir()
	video := filepath.Join(dir, "v.mkv")
	out, err := exec.Command(tools.ffmpeg, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=duration=9:size=640x360:rate=24",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-y", video).CombinedOutput()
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
	err = tools.ConvertHLS(context.Background(), ts.URL, 0, p, outDir, func(pr Progress) { hardware = pr.Hardware })
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(outDir, "index.m3u8"))
	if err != nil {
		t.Fatal(err)
	}
	return hardware, string(data)
}

// A conversion the hardware encoder refuses is done on the processor, and
// after a few of those the hardware is left alone.
func TestConvertFallsBackToSoftware(t *testing.T) {
	tools := realTools(t)
	tools.hwSet, tools.hw = true, &encoder{name: "broken", format: "format=nv12", codec: vbr("h264_no_such_encoder")}
	plan := Plan{VideoIndex: 0, AudioIndex: -1, Height: 240, sourceHeight: 360}
	for i := 1; i <= maxHardwareFailures; i++ {
		hardware, playlist := convertSample(t, tools, plan)
		if hardware != "" || !strings.Contains(playlist, "seg0.m4s") || !strings.Contains(playlist, "#EXT-X-ENDLIST") {
			t.Fatalf("attempt %d: hardware %q, playlist:\n%s", i, hardware, playlist)
		}
		if got := int(tools.hwFailures.Load()); got != i {
			t.Fatalf("attempt %d: %d failures counted", i, got)
		}
	}
	if tools.hardware() != nil {
		t.Error("the hardware encoder is still used after failing every time")
	}
}

// Where this machine has a hardware encoder, a conversion on it makes
// segments of the usual length; Software keeps it off.
func TestConvertOnHardware(t *testing.T) {
	tools := realTools(t)
	hw := tools.hardware()
	if hw == nil {
		t.Skip("no working hardware encoder here")
	}
	plan := Plan{VideoIndex: 0, AudioIndex: -1, Height: 240, sourceHeight: 360}
	hardware, playlist := convertSample(t, tools, plan)
	if hardware != hw.name {
		t.Errorf("encoded with %q, want %q", hardware, hw.name)
	}
	// Nine seconds in segments of four: a keyframe was forced at 4 and 8.
	if n := strings.Count(playlist, "#EXTINF:4.0"); n != 2 || !strings.Contains(playlist, "seg2.m4s") {
		t.Errorf("segments are not cut every %d seconds:\n%s", SegmentSeconds, playlist)
	}
	plan.Software = true
	if hardware, _ := convertSample(t, tools, plan); hardware != "" {
		t.Errorf("Software set, yet encoded with %q", hardware)
	}
}
