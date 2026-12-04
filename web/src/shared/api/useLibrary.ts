import { useSyncExternalStore } from "react";
import { errorText } from "./client";
import { api, type Item, type Library, type Title } from "./library";
import { currentRoute } from "../nav/router";

// One shared poll of GET /api/library for every screen that shows library
// data. Polling runs only while something is subscribed and the page is
// visible, and every mutation can patch the snapshot without waiting a tick.

export type LibraryState = { library: Library | null; error: string | null };

const POLL_MS = 2000;
/** While the player is open, which saves its own progress, polls are rarer. */
const PLAYER_POLL_MS = 15000;

let state: LibraryState = { library: null, error: null };
const listeners = new Set<() => void>();
let timer: number | undefined;
let inflight: Promise<void> | null = null;
/** The ETag of the last library received; the next poll sends it back. */
let etag: string | null = null;
let lastPoll = 0;

function emit(next: LibraryState) {
  if (next.library === state.library && next.error === state.error) return;
  state = next;
  for (const l of listeners) l();
}

/**
 * Applies a local patch. The snapshot then no longer matches the ETag, so
 * the next poll fetches the whole library instead of keeping the patch.
 */
function patch(library: Library) {
  etag = null;
  emit({ ...state, library });
}

/**
 * Reuses the previous objects for everything a poll did not change, so
 * memoised cards skip rendering and an unchanged poll renders nothing.
 */
function stabilize(prev: Library | null, next: Library): Library {
  if (!prev) return next;
  const keep = <T extends object>(old: T[], fresh: T[], key: (x: T) => string | number): T[] => {
    const byKey = new Map(old.map((x) => [key(x), x]));
    let changed = old.length !== fresh.length;
    const out = fresh.map((x, i) => {
      const o = byKey.get(key(x));
      const same = o !== undefined && JSON.stringify(o) === JSON.stringify(x);
      if (!same || old[i] !== o) changed = true;
      return same ? o : x;
    });
    return changed ? out : old;
  };
  const items = keep(prev.items, next.items, (i) => i.id);
  const pending = keep(prev.pending, next.pending, (p) => p.infoHash);
  const titles = keep(prev.titles, next.titles, (t) => t.id);
  if (items === prev.items && pending === prev.pending && titles === prev.titles) return prev;
  return { items, pending, titles };
}

export function refreshLibrary(): Promise<void> {
  if (!inflight) lastPoll = Date.now();
  inflight ??= api
    .libraryIfChanged(etag)
    .then((res) => {
      if (!res) {
        emit({ ...state, error: null });
        return;
      }
      etag = res.etag;
      emit({ library: stabilize(state.library, res.library), error: null });
    })
    .catch((err: unknown) => emit({ ...state, error: errorText(err) }))
    .finally(() => {
      inflight = null;
    });
  return inflight;
}

function schedule(delay = POLL_MS) {
  window.clearTimeout(timer);
  if (listeners.size === 0 || document.hidden) return;
  timer = window.setTimeout(() => {
    // The route is checked on every tick, so leaving the player brings the
    // normal pace back within POLL_MS.
    const wait = currentRoute().name === "play" ? lastPoll + PLAYER_POLL_MS - Date.now() : 0;
    if (wait > 0) schedule(Math.min(wait, POLL_MS));
    else void refreshLibrary().then(() => schedule());
  }, delay);
}

function onVisibility() {
  if (document.hidden) {
    window.clearTimeout(timer);
  } else {
    void refreshLibrary().then(() => schedule());
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  if (listeners.size === 1) {
    document.addEventListener("visibilitychange", onVisibility);
    void refreshLibrary().then(() => schedule());
  }
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) {
      document.removeEventListener("visibilitychange", onVisibility);
      window.clearTimeout(timer);
    }
  };
}

export function useLibrary(): LibraryState {
  return useSyncExternalStore(subscribe, () => state);
}

/** Live data for one item, or undefined until the library has loaded it. */
export function useLibraryItem(id: number): Item | undefined {
  const { library } = useLibrary();
  return library?.items.find((i) => i.id === id);
}

/** The title an item belongs to, from the same poll. */
export function useLibraryTitle(id: number | null | undefined): Title | undefined {
  const { library } = useLibrary();
  return id == null ? undefined : library?.titles.find((t) => t.id === id);
}

/** Apply a server response locally so the UI does not wait for the next poll. */
export function replaceItem(item: Item) {
  if (!state.library) return;
  const items = state.library.items.map((i) => (i.id === item.id ? item : i));
  patch({ ...state.library, items });
}

export function dropItem(id: number) {
  if (!state.library) return;
  const items = state.library.items.filter((i) => i.id !== id);
  patch({ ...state.library, items });
}

export function dropTorrent(infoHash: string) {
  if (!state.library) return;
  patch({
    ...state.library,
    items: state.library.items.filter((i) => i.infoHash !== infoHash),
    pending: state.library.pending.filter((p) => p.infoHash !== infoHash),
  });
}
