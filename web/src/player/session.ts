// The player's ties to the system: the lock screen and media keys (Media
// Session), keeping the screen on (Wake Lock), and sending the video to
// another screen (AirPlay, Remote Playback).

import { useEffect, useRef, useState, type RefObject } from "react";
import type { WebkitVideo } from "./platform";
import { TIMELINE_EVENT, fileDuration, fileTime, type Timeline } from "./timeline";

type SessionInfo = {
  title: string;
  /** The show and episode, or the year of a movie. */
  subtitle: string;
  artwork: string | null;
};

export type SessionActions = {
  play: () => void;
  pause: () => void;
  seekBy: (delta: number) => void;
  seekTo: (t: number) => void;
  stop: () => void;
  next: (() => void) | null;
  previous: (() => void) | null;
};

/** Title, artwork and handlers for the lock screen, notifications and media keys. */
export function useMediaSession(
  video: RefObject<HTMLVideoElement | null>,
  timeline: Timeline,
  info: SessionInfo,
  actions: SessionActions,
  skip: number,
): void {
  const ref = useRef(actions);
  ref.current = actions;
  const hasNext = actions.next !== null;
  const hasPrevious = actions.previous !== null;

  useEffect(() => {
    if (!("mediaSession" in navigator)) return;
    const session = navigator.mediaSession;
    session.metadata = new MediaMetadata({
      title: info.title,
      artist: info.subtitle,
      album: "Phinema",
      artwork: info.artwork ? [{ src: new URL(info.artwork, window.location.href).href }] : [],
    });
    return () => {
      session.metadata = null;
    };
  }, [info.title, info.subtitle, info.artwork]);

  useEffect(() => {
    if (!("mediaSession" in navigator)) return;
    const session = navigator.mediaSession;
    const handlers: [MediaSessionAction, MediaSessionActionHandler | null][] = [
      ["play", () => ref.current.play()],
      ["pause", () => ref.current.pause()],
      ["stop", () => ref.current.stop()],
      ["seekbackward", (d) => ref.current.seekBy(-(d.seekOffset ?? skip))],
      ["seekforward", (d) => ref.current.seekBy(d.seekOffset ?? skip)],
      ["seekto", (d) => d.seekTime !== undefined && ref.current.seekTo(d.seekTime)],
      ["nexttrack", hasNext ? () => ref.current.next?.() : null],
      ["previoustrack", hasPrevious ? () => ref.current.previous?.() : null],
    ];
    for (const [action, handler] of handlers) {
      try {
        session.setActionHandler(action, handler);
      } catch {
        // An action this browser does not know.
      }
    }
    return () => {
      for (const [action] of handlers) {
        try {
          session.setActionHandler(action, null);
        } catch {
          // As above.
        }
      }
    };
  }, [skip, hasNext, hasPrevious]);

  // The lock screen's own seek bar.
  useEffect(() => {
    const v = video.current;
    if (!v || !("mediaSession" in navigator) || !navigator.mediaSession.setPositionState) return;
    const update = () => {
      const duration = fileDuration(v, timeline);
      if (!Number.isFinite(duration) || duration <= 0) return;
      try {
        navigator.mediaSession.setPositionState({
          duration,
          position: Math.min(fileTime(v, timeline), duration),
          playbackRate: v.playbackRate || 1,
        });
      } catch {
        // A position the browser does not accept; the next event fixes it.
      }
    };
    const events = ["durationchange", "ratechange", "seeked", "play", "pause", TIMELINE_EVENT] as const;
    for (const e of events) v.addEventListener(e, update);
    return () => {
      for (const e of events) v.removeEventListener(e, update);
    };
  }, [video, timeline]);
}

/** Keeps the screen on while `active`, taking the lock again when the tab returns. */
export function useWakeLock(active: boolean): void {
  useEffect(() => {
    if (!active || !("wakeLock" in navigator)) return;
    let sentinel: WakeLockSentinel | null = null;
    let done = false;
    const acquire = () => {
      if (document.hidden || sentinel) return;
      navigator.wakeLock
        .request("screen")
        .then((s) => {
          if (done) void s.release();
          else {
            sentinel = s;
            s.addEventListener("release", () => {
              if (sentinel === s) sentinel = null;
            });
          }
        })
        .catch(() => {
          // Refused (battery saver, say): the screen may dim, nothing else.
        });
    };
    acquire();
    document.addEventListener("visibilitychange", acquire);
    return () => {
      done = true;
      document.removeEventListener("visibilitychange", acquire);
      void sentinel?.release();
    };
  }, [active]);
}

export type Cast = { available: boolean; prompt: () => void };

/**
 * Sending the video to another screen: AirPlay through Safari's picker, or
 * the Remote Playback API where the browser offers devices.
 */
export function useCast(video: RefObject<HTMLVideoElement | null>): Cast {
  const [available, setAvailable] = useState(false);
  useEffect(() => {
    const v = video.current as WebkitVideo | null;
    if (!v) return;
    if (typeof v.webkitShowPlaybackTargetPicker === "function" && "WebKitPlaybackTargetAvailabilityEvent" in window) {
      const onAvailability = (e: Event) => {
        setAvailable((e as Event & { availability?: string }).availability === "available");
      };
      v.addEventListener("webkitplaybacktargetavailabilitychanged", onAvailability);
      return () => v.removeEventListener("webkitplaybacktargetavailabilitychanged", onAvailability);
    }
    if (!("remote" in v) || v.disableRemotePlayback) return;
    let id: number | null = null;
    let done = false;
    v.remote
      .watchAvailability((a) => setAvailable(a))
      .then((n) => {
        if (done) void v.remote.cancelWatchAvailability(n).catch(() => undefined);
        else id = n;
      })
      .catch(() => {
        // No device discovery here (or only while playing): leave it hidden.
      });
    return () => {
      done = true;
      if (id !== null) void v.remote.cancelWatchAvailability(id).catch(() => undefined);
    };
  }, [video]);

  const prompt = () => {
    const v = video.current as WebkitVideo | null;
    if (!v) return;
    if (typeof v.webkitShowPlaybackTargetPicker === "function") v.webkitShowPlaybackTargetPicker();
    else if ("remote" in v) void v.remote.prompt().catch(() => undefined);
  };
  return { available, prompt };
}
