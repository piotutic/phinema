// Whether a file plays directly or through a conversion session: media info's
// verdict, the browser's own answer for the codecs, the audio track and the
// quality chosen.

import type { AudioStream, MediaInfo, Quality } from "../../shared/api/playback";

/** What the player loads: the file itself, or a conversion of it. */
export type Target =
  | { kind: "direct" }
  /** audio: a stream index, or null for the file's default track. */
  | { kind: "session"; audio: number | null; quality: Quality };

export const qualities: { value: Quality; label: string; height: number }[] = [
  { value: "original", label: "Original", height: 0 },
  { value: "1080p", label: "1080p", height: 1080 },
  { value: "720p", label: "720p", height: 720 },
  { value: "480p", label: "480p", height: 480 },
];

export const qualityHeight = (q: Quality) => qualities.find((o) => o.value === q)?.height ?? 0;

/** The qualities worth offering: Original and those at or below the source's height. */
export function qualityChoices(m: MediaInfo | null): typeof qualities {
  const h = m?.video?.height ?? 0;
  return qualities.filter((o) => o.height === 0 || (h > 0 && o.height <= h));
}

/** The track a browser plays: the first marked default, else the first. */
export function defaultAudio(m: MediaInfo | null): AudioStream | null {
  return m?.audio.find((a) => a.default) ?? m?.audio[0] ?? null;
}

// Codec strings for canPlayType, by ffprobe codec name.
const videoCodecs: Record<string, string> = {
  h264: "avc1.640028", hevc: "hvc1.1.6.L120.90", vp8: "vp8", vp9: "vp09.00.40.08", av1: "av01.0.08M.08",
};
const audioCodecs: Record<string, string> = {
  aac: "mp4a.40.2", mp3: "mp4a.69", opus: "opus", flac: "flac", vorbis: "vorbis", ac3: "ac-3", eac3: "ec-3",
};

/** The browser's answer for one codec in any container it knows; null when it is not asked. */
function browserPlays(v: HTMLVideoElement, codec: string | undefined, kind: "video" | "audio"): boolean | null {
  if (!codec) return null;
  return ["mp4", "webm"].some((c) => v.canPlayType(`${kind}/${c}; codecs="${codec}"`) !== "");
}

// What a session may copy instead of converting, as the server names it,
// with the fragmented MP4 type to ask the browser about. Video is asked per
// bit depth, at a level that covers 4K.
const copyTypes: [string, string][] = [
  ["hevc:8", 'video/mp4; codecs="hvc1.1.6.L153.B0"'],
  ["hevc:10", 'video/mp4; codecs="hvc1.2.4.L153.B0"'],
  ["av1:8", 'video/mp4; codecs="av01.0.12M.08"'],
  ["av1:10", 'video/mp4; codecs="av01.0.12M.10"'],
  ["ac3", 'audio/mp4; codecs="ac-3"'],
  ["eac3", 'audio/mp4; codecs="ec-3"'],
  ["opus", 'audio/mp4; codecs="opus"'],
  ["flac", 'audio/mp4; codecs="flac"'],
  ["mp3", 'audio/mp4; codecs="mp3"'],
];

/**
 * What this browser decodes in a session beyond H.264 and AAC. `native` says
 * the element plays HLS itself (Safari); elsewhere the answer that counts is
 * Media Source's, which is where hls.js puts the segments.
 */
export function sessionCodecs(v: HTMLVideoElement, native: boolean): string[] {
  const plays = (type: string) => {
    try {
      if (native) return v.canPlayType(type) === "probably";
      return typeof MediaSource !== "undefined" && MediaSource.isTypeSupported(type);
    } catch {
      return false;
    }
  };
  return copyTypes.filter(([, type]) => plays(type)).map(([name]) => name);
}

/** Safari switches the tracks of a directly played file itself. */
export function nativeAudioSwitching(v: HTMLVideoElement): boolean {
  return "audioTracks" in v;
}

/**
 * Plays directly when media info does not rule it out, the browser does not
 * say no to its codecs, the audio track is the default one (or the browser
 * switches tracks itself) and the quality asks for no smaller picture.
 * Without conversion, or without media info, everything plays directly.
 */
export function chooseTarget(
  v: HTMLVideoElement,
  m: MediaInfo | null,
  conversion: boolean,
  audio: number | null,
  quality: Quality,
): Target {
  const session: Target = { kind: "session", audio, quality };
  if (!conversion || !m) return { kind: "direct" };
  const h = qualityHeight(quality);
  if (h > 0 && m.video && m.video.height > h) return session;
  const track = defaultAudio(m);
  if (audio !== null && audio !== track?.index && !nativeAudioSwitching(v)) return session;
  if (m.direct.verdict === "no") return session;
  const chosen = m.audio.find((a) => a.index === audio) ?? track;
  if (browserPlays(v, videoCodecs[m.video?.codec ?? ""], "video") === false) return session;
  if (browserPlays(v, audioCodecs[chosen?.codec ?? ""], "audio") === false) return session;
  return { kind: "direct" };
}

export function sameTarget(a: Target, b: Target): boolean {
  if (a.kind !== b.kind) return false;
  return a.kind === "direct" || (b.kind === "session" && a.audio === b.audio && a.quality === b.quality);
}
