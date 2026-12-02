import { useSyncExternalStore } from "react";
import { api, errorText, type Item, type Library } from "./api";

// One shared poll of GET /api/library for every screen that shows library
// data. Polling runs only while something is subscribed and the page is
// visible, and every mutation can patch the snapshot without waiting a tick.

export type LibraryState = { library: Library | null; error: string | null };

const POLL_MS = 2000;

let state: LibraryState = { library: null, error: null };
const listeners = new Set<() => void>();
let timer: number | undefined;
let inflight: Promise<void> | null = null;

function emit(next: LibraryState) {
  state = next;
  for (const l of listeners) l();
}

export function refreshLibrary(): Promise<void> {
  inflight ??= api
    .library()
    .then((library) => emit({ library, error: null }))
    .catch((err: unknown) => emit({ ...state, error: errorText(err) }))
    .finally(() => {
      inflight = null;
    });
  return inflight;
}

function schedule() {
  window.clearTimeout(timer);
  if (listeners.size === 0 || document.hidden) return;
  timer = window.setTimeout(() => {
    void refreshLibrary().then(schedule);
  }, POLL_MS);
}

function onVisibility() {
  if (document.hidden) {
    window.clearTimeout(timer);
  } else {
    void refreshLibrary().then(schedule);
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  if (listeners.size === 1) {
    document.addEventListener("visibilitychange", onVisibility);
    void refreshLibrary().then(schedule);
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

/** Apply a server response locally so the UI does not wait for the next poll. */
export function replaceItem(item: Item) {
  if (!state.library) return;
  const items = state.library.items.map((i) => (i.id === item.id ? item : i));
  emit({ ...state, library: { ...state.library, items } });
}

export function dropItem(id: number) {
  if (!state.library) return;
  const items = state.library.items.filter((i) => i.id !== id);
  emit({ ...state, library: { ...state.library, items } });
}

export function dropTorrent(infoHash: string) {
  if (!state.library) return;
  emit({
    ...state,
    library: {
      items: state.library.items.filter((i) => i.infoHash !== infoHash),
      pending: state.library.pending.filter((p) => p.infoHash !== infoHash),
    },
  });
}
