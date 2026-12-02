import { useSyncExternalStore } from "react";
import { api, type Status } from "./api";

// GET /api/status, polled every 5 s while anything shows it.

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
