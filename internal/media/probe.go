// Package media inspects and converts video files with ffprobe and ffmpeg:
// what streams a file has, whether a browser can play them, which subtitle
// files belong to it, and conversions to WebVTT, JPEG and HLS.
package media

import (
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"
)

// Info is what ffprobe reports about a video file, reduced to what a player
// needs.
type Info struct {
	// Container is a short name: "mp4", "mov", "mkv", "webm", "avi", "ts",
	// "wmv", "flv", "mpeg", "ogg", or ffprobe's own name for anything else.
	Container string
	// Duration is in seconds; 0 when unknown.
	Duration float64
	// Bitrate is the overall bit rate in bits per second; 0 when unknown.
	Bitrate int64
	// Video is the main video stream; nil when there is none.
	Video     *Video
	Audio     []Audio
	Subtitles []Subtitle
}

// Video describes a video stream.
type Video struct {
	Index       int
	Codec       string
	Profile     string
	Width       int
	Height      int
	FrameRate   float64
	BitDepth    int
	PixelFormat string
	// HDR is "HDR10", "HLG" or "Dolby Vision", or "" for SDR.
	HDR string
}

// Audio describes an audio stream.
type Audio struct {
	Index         int
	Codec         string
	Profile       string
	Channels      int
	ChannelLayout string
	// Language is a BCP 47 tag such as "en" or "pt-BR", or "" when unknown.
	Language string
	Title    string
	Default  bool
}

// Subtitle kinds.
const (
	// Text subtitles can be converted to WebVTT.
	Text = "text"
	// image subtitles are pictures (PGS, VobSub, DVB) and cannot be.
	image = "image"
	// unknown is a codec this package does not know.
	unknown = "unknown"
)

// Subtitle describes an embedded subtitle stream.
type Subtitle struct {
	Index           int
	Codec           string
	Language        string
	Title           string
	Default         bool
	Forced          bool
	HearingImpaired bool
	// Kind is Text, "image" or "unknown".
	Kind string
}

// probeOutput is the part of `ffprobe -show_format -show_streams
// -print_format json` that Parse reads.
type probeOutput struct {
	Streams []struct {
		Index         int               `json:"index"`
		CodecName     string            `json:"codec_name"`
		CodecType     string            `json:"codec_type"`
		Profile       string            `json:"profile"`
		Width         int               `json:"width"`
		Height        int               `json:"height"`
		PixFmt        string            `json:"pix_fmt"`
		BitsPerRaw    string            `json:"bits_per_raw_sample"`
		AvgFrameRate  string            `json:"avg_frame_rate"`
		RFrameRate    string            `json:"r_frame_rate"`
		ColorTransfer string            `json:"color_transfer"`
		Channels      int               `json:"channels"`
		ChannelLayout string            `json:"channel_layout"`
		Disposition   map[string]int    `json:"disposition"`
		Tags          map[string]string `json:"tags"`
		SideData      []struct {
			Type string `json:"side_data_type"`
		} `json:"side_data_list"`
	} `json:"streams"`
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
		BitRate    string `json:"bit_rate"`
	} `json:"format"`
}

// Parse reads ffprobe's JSON output. fileName is the video's file name,
// which tells containers that share a demuxer apart (mp4 and mov, mkv and
// webm).
func Parse(data []byte, fileName string) (Info, error) {
	var out probeOutput
	if err := json.Unmarshal(data, &out); err != nil {
		return Info{}, fmt.Errorf("read ffprobe output: %w", err)
	}
	if out.Format.FormatName == "" {
		return Info{}, fmt.Errorf("ffprobe found no container format")
	}
	info := Info{
		Container: container(out.Format.FormatName, fileName),
		Duration:  parseFloat(out.Format.Duration),
		Bitrate:   int64(parseFloat(out.Format.BitRate)),
	}
	for _, s := range out.Streams {
		disp := func(k string) bool { return s.Disposition[k] == 1 }
		switch s.CodecType {
		case "video":
			// Cover art is a video stream too.
			if info.Video != nil || disp("attached_pic") {
				continue
			}
			info.Video = &Video{
				Index: s.Index, Codec: s.CodecName, Profile: s.Profile,
				Width: s.Width, Height: s.Height, PixelFormat: s.PixFmt,
				FrameRate: frameRate(s.AvgFrameRate, s.RFrameRate),
				BitDepth:  bitDepth(s.BitsPerRaw, s.PixFmt),
			}
			var dovi bool
			for _, sd := range s.SideData {
				dovi = dovi || strings.Contains(strings.ToLower(sd.Type), "dovi")
			}
			switch {
			case dovi:
				info.Video.HDR = "Dolby Vision"
			case s.ColorTransfer == "smpte2084":
				info.Video.HDR = "HDR10"
			case s.ColorTransfer == "arib-std-b67":
				info.Video.HDR = "HLG"
			}
		case "audio":
			info.Audio = append(info.Audio, Audio{
				Index: s.Index, Codec: s.CodecName, Profile: s.Profile,
				Channels: s.Channels, ChannelLayout: s.ChannelLayout,
				Language: language(tag(s.Tags, "language")), Title: tag(s.Tags, "title"),
				Default: disp("default"),
			})
		case "subtitle":
			info.Subtitles = append(info.Subtitles, Subtitle{
				Index: s.Index, Codec: s.CodecName,
				Language: language(tag(s.Tags, "language")), Title: tag(s.Tags, "title"),
				Default: disp("default"), Forced: disp("forced"), HearingImpaired: disp("hearing_impaired"),
				Kind: subtitleKind(s.CodecName),
			})
		}
	}
	return info, nil
}

// subtitleKind says whether a subtitle codec is Text, "image" or "unknown".
func subtitleKind(codec string) string {
	switch codec {
	case "subrip", "srt", "ass", "ssa", "webvtt", "mov_text", "text", "subviewer", "subviewer1",
		"microdvd", "sami", "realtext", "jacosub", "mpl2", "pjs", "vplayer", "stl", "eia_608":
		return Text
	case "hdmv_pgs_subtitle", "dvd_subtitle", "dvb_subtitle", "xsub":
		return image
	}
	return unknown
}

func container(formatName, fileName string) string {
	ext := strings.ToLower(path.Ext(fileName))
	names := strings.Split(formatName, ",")
	has := func(n string) bool {
		for _, x := range names {
			if x == n {
				return true
			}
		}
		return false
	}
	switch {
	case has("mp4"):
		if ext == ".mov" {
			return "mov"
		}
		return "mp4"
	case has("matroska"):
		if ext == ".webm" {
			return "webm"
		}
		return "mkv"
	case has("mpegts"):
		return "ts"
	case has("asf"):
		return "wmv"
	case has("mpeg"):
		return "mpeg"
	}
	return names[0]
}

// tag reads a stream tag; Matroska files may carry them in upper case.
func tag(tags map[string]string, key string) string {
	if v, ok := tags[key]; ok {
		return strings.TrimSpace(v)
	}
	return strings.TrimSpace(tags[strings.ToUpper(key)])
}

func parseFloat(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0
	}
	return f
}

// frameRate reads a rate such as "24000/1001", preferring the average.
func frameRate(rates ...string) float64 {
	for _, r := range rates {
		num, den, ok := strings.Cut(r, "/")
		n, d := parseFloat(num), parseFloat(den)
		if ok && n > 0 && d > 0 {
			return float64(int(n/d*1000+0.5)) / 1000
		}
	}
	return 0
}

// bitDepth reads the bits per sample, falling back to the pixel format's
// name (yuv420p10le is 10-bit).
func bitDepth(raw, pixFmt string) int {
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		return n
	}
	switch {
	case pixFmt == "":
		return 0
	case strings.Contains(pixFmt, "p10"), strings.Contains(pixFmt, "10le"), strings.Contains(pixFmt, "10be"):
		return 10
	case strings.Contains(pixFmt, "p12"), strings.Contains(pixFmt, "12le"), strings.Contains(pixFmt, "12be"):
		return 12
	}
	return 8
}
