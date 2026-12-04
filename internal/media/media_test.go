package media

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func parseFixture(t *testing.T, name, fileName string) Info {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	info, err := Parse(data, fileName)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestParseHEVCWithImageSubtitles(t *testing.T) {
	info := parseFixture(t, "hevc-hdr10-ac3-pgs.json", "Movie.2019.2160p.mkv")
	if info.Container != "mkv" || info.Duration != 6730.432 || info.Bitrate != 69476891 {
		t.Errorf("format: %+v", info)
	}
	wantVideo := Video{Index: 0, Codec: "hevc", Profile: "Main 10", Width: 3840, Height: 2160,
		FrameRate: 23.976, BitDepth: 10, PixelFormat: "yuv420p10le", HDR: "HDR10"}
	if info.Video == nil || *info.Video != wantVideo {
		t.Errorf("video = %+v, want %+v (cover art must not replace it)", info.Video, wantVideo)
	}
	wantAudio := []Audio{
		{Index: 1, Codec: "eac3", Channels: 6, ChannelLayout: "5.1(side)", Language: "en", Title: "Surround 5.1", Default: true},
		{Index: 2, Codec: "dts", Profile: "DTS-HD MA", Channels: 8, ChannelLayout: "7.1", Language: "de"},
		{Index: 3, Codec: "aac", Profile: "LC", Channels: 2, ChannelLayout: "stereo", Language: "en", Title: "Commentary"},
	}
	if !reflect.DeepEqual(info.Audio, wantAudio) {
		t.Errorf("audio = %+v", info.Audio)
	}
	wantSubs := []Subtitle{
		{Index: 4, Codec: "hdmv_pgs_subtitle", Language: "en", Kind: image},
		{Index: 5, Codec: "subrip", Language: "de", Title: "Forced", Default: true, Forced: true, Kind: Text},
		{Index: 6, Codec: "ass", HearingImpaired: true, Kind: Text},
	}
	if !reflect.DeepEqual(info.Subtitles, wantSubs) {
		t.Errorf("subtitles = %+v", info.Subtitles)
	}

	d := DirectPlay(info)
	if d.Verdict != no || len(d.Reasons) != 3 {
		t.Fatalf("direct = %+v, want no with reasons for MKV, HEVC and E-AC-3", d)
	}
	for i, want := range []string{"Matroska", "HEVC", "Dolby Digital"} {
		if !strings.Contains(d.Reasons[i], want) {
			t.Errorf("reason %d = %q, want it to mention %s", i, d.Reasons[i], want)
		}
	}
	if h := AudioHint(info.Audio[1]); h.Verdict != no || !strings.Contains(h.Reason, "DTS") {
		t.Errorf("DTS hint = %+v", h)
	}
	if h := AudioHint(info.Audio[2]); h.Verdict != yes || h.Reason != "" {
		t.Errorf("AAC hint = %+v", h)
	}
}

func TestParseMP4(t *testing.T) {
	info := parseFixture(t, "h264-aac-mp4.json", "Show.S01E01.mp4")
	if info.Container != "mp4" || info.Video.BitDepth != 8 || info.Video.HDR != "" || info.Video.FrameRate != 25 {
		t.Errorf("info = %+v, video %+v", info, info.Video)
	}
	if len(info.Subtitles) != 1 || info.Subtitles[0].Kind != Text || info.Subtitles[0].Language != "fr" {
		t.Errorf("subtitles = %+v", info.Subtitles)
	}
	if d := DirectPlay(info); d.Verdict != yes || len(d.Reasons) != 0 {
		t.Errorf("direct = %+v, want yes", d)
	}
	if info := parseFixture(t, "h264-aac-mp4.json", "Clip.MOV"); info.Container != "mov" {
		t.Errorf("container of a .mov = %q", info.Container)
	}
}

func TestParseOddFile(t *testing.T) {
	info := parseFixture(t, "dovi-h264-hi10-avi.json", "old.avi")
	if info.Container != "avi" || info.Duration != 0 || info.Bitrate != 0 {
		t.Errorf("format = %+v", info)
	}
	v := info.Video
	if v.HDR != "Dolby Vision" || v.BitDepth != 10 || v.FrameRate != 29.97 {
		t.Errorf("video = %+v", v)
	}
	// No track is marked default, so the first one plays.
	if a := info.defaultAudio(); a == nil || a.Codec != "mp3" {
		t.Errorf("default audio = %+v", a)
	}
	d := DirectPlay(info)
	if d.Verdict != no || len(d.Reasons) != 2 || !strings.Contains(d.Reasons[0], "AVI") || !strings.Contains(d.Reasons[1], "High 10") {
		t.Errorf("direct = %+v", d)
	}
	if _, err := Parse([]byte(`{"streams":[]}`), "x.mkv"); err == nil {
		t.Error("output without a format was accepted")
	}
	if _, err := Parse([]byte(`nonsense`), "x.mkv"); err == nil {
		t.Error("garbage was accepted")
	}
}

func TestHints(t *testing.T) {
	cases := []struct {
		hint Hint
		want string
	}{
		{containerHint("webm"), yes},
		{containerHint("mkv"), maybe},
		{containerHint("ts"), no},
		{VideoHint(Video{Codec: "h264", Profile: "High", BitDepth: 8}), yes},
		{VideoHint(Video{Codec: "h264", Profile: "High 4:4:4 Predictive"}), no},
		{VideoHint(Video{Codec: "vp9", BitDepth: 10}), yes},
		{VideoHint(Video{Codec: "av1"}), maybe},
		{VideoHint(Video{Codec: "mpeg4"}), no},
		{AudioHint(Audio{Codec: "opus"}), yes},
		{AudioHint(Audio{Codec: "vorbis"}), maybe},
		{AudioHint(Audio{Codec: "ac3"}), no},
		{AudioHint(Audio{Codec: "truehd"}), no},
		{AudioHint(Audio{Codec: "pcm_s16le"}), no},
	}
	for i, c := range cases {
		if c.hint.Verdict != c.want || (c.want != yes) != (c.hint.Reason != "") {
			t.Errorf("case %d: %+v, want %s", i, c.hint, c.want)
		}
	}
	// The worst part decides; a "maybe" does not hide a "no".
	d := DirectPlay(Info{Container: "mkv", Video: &Video{Codec: "h264"}, Audio: []Audio{{Codec: "ac3"}}})
	if d.Verdict != no || len(d.Reasons) != 2 {
		t.Errorf("mkv with AC-3: %+v", d)
	}
}

func TestLanguage(t *testing.T) {
	for in, want := range map[string]string{
		"eng": "en", "EN": "en", "fre": "fr", "fra": "fr", "ger": "de", "pt-br": "pt-BR", "pt_BR": "pt-BR",
		"pob": "pt-BR", "und": "", "": "", "tam": "tam", "english": "en", "x1": "", "toolong": "",
	} {
		if got := language(in); got != want {
			t.Errorf("Language(%q) = %q, want %q", in, got, want)
		}
	}
	if knownLanguage("tam") != "" || knownLanguage("Name") != "" {
		t.Error("file-name words must be known languages")
	}
}

func files(paths ...string) []File {
	var out []File
	for i, p := range paths {
		ext := strings.ToLower(filepath.Ext(p))
		out = append(out, File{Index: i, Path: p, Video: ext == ".mkv" || ext == ".mp4"})
	}
	return out
}

func TestSidecars(t *testing.T) {
	season := files(
		"Show.S01E01.mkv",                      // 0
		"Show.S01E02.mkv",                      // 1
		"Show.S01E01.en.srt",                   // 2
		"Show.S01E01.pt-BR.forced.srt",         // 3
		"show.s01e01.SDH.vtt",                  // 4: any case
		"Show.S01E02.de.srt",                   // 5: the other episode's
		"Show.S01E01.nfo",                      // 6
		"Subs/Show.S01E01.fre.ass",             // 7
		"Subs/Show.S01E01/2_English.srt",       // 8
		"Subs/Show.S01E01/3_Spanish (SDH).ssa", // 9
		"Subs/English.srt",                     // 10: two videos here, so whose?
		"Extras/Show.S01E01.en.srt",            // 11: not a subtitles folder
		"Show.S01E011.en.srt",                  // 12: a different name that starts alike
	)
	got := Sidecars("Show.S01E01.mkv", season)
	want := []Sidecar{
		{FileIndex: 4, Path: "show.s01e01.SDH.vtt", Format: "vtt", HearingImpaired: true, Title: "show.s01e01.SDH"},
		{FileIndex: 2, Path: "Show.S01E01.en.srt", Format: "srt", Language: "en", Title: "Show.S01E01.en"},
		{FileIndex: 8, Path: "Subs/Show.S01E01/2_English.srt", Format: "srt", Language: "en", Title: "2_English"},
		{FileIndex: 9, Path: "Subs/Show.S01E01/3_Spanish (SDH).ssa", Format: "ass", Language: "es", HearingImpaired: true, Title: "3_Spanish (SDH)"},
		{FileIndex: 7, Path: "Subs/Show.S01E01.fre.ass", Format: "ass", Language: "fr", Title: "Show.S01E01.fre"},
		{FileIndex: 3, Path: "Show.S01E01.pt-BR.forced.srt", Format: "srt", Language: "pt-BR", Forced: true, Title: "Show.S01E01.pt-BR.forced"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("season pack:\n got  %+v\n want %+v", got, want)
	}

	// A movie alone in its folder owns any subtitle there and in Subs.
	movie := files(
		"Movie (2010)/Movie.2010.1080p.mp4",
		"Movie (2010)/Subs/English.srt",
		"Movie (2010)/Subs/It.Follows.srt", // "It" is not a language here
		"Movie (2010)/movie-eng.srt",
		"Movie (2010)/Subs/Spanish.forced.srt",
	)
	got = Sidecars("Movie (2010)/Movie.2010.1080p.mp4", movie)
	langs := map[int]string{}
	for _, s := range got {
		langs[s.FileIndex] = s.Language
	}
	if !reflect.DeepEqual(langs, map[int]string{1: "en", 2: "", 3: "en", 4: "es"}) {
		t.Errorf("movie: %+v", got)
	}

	// A single-file torrent has no sidecars.
	if got := Sidecars("Movie.mkv", files("Movie.mkv")); len(got) != 0 {
		t.Errorf("single file: %+v", got)
	}
}

func TestWithoutTools(t *testing.T) {
	tools := NewTools("", "")
	if tools.Available() {
		t.Fatal("tools without programs report available")
	}
	ctx := context.Background()
	if _, err := tools.Probe(ctx, "http://127.0.0.1:1/x"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("probe: %v", err)
	}
	out := filepath.Join(t.TempDir(), "x.vtt")
	if err := tools.ConvertSubtitle(ctx, "in.srt", "srt", "", out); !errors.Is(err, ErrUnavailable) {
		t.Errorf("convert: %v", err)
	}
	if err := tools.Frame(ctx, "http://127.0.0.1:1/x", 1, 320, out); !errors.Is(err, ErrUnavailable) {
		t.Errorf("frame: %v", err)
	}
	if _, err := tools.Extract(ctx, "http://127.0.0.1:1/x", 0, 0, map[int]string{2: out}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("extract: %v", err)
	}
	if tools.ThumbnailsAvailable() {
		t.Error("tools without ffmpeg report thumbnails available")
	}
	if err := tools.Thumbnail(ctx, "http://127.0.0.1:1/x", 1, out); !errors.Is(err, ErrUnavailable) {
		t.Errorf("thumbnail: %v", err)
	}

	// Thumbnails need only ffmpeg; everything else needs ffprobe too.
	half := NewTools("/no/ffmpeg", "")
	if half.Available() || !half.ThumbnailsAvailable() {
		t.Errorf("ffmpeg alone: available %v, thumbnails %v", half.Available(), half.ThumbnailsAvailable())
	}
	if err := half.Frame(ctx, "http://127.0.0.1:1/x", 1, 320, out); !errors.Is(err, ErrUnavailable) {
		t.Errorf("frame with ffmpeg alone: %v", err)
	}
	if _, err := half.Keyframe(ctx, "http://127.0.0.1:1/x", 1); !errors.Is(err, ErrUnavailable) {
		t.Errorf("keyframe with ffmpeg alone: %v", err)
	}
}

// realTools returns tools for the installed programs, or skips the test.
func realTools(t *testing.T) *Tools {
	t.Helper()
	ffmpeg, err1 := exec.LookPath("ffmpeg")
	ffprobe, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		t.Skip("ffmpeg or ffprobe not installed")
	}
	return NewTools(ffmpeg, ffprobe)
}

// TestToolsEndToEnd probes, extracts from and grabs a frame of a synthetic
// video served over HTTP, and converts a Windows-1252 subtitle file.
func TestToolsEndToEnd(t *testing.T) {
	tools := realTools(t)
	dir := t.TempDir()
	srt := filepath.Join(dir, "in.srt")
	if err := os.WriteFile(srt, []byte("1\n00:00:01,000 --> 00:00:02,000\nCaf\xe9 au lait\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(dir, "v.mkv")
	out, err := exec.Command(tools.ffmpeg, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=duration=4:size=160x90:rate=10",
		"-f", "lavfi", "-i", "sine=duration=4", "-sub_charenc", "CP1252", "-i", srt,
		"-map", "0", "-map", "1", "-map", "2", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-c:s", "srt",
		"-metadata:s:s:0", "language=fre", "-y", video).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg could not make a test video: %v: %s", err, out)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, video)
	}))
	defer ts.Close()
	ctx := context.Background()

	raw, err := tools.Probe(ctx, ts.URL+"/stream")
	if err != nil {
		t.Fatal(err)
	}
	info, err := Parse(raw, "v.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if info.Container != "mkv" || info.Video.Codec != "h264" || len(info.Audio) != 1 ||
		len(info.Subtitles) != 1 || info.Subtitles[0].Language != "fr" || info.Duration < 3.9 {
		t.Fatalf("probe: %+v", info)
	}

	vtt := filepath.Join(dir, "e2.vtt")
	x, err := tools.Extract(ctx, ts.URL+"/stream", 0, 0, map[int]string{2: vtt})
	if err != nil {
		t.Fatal(err)
	}
	if <-x.Done(); x.Err() != nil {
		t.Fatal(x.Err())
	}
	if got, _ := os.ReadFile(vtt); !strings.HasPrefix(string(got), "WEBVTT") || !strings.Contains(string(got), "Café au lait") {
		t.Errorf("extracted: %q", got)
	}

	converted := filepath.Join(dir, "s.vtt")
	if err := tools.ConvertSubtitle(ctx, srt, "srt", "CP1252", converted); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(converted); !strings.Contains(string(got), "00:01.000 --> 00:02.000\nCafé au lait") {
		t.Errorf("converted: %q", got)
	}
	if _, err := os.Stat(converted + ".tmp"); !os.IsNotExist(err) {
		t.Error("temporary file left behind")
	}

	jpg := filepath.Join(dir, "f.jpg")
	if err := tools.Frame(ctx, ts.URL+"/stream", 2, 120, jpg); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(jpg); len(got) < 100 || got[0] != 0xFF || got[1] != 0xD8 {
		t.Errorf("frame is not a JPEG: %d bytes", len(got))
	}
	thumb := filepath.Join(dir, "thumb.jpg")
	if err := tools.Thumbnail(ctx, ts.URL+"/stream", 2, thumb); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(thumb); len(got) < 100 || got[0] != 0xFF || got[1] != 0xD8 {
		t.Errorf("thumbnail is not a JPEG: %d bytes", len(got))
	}
	if _, err := os.Stat(thumb + ".tmp.jpg"); !os.IsNotExist(err) {
		t.Error("temporary thumbnail left behind")
	}

	// A file that only pretends to be a video is refused, not followed.
	playlist := filepath.Join(dir, "v.mkv")
	if err := os.WriteFile(playlist, []byte("#EXTM3U\n#EXTINF:1,\n"+ts.URL+"/other.ts\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.Probe(ctx, ts.URL+"/stream"); err == nil {
		t.Error("a playlist was probed as a video")
	}
	if err := tools.Frame(ctx, ts.URL+"/stream", 0, 120, jpg+"2"); err == nil {
		t.Error("a frame was read from a playlist")
	}
	if _, err := os.Stat(jpg + "2.tmp"); !os.IsNotExist(err) {
		t.Error("temporary file left behind after a failure")
	}
}

// makeVideo writes a two-second synthetic video without sound to path, in
// the container its extension names, with ffmpeg's default codec for it
// unless args name one. A build of ffmpeg without that encoder skips the
// test rather than failing it.
func makeVideo(t *testing.T, tools *Tools, path string, args ...string) {
	t.Helper()
	all := append([]string{"-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=duration=2:size=160x90:rate=10", "-an"}, args...)
	if out, err := exec.Command(tools.ffmpeg, append(all, "-y", path)...).CombinedOutput(); err != nil {
		if s := string(out); strings.Contains(s, "Unknown encoder") || strings.Contains(s, "Automatic encoder selection failed") {
			t.Skipf("this ffmpeg cannot encode %s: %s", filepath.Base(path), out)
		}
		t.Fatalf("ffmpeg could not make %s: %v: %s", filepath.Base(path), err, out)
	}
}

// isJPEG reports whether the file at path holds a JPEG image.
func isJPEG(path string) bool {
	got, _ := os.ReadFile(path)
	return len(got) > 100 && got[0] == 0xFF && got[1] == 0xD8
}

// TestThumbnailContainers makes a thumbnail of a real video in each
// container the format whitelist allows.
func TestThumbnailContainers(t *testing.T) {
	tools := realTools(t)
	for _, c := range []struct {
		file string
		args []string
	}{
		{"v.mp4", []string{"-pix_fmt", "yuv420p"}},
		{"v.mov", []string{"-pix_fmt", "yuv420p"}},
		{"v.3gp", []string{"-c:v", "mpeg4"}},
		{"v.mkv", []string{"-pix_fmt", "yuv420p"}},
		{"v.webm", []string{"-c:v", "libvpx", "-b:v", "200k"}},
		{"v.avi", nil},
		{"v.ts", nil},
		{"v.mpg", []string{"-r", "25"}},
		{"v.wmv", nil},
		{"v.flv", nil},
		{"v.ogv", nil},
	} {
		t.Run(c.file, func(t *testing.T) {
			dir := t.TempDir()
			video := filepath.Join(dir, c.file)
			makeVideo(t, tools, video, c.args...)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.ServeFile(w, r, video)
			}))
			defer ts.Close()
			thumb := filepath.Join(dir, "thumb.jpg")
			if err := tools.Thumbnail(context.Background(), ts.URL+"/stream", 1, thumb); err != nil {
				t.Fatal(err)
			}
			if !isJPEG(thumb) {
				t.Error("thumbnail is not a JPEG")
			}
		})
	}
}

// TestThumbnailRefusesPlaylists checks that a file which only claims to be a
// video, but is a playlist or a list of other inputs, gets no thumbnail. The
// input it names is a real video that ffmpeg would otherwise read.
func TestThumbnailRefusesPlaylists(t *testing.T) {
	tools := realTools(t)
	videos := t.TempDir()
	makeVideo(t, tools, filepath.Join(videos, "elsewhere.ts"))
	makeVideo(t, tools, filepath.Join(videos, "elsewhere.mkv"), "-c:v", "mjpeg")
	for _, c := range []struct {
		name, mime, content string
	}{
		{"playlist", "application/vnd.apple.mpegurl", "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nelsewhere.ts\n#EXT-X-ENDLIST\n"},
		{"concat script", "", "ffconcat version 1.0\nfile elsewhere.mkv\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			fake := filepath.Join(dir, "fake.mkv")
			if err := os.WriteFile(fake, []byte(c.content), 0o644); err != nil {
				t.Fatal(err)
			}
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/stream" {
					http.ServeFile(w, r, filepath.Join(videos, filepath.Base(r.URL.Path)))
					return
				}
				if c.mime != "" {
					w.Header().Set("Content-Type", c.mime)
				}
				http.ServeFile(w, r, fake)
			}))
			defer ts.Close()
			thumb := filepath.Join(dir, "thumb.jpg")
			if err := tools.Thumbnail(context.Background(), ts.URL+"/stream", 1, thumb); err == nil {
				t.Error("a thumbnail was made from another input than the video")
			}
			if _, err := os.Stat(thumb); !os.IsNotExist(err) {
				t.Error("thumbnail written")
			}
			if _, err := os.Stat(thumb + ".tmp.jpg"); !os.IsNotExist(err) {
				t.Error("temporary thumbnail left behind")
			}
		})
	}
}

// TestThumbnailRefusesLocalFiles checks the protocol half of Thumbnail's
// limits on its own: a real video in an allowed container, named by a local
// path rather than a loopback URL, gets no thumbnail.
func TestThumbnailRefusesLocalFiles(t *testing.T) {
	tools := realTools(t)
	dir := t.TempDir()
	video := filepath.Join(dir, "local.mkv")
	makeVideo(t, tools, video, "-pix_fmt", "yuv420p")
	for name, input := range map[string]string{"path": video, "file URL": "file:" + video} {
		t.Run(name, func(t *testing.T) {
			thumb := filepath.Join(t.TempDir(), "thumb.jpg")
			if err := tools.Thumbnail(context.Background(), input, 1, thumb); err == nil {
				t.Error("a thumbnail was made from a local file")
			}
			if _, err := os.Stat(thumb); !os.IsNotExist(err) {
				t.Error("thumbnail written")
			}
			if _, err := os.Stat(thumb + ".tmp.jpg"); !os.IsNotExist(err) {
				t.Error("temporary thumbnail left behind")
			}
		})
	}
}
