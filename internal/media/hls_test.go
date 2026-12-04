package media

import (
	"slices"
	"strings"
	"testing"
)

func TestPlanConversion(t *testing.T) {
	h264 := Video{Index: 0, Codec: "h264", Profile: "High", Height: 1080, BitDepth: 8, PixelFormat: "yuv420p"}
	hi10 := Video{Index: 0, Codec: "h264", Profile: "High 10", Height: 1080, BitDepth: 10, PixelFormat: "yuv420p10le"}
	h264_444 := Video{Index: 0, Codec: "h264", Profile: "High 4:4:4 Predictive", Height: 1080, BitDepth: 8, PixelFormat: "yuv444p"}
	hevc := Video{Index: 0, Codec: "hevc", Profile: "Main 10", Height: 2160, BitDepth: 10}
	asp := Video{Index: 0, Codec: "mpeg4", Profile: "Advanced Simple Profile", Height: 480, BitDepth: 8, PixelFormat: "yuv420p"}
	aac := Audio{Index: 1, Codec: "aac", Channels: 2}
	ac3 := Audio{Index: 1, Codec: "ac3", Channels: 6}
	dts := Audio{Index: 2, Codec: "dts", Channels: 8, Default: true}
	aac2 := Audio{Index: 2, Codec: "aac", Channels: 2}

	tests := []struct {
		name    string
		video   Video
		audio   []Audio
		track   int
		quality string
		want    Plan
	}{
		{"H.264 and AAC are both copied", h264, []Audio{aac}, -1, original,
			Plan{CopyVideo: true, AudioIndex: 1, CopyAudio: true}},
		{"AC-3 is transcoded, the video copied", h264, []Audio{ac3}, -1, original,
			Plan{CopyVideo: true, AudioIndex: 1}},
		{"a lower quality transcodes H.264 too", h264, []Audio{aac}, -1, q720,
			Plan{Height: 720, AudioIndex: 1, CopyAudio: true}},
		{"a quality at the source's height does not scale", h264, []Audio{aac}, -1, q1080,
			Plan{AudioIndex: 1, CopyAudio: true}},
		{"10-bit H.264 is transcoded", hi10, []Audio{aac}, -1, original,
			Plan{AudioIndex: 1, CopyAudio: true}},
		{"4:4:4 H.264 is transcoded", h264_444, []Audio{aac}, -1, original,
			Plan{AudioIndex: 1, CopyAudio: true}},
		{"HEVC is transcoded to the chosen height", hevc, []Audio{ac3}, -1, q1080,
			Plan{Height: 1080, AudioIndex: 1}},
		{"MPEG-4 ASP and AC-3 are both transcoded", asp, []Audio{ac3}, -1, original,
			Plan{AudioIndex: 1}},
		{"a quality above the source keeps its height", asp, []Audio{ac3}, -1, q720,
			Plan{AudioIndex: 1}},
		{"the default track is the one marked default", h264, []Audio{aac, dts}, -1, original,
			Plan{CopyVideo: true, AudioIndex: 2}},
		{"a chosen AAC track is copied", h264, []Audio{ac3, aac2}, 2, original,
			Plan{CopyVideo: true, AudioIndex: 2, CopyAudio: true}},
		{"no audio", h264, nil, -1, original,
			Plan{CopyVideo: true, AudioIndex: -1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := PlanConversion(Info{Video: &tt.video, Audio: tt.audio}, tt.track, tt.quality)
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
		if _, err := PlanConversion(bad.info, bad.track, bad.quality); err == nil {
			t.Errorf("PlanConversion(%+v, %d, %q) succeeded", bad.info, bad.track, bad.quality)
		}
	}
}

func TestHLSArgs(t *testing.T) {
	url := "http://127.0.0.1:1/stream/abc/0?session=s"
	args := hlsArgs(url, 12.5, Plan{VideoIndex: 0, Height: 720, AudioIndex: 2, sourceHeight: 1080}, "/tmp/s")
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
	copied := hlsArgs(url, 0, Plan{CopyVideo: true, AudioIndex: -1}, "/tmp/s")
	if slices.Contains(copied, "-ss") || slices.Contains(copied, "-c:a") || !slices.Contains(copied, "copy") {
		t.Errorf("copy from the start: %v", copied)
	}
}
