// Words for what media info describes: languages, tracks, speeds, and why a
// file will not play here.

import type { AudioStream, ConversionSession, MediaInfo, SubtitleTrack } from "../../shared/api/playback";
import type { Target } from "./direct";

let names: Intl.DisplayNames | null = null;

/** "en" -> "English"; unknown codes come back as they are. */
export function languageName(tag: string | null): string {
  if (!tag) return "";
  try {
    names ??= new Intl.DisplayNames(undefined, { type: "language" });
    return names.of(tag) ?? tag;
  } catch {
    return tag;
  }
}

/** Matches "en" to "en-US" and back. */
export function sameLanguage(a: string | null, b: string): boolean {
  if (!a || !b) return false;
  const base = (t: string) => t.toLowerCase().split("-")[0];
  return a.toLowerCase() === b.toLowerCase() || base(a) === base(b);
}

const codecs: Record<string, string> = {
  aac: "AAC", mp3: "MP3", opus: "Opus", flac: "FLAC", vorbis: "Vorbis", ac3: "Dolby Digital (AC-3)",
  eac3: "Dolby Digital Plus (E-AC-3)", dts: "DTS", truehd: "Dolby TrueHD", pcm_s16le: "PCM",
  h264: "H.264", hevc: "HEVC", vp8: "VP8", vp9: "VP9", av1: "AV1", mpeg4: "MPEG-4",
  subrip: "SRT", webvtt: "WebVTT", ass: "ASS", ssa: "SSA", mov_text: "MP4 text",
  hdmv_pgs_subtitle: "PGS", dvd_subtitle: "VobSub", dvb_subtitle: "DVB",
};

export const codecName = (c: string) => codecs[c] ?? c.toUpperCase();

function channelsText(n: number): string {
  if (n === 1) return "Mono";
  if (n === 2) return "Stereo";
  if (n === 6) return "5.1";
  if (n === 8) return "7.1";
  return n > 0 ? `${n} channels` : "";
}

/** A subtitle track's name, with what tells it apart from others in its language. */
export function subtitleLabel(t: SubtitleTrack, all: SubtitleTrack[]): string {
  const lang = languageName(t.language) || "Unknown language";
  const twins = all.filter((o) => o.language === t.language && o.forced === t.forced && o.hearingImpaired === t.hearingImpaired);
  // A file's title is its file name, which says nothing more than the language.
  const marks = /^(sdh|cc|forced|hearing impaired)$/i;
  const extra = t.source === "embedded" && t.title && t.title.toLowerCase() !== lang.toLowerCase() && !marks.test(t.title.trim()) ? t.title : "";
  if (extra) return `${lang} · ${extra}`;
  if (twins.length > 1) return `${lang} ${twins.indexOf(t) + 1}`;
  return lang;
}

export function audioLabel(a: AudioStream, n: number): string {
  const lang = languageName(a.language) || `Track ${n}`;
  return a.title && a.title.toLowerCase() !== lang.toLowerCase() ? `${lang} · ${a.title}` : lang;
}

export function audioDetail(a: AudioStream): string {
  return [codecName(a.codec), channelsText(a.channels)].filter(Boolean).join(" · ");
}

export function speedLabel(r: number): string {
  return r === 1 ? "Normal" : `${r}×`;
}

const capitalize = (s: string) => (s ? s[0]?.toUpperCase() + s.slice(1) : s);

export type Compatibility =
  | { kind: "ok" }
  /** The picture (or the container) will not play: nothing to watch here. */
  | { kind: "blocked"; reason: string }
  /** The picture plays, the sound does not. */
  | { kind: "silent"; reason: string };

/** What media info expects of this file in a browser. */
export function compatibility(m: MediaInfo | null): Compatibility {
  if (!m || m.direct.verdict !== "no") return { kind: "ok" };
  const audio = m.audio.find((a) => a.default) ?? m.audio[0];
  const video = m.video?.direct;
  const container = m.direct.reasons.find((r) => r.includes("container"));
  if (container) return { kind: "blocked", reason: sentence(container) };
  if (video?.verdict === "no") return { kind: "blocked", reason: sentence(video.reason ?? "") };
  if (audio?.direct.verdict === "no") {
    return { kind: "silent", reason: `This file's audio is ${codecName(audio.codec)}, which browsers generally can't play.` };
  }
  return { kind: "blocked", reason: sentence(m.direct.reasons[0] ?? "") };
}

function sentence(s: string): string {
  const t = capitalize(s.trim());
  return t && !t.endsWith(".") ? `${t}.` : t;
}

export type Failure = { title: string; detail: string };

/** Why the element gave up, in plain words. */
export function describeError(error: MediaError, m: MediaInfo | null): Failure {
  if (error.code === MediaError.MEDIA_ERR_NETWORK) {
    return {
      title: "The stream stopped loading",
      detail: "The connection to the server was interrupted. Go back and play it again, or open it in another player.",
    };
  }
  const c = compatibility(m);
  if (c.kind !== "ok") return { title: "This browser can't play this file", detail: c.reason };
  if (m?.direct.reasons.length) return { title: "This browser can't play this file", detail: sentence(m.direct.reasons.join("; ")) };
  const what = m ? `${codecName(m.video?.codec ?? "")} video in ${m.container.toUpperCase()}` : "this file's format";
  return {
    title: "This browser can't play this file",
    detail: `It does not support ${what}. The file still streams fine to a desktop player.`,
  };
}

/** What the player does with the file, in plain words, for the stats chip. */
export function modeLabel(target: Target | null, s: ConversionSession | null): string | null {
  if (!target) return null;
  if (target.kind === "direct") return "Direct";
  if (!s) return "Converting";
  if (s.video === "transcode") {
    // Where the server's graphics chip does the work, say so: it is how its owner knows.
    const how = s.hardware ? " (hardware)" : "";
    if (s.height) return `Converting video to ${s.height}p${how}`;
    return (s.audio === "transcode" ? "Converting video and audio" : "Converting video") + how;
  }
  return s.audio === "transcode" ? "Converting audio" : "Repackaging";
}
