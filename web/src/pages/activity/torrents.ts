import type { Transfer } from "../../shared/api/activity";
import type { Item, Title } from "../../shared/api/library";

/**
 * Where a torrent is listed: doing something now, partly or fully on disk,
 * or nothing cached and nothing happening (only counted).
 */
export type Section = "active" | "partial" | "done" | "empty";

/** One torrent of the library, from its files and its live state. */
export type Torrent = {
  infoHash: string;
  name: string;
  /** Files in season, episode and path order. */
  items: Item[];
  /** Set when every file belongs to the same title. */
  title: Title | undefined;
  size: number;
  cached: number;
  peers: number;
  pinned: boolean;
  addedAt: number;
  transfer: Transfer | undefined;
  section: Section;
};

export type Sections = Record<Section, Torrent[]>;

/** How long a torrent stays Active after it was last seen doing something. */
export const ACTIVE_HOLD_MS = 15_000;

/**
 * The loaded torrents to list as Active. A state comes from a one-second rate
 * sample, so a torrent that shares now and then would flap between sections
 * every poll; one seen active stays so until it has been quiet for
 * ACTIVE_HOLD_MS. `seen` (info hash to when it was last active) is updated.
 */
export function holdActive(transfers: Iterable<Transfer>, seen: Map<string, number>, now: number): Set<string> {
  const loaded = new Set<string>();
  for (const t of transfers) {
    loaded.add(t.infoHash);
    if (isActive(t)) seen.set(t.infoHash, now);
  }
  const out = new Set<string>();
  for (const [hash, at] of seen) {
    if (now - at >= ACTIVE_HOLD_MS) seen.delete(hash);
    else if (loaded.has(hash)) out.add(hash);
  }
  return out;
}

/** Groups library files by torrent and sorts them into sections. */
export function torrentSections(
  items: Item[],
  titles: Map<number, Title>,
  transfers: Map<string, Transfer>,
  active: ReadonlySet<string>,
): Sections {
  const byHash = new Map<string, Item[]>();
  for (const it of items) {
    const files = byHash.get(it.infoHash);
    if (files) files.push(it);
    else byHash.set(it.infoHash, [it]);
  }
  const out: Sections = { active: [], partial: [], done: [], empty: [] };
  for (const [infoHash, files] of byHash) {
    const t = toTorrent(infoHash, files, titles, transfers.get(infoHash), active.has(infoHash));
    out[t.section].push(t);
  }
  // By name: rates change every poll, and rows that swap places lose the eye (and the remote).
  out.active.sort((a, b) => a.name.localeCompare(b.name) || a.infoHash.localeCompare(b.infoHash));
  out.partial.sort((a, b) => b.cached / b.size - a.cached / a.size || a.name.localeCompare(b.name));
  out.done.sort((a, b) => b.addedAt - a.addedAt || a.name.localeCompare(b.name));
  return out;
}

function toTorrent(
  infoHash: string,
  files: Item[],
  titles: Map<number, Title>,
  transfer: Transfer | undefined,
  active: boolean,
): Torrent {
  const items = [...files].sort(
    (a, b) =>
      (a.season ?? 0) - (b.season ?? 0) || (a.episode ?? 0) - (b.episode ?? 0) || a.path.localeCompare(b.path),
  );
  const first = items[0];
  const titleId = first?.titleId ?? null;
  const title = titleId != null && items.every((i) => i.titleId === titleId) ? titles.get(titleId) : undefined;
  const size = sum(items, (i) => i.size);
  const cached = sum(items, (i) => Math.min(i.cached, i.size));
  const t: Torrent = {
    infoHash,
    name: torrentName(items, title, transfer),
    items,
    title,
    size,
    cached,
    peers: transfer?.peers ?? Math.max(0, ...items.map((i) => i.peers)),
    pinned: items.some((i) => i.pinned),
    addedAt: Math.max(0, ...items.map((i) => i.addedAt)),
    transfer,
    section: "empty",
  };
  t.section = active ? "active" : size > 0 && cached >= size ? "done" : cached > 0 ? "partial" : "empty";
  return t;
}

/**
 * The matched title when every file shares it, else the torrent's own name
 * while it is loaded, else the files' common title or the first one's.
 */
function torrentName(items: Item[], title: Title | undefined, transfer: Transfer | undefined): string {
  if (title) return title.title;
  if (transfer?.name) return transfer.name;
  return items[0]?.title ?? "";
}

/** Downloading, sharing, streaming or fetching its details right now. */
export function isActive(transfer: Transfer | undefined): boolean {
  if (!transfer) return false;
  return transfer.streaming || transfer.state !== "idle";
}

function sum(items: Item[], f: (i: Item) => number): number {
  return items.reduce((n, i) => n + f(i), 0);
}
