// The <video> element as React state, and the actions the controls take on
// it, all in the file's own time (see timeline.ts). Key presses that seek are
// gathered for a moment and sent as one seek, so holding an arrow does not
// ask the torrent for every position on the way.

import { useEffect, useMemo, useRef, useState, type RefObject } from "react";
import { loadPref, savePref } from "./prefs";
import { TIMELINE_EVENT, fileBuffered, fileDuration, fileTime, seekFile, type Timeline } from "./timeline";

export type VideoState = {
  paused: boolean;
  ended: boolean;
  /** The position, or where a gathered seek is about to go. */
  time: number;
  duration: number;
  /** What the browser has buffered, in seconds. */
  buffered: [number, number][];
  /** Playback is held up for data (or a seek is under way). */
  stalled: boolean;
  seeking: boolean;
  volume: number;
  muted: boolean;
  rate: number;
  error: MediaError | null;
  hasMetadata: boolean;
  /** Width of the decoded picture; 0 when the browser shows no video. */
  videoWidth: number;
};

export type VideoActions = {
  play: () => void;
  pause: () => void;
  toggle: () => void;
  seekTo: (t: number) => void;
  /** Gathers quick presses into one seek. */
  seekBy: (delta: number) => void;
  setVolume: (v: number) => void;
  setMuted: (m: boolean) => void;
  setRate: (r: number) => void;
};

const SEEK_GATHER_MS = 380;

export const speeds = [0.5, 0.75, 1, 1.25, 1.5, 1.75, 2];

function snapshot(v: HTMLVideoElement, tl: Timeline, pending: number | null): VideoState {
  const switching = tl.pending !== null;
  return {
    paused: v.paused,
    ended: v.ended,
    time: pending ?? fileTime(v, tl),
    duration: fileDuration(v, tl),
    buffered: fileBuffered(v, tl),
    seeking: v.seeking,
    stalled:
      switching ||
      (!v.error && !v.ended && v.networkState !== HTMLMediaElement.NETWORK_EMPTY && (v.seeking || v.readyState < HTMLMediaElement.HAVE_FUTURE_DATA)),
    volume: v.volume,
    muted: v.muted,
    rate: v.playbackRate,
    error: v.error,
    hasMetadata: !switching && v.readyState >= HTMLMediaElement.HAVE_METADATA,
    videoWidth: v.videoWidth,
  };
}

const events = [
  "play", "pause", "ended", "timeupdate", "durationchange", "loadedmetadata", "loadeddata", "progress",
  "waiting", "playing", "canplay", "seeking", "seeked", "volumechange", "ratechange", "error", "emptied", "stalled",
  "resize", TIMELINE_EVENT,
] as const;

/**
 * Follows the element and returns its state with the actions. `duration`
 * is the media info's length, used while the element does not know it.
 */
export function useVideo(ref: RefObject<HTMLVideoElement | null>, timeline: Timeline, duration: number): [VideoState, VideoActions] {
  const pending = useRef<number | null>(null);
  const timer = useRef(0);
  const [state, setState] = useState<VideoState>(() => ({
    paused: true, ended: false, time: 0, duration, buffered: [], stalled: true, seeking: false,
    volume: 1, muted: false, rate: 1, error: null, hasMetadata: false, videoWidth: 0,
  }));

  useEffect(() => {
    const v = ref.current;
    if (!v) return;
    // Per-device volume and speed, applied before anything plays.
    v.volume = Math.min(1, Math.max(0, loadPref("volume", 1)));
    v.muted = loadPref("muted", false);
    const rate = loadPref("speed", 1);
    v.defaultPlaybackRate = speeds.includes(rate) ? rate : 1;
    v.playbackRate = v.defaultPlaybackRate;

    const update = () => setState(snapshot(v, timeline, pending.current));
    const remember = () => {
      savePref("volume", Math.round(v.volume * 100) / 100);
      savePref("muted", v.muted);
    };
    const rememberRate = () => {
      savePref("speed", v.playbackRate);
      v.defaultPlaybackRate = v.playbackRate;
    };
    for (const e of events) v.addEventListener(e, update);
    v.addEventListener("volumechange", remember);
    v.addEventListener("ratechange", rememberRate);
    update();
    return () => {
      window.clearTimeout(timer.current);
      for (const e of events) v.removeEventListener(e, update);
      v.removeEventListener("volumechange", remember);
      v.removeEventListener("ratechange", rememberRate);
    };
  }, [ref, timeline]);

  // A duration from media info arriving after the element reported none.
  useEffect(() => {
    setState((s) => (s.duration > 0 ? s : { ...s, duration }));
  }, [duration]);

  const actions = useMemo<VideoActions>(() => {
    const el = () => ref.current;
    const clamp = (v: HTMLVideoElement, t: number) => {
      const d = fileDuration(v, timeline);
      return Math.max(0, d > 0 ? Math.min(d, t) : t);
    };
    const seekTo = (t: number) => {
      const v = el();
      if (!v) return;
      window.clearTimeout(timer.current);
      pending.current = null;
      seekFile(v, timeline, clamp(v, t));
      setState(snapshot(v, timeline, null));
    };
    return {
      play: () => void el()?.play().catch(() => undefined),
      pause: () => el()?.pause(),
      toggle: () => {
        const v = el();
        if (!v) return;
        if (v.paused || v.ended) void v.play().catch(() => undefined);
        else v.pause();
      },
      seekTo,
      seekBy: (delta) => {
        const v = el();
        if (!v) return;
        pending.current = clamp(v, (pending.current ?? fileTime(v, timeline)) + delta);
        setState(snapshot(v, timeline, pending.current));
        window.clearTimeout(timer.current);
        timer.current = window.setTimeout(() => {
          if (pending.current !== null) seekTo(pending.current);
        }, SEEK_GATHER_MS);
      },
      setVolume: (x) => {
        const v = el();
        if (!v) return;
        v.volume = Math.min(1, Math.max(0, Math.round(x * 100) / 100));
        v.muted = v.volume === 0;
      },
      setMuted: (m) => {
        const v = el();
        if (!v) return;
        v.muted = m;
        if (!m && v.volume === 0) v.volume = 0.5;
      },
      setRate: (r) => {
        const v = el();
        if (v) v.playbackRate = r;
      },
    };
  }, [ref, timeline]);

  return [state, actions];
}

/** Seconds buffered ahead of `t`. */
export function bufferedAhead(buffered: [number, number][], t: number): number {
  for (const [s, e] of buffered) if (t >= s - 0.5 && t <= e) return Math.max(0, e - t);
  return 0;
}
