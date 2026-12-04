package media

import (
	"fmt"
	"strings"
)

// Verdicts on whether a browser can play something as it is.
const (
	yes   = "yes"
	maybe = "maybe"
	no    = "no"
)

// Hint is a verdict on direct playback with the reason for it; Reason is
// empty when the verdict is "yes".
type Hint struct {
	// Verdict is "yes", "maybe" or "no".
	Verdict string
	Reason  string
}

// Direct is the overall verdict for a file: the worst of its container, its
// video and its default audio track, with the reasons of those that are not
// "yes".
type Direct struct {
	Verdict string
	Reasons []string
}

// DirectPlay judges whether a browser can be expected to play the file as it
// is, through a plain <video> element. The rules describe current desktop
// and mobile browsers in general; a particular browser may do better.
func DirectPlay(info Info) Direct {
	hints := []Hint{containerHint(info.Container)}
	if info.Video != nil {
		hints = append(hints, VideoHint(*info.Video))
	}
	if a := info.defaultAudio(); a != nil {
		hints = append(hints, AudioHint(*a))
	}
	d := Direct{Verdict: yes, Reasons: []string{}}
	for _, h := range hints {
		if h.Verdict == yes {
			continue
		}
		d.Reasons = append(d.Reasons, h.Reason)
		if h.Verdict == no || d.Verdict == yes {
			d.Verdict = h.Verdict
		}
	}
	return d
}

// defaultAudio is the track a browser plays: the first marked default, or
// else the first. It is nil when there is no audio.
func (i Info) defaultAudio() *Audio {
	for k := range i.Audio {
		if i.Audio[k].Default {
			return &i.Audio[k]
		}
	}
	if len(i.Audio) > 0 {
		return &i.Audio[0]
	}
	return nil
}

// containerHint judges a container (see Info.Container).
func containerHint(c string) Hint {
	switch c {
	case "mp4", "webm":
		return Hint{Verdict: yes}
	case "mov":
		return Hint{maybe, "QuickTime files play when their codecs are MP4 codecs, which most are"}
	case "mkv":
		return Hint{maybe, "Matroska (MKV) plays in Chromium-based browsers and recent Firefox, not in Safari"}
	case "ogg":
		return Hint{maybe, "Ogg plays in Chromium-based browsers and Firefox, not in Safari"}
	}
	return Hint{no, fmt.Sprintf("browsers do not play the %s container", strings.ToUpper(c))}
}

// VideoHint judges a video stream.
func VideoHint(v Video) Hint {
	switch v.Codec {
	case "h264":
		if v.BitDepth > 8 || strings.Contains(v.Profile, "10") || strings.Contains(v.Profile, "4:2:2") ||
			strings.Contains(v.Profile, "4:4:4") {
			return Hint{no, "H.264 with more than 8 bits or full chroma (" + v.Profile + ") is not supported by browsers"}
		}
		return Hint{Verdict: yes}
	case "vp8", "vp9":
		return Hint{Verdict: yes}
	case "av1":
		return Hint{maybe, "AV1 needs a recent browser, and Safari needs hardware AV1 support"}
	case "hevc":
		return Hint{no, "HEVC (H.265) plays only in Safari and in some browsers with hardware decoding"}
	}
	return Hint{no, fmt.Sprintf("browsers do not play %s video", codecName(v.Codec))}
}

// AudioHint judges an audio stream.
func AudioHint(a Audio) Hint {
	switch a.Codec {
	case "aac", "mp3", "opus", "flac":
		return Hint{Verdict: yes}
	case "vorbis":
		return Hint{maybe, "Vorbis audio does not play in older Safari"}
	case "ac3", "eac3":
		return Hint{no, "Dolby Digital audio (" + codecName(a.Codec) + ") plays only in Safari and Edge on some systems"}
	}
	return Hint{no, fmt.Sprintf("browsers do not play %s audio", codecName(a.Codec))}
}

// codecName is a readable name for an ffprobe codec name.
func codecName(codec string) string {
	switch codec {
	case "mpeg4":
		return "MPEG-4 Part 2 (DivX/Xvid)"
	case "mpeg2video":
		return "MPEG-2"
	case "mpeg1video":
		return "MPEG-1"
	case "vc1":
		return "VC-1"
	case "wmv1", "wmv2", "wmv3":
		return "Windows Media"
	case "msmpeg4v2", "msmpeg4v3":
		return "Microsoft MPEG-4"
	case "ac3":
		return "AC-3"
	case "eac3":
		return "E-AC-3"
	case "dts":
		return "DTS"
	case "truehd", "mlp":
		return "Dolby TrueHD"
	case "":
		return "unknown"
	}
	return strings.ToUpper(codec)
}
