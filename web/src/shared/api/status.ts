import { useSyncExternalStore } from "react";
import { json } from "./client";

// GET /api/status, polled every 5 s while anything shows it.

export type Status = {
  cacheUsed: number;
  cacheLimit: number;
  ffmpeg: boolean;
  /** ffmpeg and ffprobe are present: media info, subtitles and previews work. */
  media: boolean;
  /** Files the browser can't play can be converted while they play. */
  conversion: boolean;
  // Started without DHT and trackers (development): ordinary torrents find no peers.
  offline: boolean;
  version: string;
  /** A TMDB key is set. */
  metadataEnabled: boolean;
  /** Titles waiting to be matched or fetched. */
  metadataPending: number;
  /** Why lookups stopped (such as a refused key), or "". */
  metadataError: string;
  /** A problem with the library the owner should know of, or "". */
  libraryNotice?: string;
};

export const api = {
  status: () => json<Status>("/api/status"),
};

const POLL_MS = 5000;

let status: Status | null = null;
const listeners = new Set<() => void>();
let timer: number | undefined;

export function refreshStatus(): Promise<void> {
  return api
    .status()
    .then((s) => {
      status = s;
      for (const l of listeners) l();
    })
    .catch(() => {
      // The library poll reports a server that cannot be reached.
    });
}

function tick() {
  window.clearTimeout(timer);
  if (listeners.size === 0) return;
  timer = window.setTimeout(() => {
    void (document.hidden ? Promise.resolve() : refreshStatus()).then(tick);
  }, POLL_MS);
}

function subscribe(l: () => void) {
  listeners.add(l);
  if (listeners.size === 1) void refreshStatus().then(tick);
  return () => {
    listeners.delete(l);
    if (listeners.size === 0) window.clearTimeout(timer);
  };
}

export function useStatus(): Status | null {
  return useSyncExternalStore(subscribe, () => status);
}
