// Typed wrappers for the playback endpoints: media info, subtitles,
// conversion sessions, stats and seek previews.

import { enc, json, jsonBody, request } from "./client";

/** Whether a browser can play something as it is: "maybe" depends on the browser. */
export type Verdict = "yes" | "maybe" | "no";
export type Hint = { verdict: Verdict; reason: string | null };

export type VideoStream = {
  index: number;
  codec: string;
  profile: string;
  width: number;
  height: number;
  frameRate: number;
  bitDepth: number;
  pixelFormat: string;
  hdr: string | null;
  direct: Hint;
};

export type AudioStream = {
  index: number;
  codec: string;
  profile: string;
  channels: number;
  channelLayout: string;
  /** BCP 47, such as "en" or "pt-BR". */
  language: string | null;
  title: string;
  default: boolean;
  direct: Hint;
};

export type SubtitleTrack = {
  /** "e<stream index>" for embedded tracks, "s<file index>" for subtitle files. */
  id: string;
  source: "embedded" | "file";
  codec: string;
  kind: "text" | "image" | "unknown";
  /** Can become WebVTT. */
  supported: boolean;
  /** Can be fetched now; embedded text tracks are extracted as they are fetched. */
  ready: boolean;
  language: string | null;
  title: string;
  default: boolean;
  forced: boolean;
  hearingImpaired: boolean;
  url: string | null;
};

export type Extraction = {
  state: "none" | "running" | "ready" | "failed";
  /** 0 to 1: how far into the file the running extraction has read. */
  progress: number;
  error: string | null;
};

/** Where the player is and what it has of a track being extracted. */
export type SubtitleCursor = { at: number; run: string; from: number; player: string };

/** A subtitle track, whole, or the cues extracted since a cursor. */
export type SubtitlePart = {
  text: string;
  complete: boolean;
  /** The cursor to send next. */
  run: string;
  next: number;
  /** Seconds into the file extraction has read. */
  reached: number;
  /** "queued" behind other extractions, "running", or "done": read to the end. */
  state: string;
};

/** GET /api/items/{id}/media. Durations in seconds. */
export type MediaInfo = {
  container: string;
  duration: number | null;
  bitrate: number | null;
  video: VideoStream | null;
  audio: AudioStream[];
  subtitles: SubtitleTrack[];
  direct: { verdict: Verdict; reasons: string[] };
  /** Null when the file has no embedded text subtitles. */
  subtitleExtraction: Extraction | null;
  /** Spacing of seek preview frames in seconds. */
  previewInterval: number;
};

/** Picture quality: the file's own, or converted to at most that many lines. */
export type Quality = "original" | "1080p" | "720p" | "480p";

/**
 * A conversion session: the file from `start` on, as HLS. Times are in
 * seconds of the file; the session's own time 0 is at `start`.
 */
export type ConversionSession = {
  id: string;
  itemId: number;
  playlistUrl: string;
  /** Where the output begins; for copied video, the keyframe at or before the time asked for. */
  start: number;
  video: "copy" | "transcode";
  audio: "copy" | "transcode" | "none";
  /** The height a transcode is capped to; null keeps the source's. */
  height: number | null;
  /** The server's video hardware a transcode runs on, such as "vaapi"; null on its processor. */
  hardware: string | null;
  state: "starting" | "running" | "done" | "failed";
  /** The playlist lists a segment: playback can start. */
  ready: boolean;
  /** What can be played without a new session: deleted before, not made yet after. */
  from: number;
  to: number;
  /** Why it cannot keep up with playback, if it cannot. */
  slow: "download" | "conversion" | null;
  error: string | null;
};

/**
 * POST /api/items/{id}/sessions. null audio is the file's default track.
 * `plays` is what this browser decodes beyond H.264 and AAC ("hevc:10",
 * "eac3"): the server copies such streams instead of converting them.
 * `native` is true when the video element plays HLS itself (Apple's player),
 * which is stricter than hls.js: it refuses picture and sound in the same fMP4
 * segments, so the session serves them as separate streams, and it gives up
 * on a growing playlist that stops changing, so a held session keeps adding to
 * it.
 */
export type SessionRequest = {
  start: number; audio: number | null; quality: Quality; plays: string[]; replace: string | null; native: boolean;
};

/** GET /api/items/{id}/stats. Rates in bytes per second. */
export type ItemStats = {
  loaded: boolean;
  peers: number;
  seeders: number;
  downloadRate: number;
  uploadRate: number;
  size: number;
  completed: number;
  /** Downloaded parts of the file as [start, end] fractions of its size. */
  ranges: [number, number][];
};

export const api = {
  /** Probes the file the first time, which can take a while. */
  media: (id: number) => json<MediaInfo>(`/api/items/${id}/media`),

  /**
   * A subtitle track's WebVTT. An embedded track not extracted whole yet is
   * asked for with the playback position and the last answer's cursor, and
   * comes in parts (see getSubtitle in the server).
   */
  subtitlePart: async (url: string, cursor: SubtitleCursor | null): Promise<SubtitlePart> => {
    let path = url;
    if (cursor) {
      const q = new URLSearchParams({ at: cursor.at.toFixed(1), player: cursor.player });
      if (cursor.run) {
        q.set("run", cursor.run);
        q.set("from", String(cursor.from));
      }
      path += `?${q}`;
    }
    const res = await request(path);
    const h = res.headers;
    return {
      text: await res.text(),
      complete: h.get("X-Subtitles") !== "partial",
      run: h.get("X-Subtitles-Run") ?? "",
      next: Number(h.get("X-Subtitles-Next") ?? 0),
      reached: Number(h.get("X-Subtitles-Reached") ?? 0),
      state: h.get("X-Subtitles-State") ?? "",
    };
  },

  stats: (id: number) => json<ItemStats>(`/api/items/${id}/stats`),

  /** Starts converting an item from a time; `replace` ends the player's previous session. */
  startSession: (id: number, req: SessionRequest, signal?: AbortSignal) =>
    json<ConversionSession>(`/api/items/${id}/sessions`, { method: "POST", ...jsonBody(req), signal }),

  /** A session's state; asking keeps it alive. */
  session: (sid: string, signal?: AbortSignal) => json<ConversionSession>(`/api/sessions/${enc(sid)}`, { signal }),

  /** Ends a session; `keepalive` lets the request outlive the page. */
  endSession: async (sid: string, keepalive = false) => {
    await request(`/api/sessions/${enc(sid)}`, { method: "DELETE", keepalive });
  },
};

/** A seek preview frame; `t` is rounded down to its interval so the browser can cache it. */
export function previewUrl(id: number, t: number, interval: number): string {
  const step = interval > 0 ? interval : 10;
  return `/api/items/${id}/preview?t=${Math.floor(Math.max(0, t) / step) * step}`;
}
