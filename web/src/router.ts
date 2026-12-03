import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { rememberFocus } from "./nav/focus";

// Hash routes. Each history entry carries its depth inside the app, so Back
// knows whether there is an in-app page to return to or it should go Home.

export type BrowseKind = "movie" | "show";
export type SortKey = "recent" | "az" | "year" | "rating";

export type Route =
  | { name: "home" }
  | { name: "search"; q: string }
  | { name: "browse"; kind: BrowseKind; sort: SortKey; genre: string }
  | { name: "activity" }
  | { name: "settings" }
  | { name: "title"; id: number }
  | { name: "play"; id: number }
  | { name: "notFound" };

const sorts: SortKey[] = ["recent", "az", "year", "rating"];

export const href = {
  home: "#/",
  search: (q = "") => (q ? `#/search?q=${encodeURIComponent(q)}` : "#/search"),
  browse: (kind: BrowseKind, opts: { sort?: SortKey; genre?: string } = {}) => {
    const params = new URLSearchParams();
    if (opts.sort && opts.sort !== "recent") params.set("sort", opts.sort);
    if (opts.genre) params.set("genre", opts.genre);
    const qs = params.toString();
    return `#/${kind === "movie" ? "movies" : "shows"}${qs ? `?${qs}` : ""}`;
  },
  activity: "#/activity",
  settings: "#/settings",
  title: (id: number) => `#/title/${id}`,
  play: (id: number) => `#/play/${id}`,
};

function parseHash(hash: string): Route {
  const [path = "/", query = ""] = (hash.replace(/^#/, "") || "/").split("?");
  const params = new URLSearchParams(query);
  if (path === "/" || path === "") return { name: "home" };
  if (path === "/search") return { name: "search", q: params.get("q") ?? "" };
  if (path === "/movies" || path === "/shows") {
    const sort = params.get("sort") as SortKey | null;
    return {
      name: "browse",
      kind: path === "/movies" ? "movie" : "show",
      sort: sort && sorts.includes(sort) ? sort : "recent",
      genre: params.get("genre") ?? "",
    };
  }
  if (path === "/activity") return { name: "activity" };
  if (path === "/settings") return { name: "settings" };
  const m = /^\/(title|play)\/(\d+)$/.exec(path);
  if (m?.[2]) return { name: m[1] === "title" ? "title" : "play", id: Number(m[2]) };
  return { name: "notFound" };
}

type HistoryState = { depth: number };

function depthOf(state: unknown): number | null {
  if (state && typeof state === "object" && "depth" in state && typeof state.depth === "number") return state.depth;
  return null;
}

let current = { hash: window.location.hash || "#/", route: parseHash(window.location.hash), depth: 0 };
const listeners = new Set<() => void>();

/** Entry key for focus memory: the same page at the same depth. */
export const entryKey = (hash: string, depth: number) => `${depth}|${hash}`;

function sync() {
  const hash = window.location.hash || "#/";
  let depth = depthOf(history.state);
  if (depth === null) {
    // A plain link (or typed URL) made this entry: it sits one above the last.
    depth = current.depth + 1;
    history.replaceState({ depth } satisfies HistoryState, "");
  }
  if (hash === current.hash && depth === current.depth) return;
  rememberFocus(entryKey(current.hash, current.depth));
  const next = { hash, route: parseHash(hash), depth };
  const apply = () => {
    current = next;
    for (const l of listeners) l();
  };
  // Animate moving between pages, not a page changing its own query, and
  // never into or out of the player.
  const samePage = hash.split("?")[0] === current.hash.split("?")[0];
  const player = current.route.name === "play" || next.route.name === "play";
  if (canAnimate() && !samePage && !player) {
    const t = document.startViewTransition(() => flushSync(apply));
    // A transition skipped by a quicker navigation (or a hidden tab) is fine.
    const ignore = () => undefined;
    t.ready.catch(ignore);
    t.finished.catch(ignore);
    t.updateCallbackDone.catch(ignore);
  } else {
    apply();
  }
}

function canAnimate(): boolean {
  return (
    typeof document.startViewTransition === "function" &&
    !document.hidden &&
    !window.matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}

if (depthOf(history.state) === null) history.replaceState({ depth: 0 } satisfies HistoryState, "");
current.depth = depthOf(history.state) ?? 0;
window.addEventListener("popstate", sync);
window.addEventListener("hashchange", sync);

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

export function useLocation() {
  return useSyncExternalStore(subscribe, () => current);
}

/** The current route, for code outside React. */
export function currentRoute(): Route {
  return current.route;
}

export function navigate(to: string, opts: { replace?: boolean } = {}): void {
  if (to === current.hash) return;
  if (opts.replace) {
    history.replaceState({ depth: current.depth } satisfies HistoryState, "", to);
  } else {
    history.pushState({ depth: current.depth + 1 } satisfies HistoryState, "", to);
  }
  sync();
}

/** Back inside the app: the previous entry if there is one, else Home. */
export function goBack(): void {
  if (current.depth > 0) history.back();
  else if (current.route.name !== "home") navigate(href.home, { replace: true });
}
