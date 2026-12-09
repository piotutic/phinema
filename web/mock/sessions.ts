// Conversion sessions behind the mock API, as states only: a session starts,
// is ready after a moment and then makes video three times faster than real
// time, up to a minute and a half ahead, as the server's throttle allows.
// There are no segments (the mock has no ffmpeg), so the playlist and its
// files answer 404 and the player shows its "keeps stopping" failure.

import { randomBytes } from "node:crypto";
import type { ConversionSession, MediaInfo, Quality } from "../src/shared/api/playback";

const STARTUP_MS = 1200;
const SPEED = 3;
const AHEAD_S = 90;
const MAX_SESSIONS = 2;

const heights: Record<Quality, number> = { original: 0, "1080p": 1080, "720p": 720, "480p": 480 };

type Entry = { session: ConversionSession; createdAt: number; duration: number };

export type StartBody = { start?: unknown; audio?: unknown; quality?: unknown; replace?: unknown };

export class MockSessions {
  private all = new Map<string, Entry>();

  /** Starts a session, or returns the status and error the server would. */
  start(itemId: number, media: MediaInfo, body: StartBody): ConversionSession | { status: number; error: string } {
    const start = typeof body.start === "number" ? body.start : 0;
    const quality = (typeof body.quality === "string" ? body.quality : "original") as Quality;
    if (start < 0) return { status: 400, error: "start must not be negative" };
    if (!(quality in heights)) return { status: 400, error: `unknown quality "${quality}"` };
    const audio = typeof body.audio === "number"
      ? media.audio.find((a) => a.index === body.audio)
      : media.audio.find((a) => a.default) ?? media.audio[0];
    if (typeof body.audio === "number" && !audio) return { status: 400, error: `the file has no audio stream ${body.audio}` };
    if (typeof body.replace === "string") this.end(body.replace);
    if (this.all.size >= MAX_SESSIONS) {
      return { status: 503, error: `${this.all.size} videos are already converting, the most allowed; stop one or raise the limit in Settings` };
    }

    const v = media.video;
    const copyVideo = quality === "original" && v?.codec === "h264" && v.direct.verdict === "yes";
    const h = heights[quality];
    const id = randomBytes(16).toString("hex");
    // Copied video starts at the keyframe before: the mock's are 2 s apart.
    const from = copyVideo ? Math.floor(start / 2) * 2 : start;
    const session: ConversionSession = {
      id, itemId, playlistUrl: `/api/sessions/${id}/index.m3u8`, start: from,
      video: copyVideo ? "copy" : "transcode",
      audio: !audio ? "none" : audio.codec === "aac" ? "copy" : "transcode",
      height: !copyVideo && h > 0 && (v?.height ?? 0) > h ? h : null,
      hardware: null,
      state: "starting", ready: false, from, to: from, slow: null, error: null,
    };
    this.all.set(id, { session, createdAt: Date.now(), duration: media.duration ?? 0 });
    return session;
  }

  /** A session as it stands now. */
  get(id: string): ConversionSession | null {
    const e = this.all.get(id);
    if (!e) return null;
    const s = e.session;
    const elapsed = (Date.now() - e.createdAt - STARTUP_MS) / 1000;
    if (elapsed < 0) return s;
    const end = e.duration > 0 ? e.duration : Infinity;
    const to = Math.min(end, s.start + AHEAD_S, s.start + elapsed * SPEED);
    return { ...s, ready: true, to, state: to >= end ? "done" : "running" };
  }

  end(id: string): boolean {
    return this.all.delete(id);
  }
}
