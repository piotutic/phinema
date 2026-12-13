// What the video element plays: the file itself, or a conversion session of
// it as HLS. The Source loads either at a file time, moves between them
// (a seek outside a session, another audio track or quality, a direct play
// that fails), keeps the timeline's offset in step, keeps the session alive
// and ends it when the player goes.

import type Hls from "hls.js";
import { ApiError, errorText } from "../../shared/api/client";
import { api, type ConversionSession } from "../../shared/api/playback";
import { sameTarget, sessionCodecs, type Target } from "./direct";
import { fileTime, timelineChanged, type Timeline } from "./timeline";

export type SourceState = {
  /** What is loaded or loading; null before the first decision. */
  target: Target | null;
  /** The session playing, as last reported. */
  session: ConversionSession | null;
  /** A session is being started (or restarted at a seek). */
  starting: boolean;
  /** Why conversion failed; the player shows it instead of the video. */
  error: string | null;
};

type Options = {
  video: HTMLVideoElement;
  timeline: Timeline;
  itemId: number;
  streamUrl: string;
  /** Whether a failed direct play may turn to conversion. */
  canConvert: () => boolean;
  /** The session to fall back to when a direct play fails. */
  fallback: () => Target;
  onChange: (s: SourceState) => void;
};

const READY_POLL_MS = 400;
const STATUS_POLL_MS = 3000;
/** A session lost again this soon after a restart is given up on. */
const RELOST_MS = 15000;

/** Safari plays HLS itself; elsewhere hls.js feeds Media Source Extensions. */
function nativeHls(v: HTMLVideoElement): boolean {
  return v.canPlayType("application/vnd.apple.mpegurl") !== "" && /Apple/.test(navigator.vendor);
}

export class Source {
  private o: Options;
  private gen = 0;
  private abort: AbortController | null = null;
  private hls: Hls | null = null;
  private session: ConversionSession | null = null;
  /** Settles when the last session request has; sessions start one at a time. */
  private starting: Promise<void> = Promise.resolve();
  private target: Target | null = null;
  private playIntent = true;
  private fellBack = false;
  private poll = 0;
  private lostAt = 0;
  /** Sessions may copy what this browser says it decodes; off once that has failed. */
  private copies = true;
  private destroyed = false;
  private state: SourceState = { target: null, session: null, starting: false, error: null };

  constructor(o: Options) {
    this.o = o;
    o.video.addEventListener("error", this.onError);
    window.addEventListener("pagehide", this.onPageHide);
    o.timeline.seek = (t) => this.seek(t);
  }

  get current(): Target | null {
    return this.target;
  }

  /** A direct play failed, so this file stays converted. */
  get fellBackToConversion(): boolean {
    return this.fellBack;
  }

  /** Loads a target at a file time, playing once it is there if `play`. */
  load(target: Target, at: number, play: boolean): void {
    if (this.destroyed) return;
    const gen = ++this.gen;
    this.abort?.abort();
    this.abort = new AbortController();
    const { video: v, timeline: tl } = this.o;
    window.clearTimeout(this.poll);
    this.detach();
    this.target = target;
    this.playIntent = play;
    tl.pending = at;
    timelineChanged(v);

    if (target.kind === "direct") {
      this.endSession(false);
      tl.offset = 0;
      tl.converted = false;
      this.set({ target, session: null, starting: false, error: null });
      this.whenLoaded(gen, at, play);
      v.src = this.o.streamUrl;
      return;
    }
    this.set({ target, session: null, starting: true, error: null });
    void this.startSession(gen, target, at, play, this.abort.signal);
  }

  /** Loads the current target again where the player is, as after a change of track or quality. */
  switchTo(target: Target): void {
    const v = this.o.video;
    if (this.target && sameTarget(this.target, target)) return;
    const playing = this.o.timeline.pending !== null ? this.playIntent : !v.paused && !v.ended;
    this.load(target, fileTime(v, this.o.timeline), playing);
  }

  /** After a failure: the same target, from where it stopped. */
  retry(): void {
    if (this.target) this.load(this.target, fileTime(this.o.video, this.o.timeline), true);
  }

  /**
   * Within what the session has made (or a direct play), the element seeks;
   * anywhere else a new session starts there.
   */
  seek(t: number): void {
    const { video: v, timeline: tl } = this.o;
    if (!this.target) {
      v.currentTime = t;
      return;
    }
    if (tl.pending !== null) {
      this.load(this.target, t, this.playIntent);
      return;
    }
    if (!tl.converted) {
      v.currentTime = t;
      return;
    }
    const s = this.session;
    const made = v.seekable.length > 0 ? tl.offset + v.seekable.end(v.seekable.length - 1) : 0;
    const from = Math.max(s?.from ?? tl.offset, tl.offset);
    const to = Math.max(s?.to ?? 0, made);
    if (s && t >= from - 0.05 && t <= to) {
      v.currentTime = Math.max(0, t - tl.offset);
      timelineChanged(v);
      return;
    }
    this.load(this.target, t, !v.paused && !v.ended);
  }

  destroy(): void {
    if (this.destroyed) return;
    this.destroyed = true;
    this.gen++;
    this.abort?.abort();
    window.clearTimeout(this.poll);
    this.o.video.removeEventListener("error", this.onError);
    window.removeEventListener("pagehide", this.onPageHide);
    this.o.timeline.seek = null;
    this.o.timeline.pending = null;
    this.detach();
    this.endSession(true);
  }

  private set(next: Partial<SourceState>): void {
    this.state = { ...this.state, ...next };
    if (!this.destroyed) this.o.onChange(this.state);
  }

  /** Drops whatever the element plays: no sound, no requests. */
  private detach(): void {
    const v = this.o.video;
    this.hls?.destroy();
    this.hls = null;
    if (v.hasAttribute("src")) {
      v.pause();
      v.removeAttribute("src");
      v.load();
    }
  }

  /** Ends the last session once any request for one has settled. */
  private endSession(keepalive: boolean): void {
    void this.starting.then(() => {
      const s = this.session;
      if (!s || (!this.destroyed && this.target?.kind === "session")) return;
      this.session = null;
      api.endSession(s.id, keepalive).catch(() => {
        // Gone already; the server ends idle sessions anyway.
      });
    });
  }

  private onPageHide = () => {
    const s = this.session;
    if (s) {
      this.session = null;
      api.endSession(s.id, true).catch(() => undefined);
    }
  };

  /** When the new source has metadata: go to the time asked for, then play. */
  private whenLoaded(gen: number, at: number, play: boolean): void {
    const { video: v, timeline: tl } = this.o;
    const onMeta = () => {
      if (gen !== this.gen) return;
      const into = at - tl.offset;
      if (into > 0.25) v.currentTime = into;
      tl.pending = null;
      timelineChanged(v);
      if (play) {
        v.play().catch(() => {
          // Autoplay can be refused; the play button is right there.
        });
      }
    };
    v.addEventListener("loadedmetadata", onMeta, { once: true });
  }

  private async startSession(gen: number, target: Target & { kind: "session" }, at: number, play: boolean, signal: AbortSignal) {
    const before = this.starting;
    let settle = () => {};
    this.starting = new Promise((r) => (settle = r));
    let s: ConversionSession;
    try {
      await before;
      if (gen !== this.gen) return;
      // Not aborted with the load: a session the server made must be known, to be ended.
      s = await api.startSession(this.o.itemId, {
        start: at, audio: target.audio, quality: target.quality, replace: this.session?.id ?? null,
        plays: this.copies ? sessionCodecs(this.o.video, nativeHls(this.o.video)) : [],
        native: nativeHls(this.o.video),
      });
      this.session = s;
    } catch (err) {
      if (gen === this.gen) this.fail(err);
      return;
    } finally {
      settle();
    }
    if (gen !== this.gen) {
      if (this.destroyed || this.target?.kind !== "session") this.endSession(this.destroyed);
      return;
    }
    try {
      while (!s.ready) {
        if (s.state === "failed") throw new ApiError(s.error ?? "The conversion stopped.");
        await sleep(READY_POLL_MS, signal);
        s = await api.session(s.id, signal);
      }
    } catch (err) {
      if (gen === this.gen && !signal.aborted) this.fail(err);
      return;
    }
    if (gen !== this.gen) return;
    this.session = s;
    await this.attach(gen, s, at, play);
  }

  private async attach(gen: number, s: ConversionSession, at: number, play: boolean) {
    const { video: v, timeline: tl } = this.o;
    tl.offset = s.start;
    tl.converted = true;
    this.set({ session: s, starting: false });
    this.whenLoaded(gen, at, play);
    if (nativeHls(v)) {
      v.src = s.playlistUrl;
    } else {
      let HlsClass: typeof Hls;
      try {
        HlsClass = (await import("hls.js/light")).default;
      } catch (err) {
        if (gen === this.gen) this.fail(err);
        return;
      }
      if (gen !== this.gen) return;
      if (!HlsClass.isSupported()) {
        if (v.canPlayType("application/vnd.apple.mpegurl") !== "") {
          v.src = s.playlistUrl;
        } else {
          this.fail(new ApiError("This browser can't play converted video."));
          return;
        }
      } else {
        const hls = new HlsClass({
          startPosition: 0,
          // A minute and a half in hand: a slow stretch of the download or of
          // the conversion passes without a stall.
          maxBufferLength: 90,
          backBufferLength: 30,
        });
        hls.on(HlsClass.Events.ERROR, (_event, data) => {
          if (data.fatal && gen === this.gen) this.lost();
        });
        hls.loadSource(s.playlistUrl);
        hls.attachMedia(v);
        this.hls = hls;
      }
    }
    this.schedulePoll(gen);
  }

  /** Follows the session: what it has made, why it is slow; asking keeps it alive. */
  private schedulePoll(gen: number): void {
    window.clearTimeout(this.poll);
    this.poll = window.setTimeout(async () => {
      const s = this.session;
      if (gen !== this.gen || !s) return;
      try {
        const next = await api.session(s.id, this.abort?.signal);
        if (gen !== this.gen) return;
        this.session = next;
        this.set({ session: next });
        const t = fileTime(this.o.video, this.o.timeline);
        if (next.state === "failed" && t >= next.to - 1) {
          this.fail(new ApiError(next.error ?? "The conversion stopped."));
          return;
        }
      } catch (err) {
        if (gen !== this.gen) return;
        if (err instanceof ApiError && err.status === 404) {
          this.lost();
          return;
        }
        // Unreachable for a moment; the next poll tries again.
      }
      this.schedulePoll(gen);
    }, STATUS_POLL_MS);
  }

  private onError = () => {
    const v = this.o.video;
    const code = v.error?.code;
    if (!v.error) return; // a source since replaced
    if (this.target?.kind === "session") {
      this.lost();
      return;
    }
    // A file the browser cannot decode after all: convert it from here.
    const undecodable = code === MediaError.MEDIA_ERR_DECODE || code === MediaError.MEDIA_ERR_SRC_NOT_SUPPORTED;
    if (this.target?.kind === "direct" && undecodable && this.o.canConvert()) {
      const tl = this.o.timeline;
      this.fellBack = true;
      this.load(this.o.fallback(), tl.pending ?? v.currentTime, tl.pending !== null ? this.playIntent : true);
    }
  };

  /** The session went away (deleted, idle, a segment gone): start again where the player is. */
  private lost(): void {
    // Already starting again (one failure can be reported twice).
    if (!this.target || this.target.kind !== "session" || this.o.timeline.pending !== null) return;
    const now = performance.now();
    const s = this.session;
    if (this.copies && s && (s.video === "copy" || s.audio === "copy")) {
      // The browser may not decode what it said it does: convert everything
      // but plain H.264 and AAC from here on. Not held against the session.
      this.copies = false;
      this.lostAt = 0;
    } else if (this.lostAt && now - this.lostAt < RELOST_MS) {
      this.fail(new ApiError("The conversion keeps stopping."));
      return;
    } else {
      this.lostAt = now;
    }
    this.session = null;
    const v = this.o.video;
    this.load(this.target, fileTime(v, this.o.timeline), !v.paused && !v.ended);
  }

  private fail(err: unknown): void {
    const { video: v, timeline: tl } = this.o;
    window.clearTimeout(this.poll);
    // Keep the position, for the time shown and for trying again.
    tl.pending = fileTime(v, tl);
    this.detach();
    timelineChanged(v);
    this.set({ starting: false, error: errorText(err) });
  }
}

function sleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const t = window.setTimeout(resolve, ms);
    signal.addEventListener("abort", () => {
      window.clearTimeout(t);
      reject(new DOMException("aborted", "AbortError"));
    }, { once: true });
  });
}
