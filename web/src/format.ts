import type { Item, Progress } from "./api";

export function formatSize(bytes: number): string {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let n = bytes;
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  const digits = i === 0 || n >= 100 ? 0 : 1;
  return `${n.toFixed(digits)} ${units[i]}`;
}

/** 754 -> "12:34", 4000 -> "1:06:40" */
export function formatClock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = String(s % 60).padStart(2, "0");
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${sec}` : `${m}:${sec}`;
}

/** Remaining time as "1 h 12 min left" / "8 min left". */
export function formatRemaining(p: Progress): string {
  const mins = Math.max(1, Math.round((p.duration - p.position) / 60));
  if (mins < 60) return `${mins} min left`;
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  return m ? `${h} h ${m} min left` : `${h} h left`;
}

export function fraction(p: Progress | null): number {
  if (!p || !(p.duration > 0)) return 0;
  return Math.min(1, Math.max(0, p.position / p.duration));
}

export function isWatched(item: Item): boolean {
  return fraction(item.progress) >= 0.95;
}

export function isInProgress(item: Item): boolean {
  const f = fraction(item.progress);
  return f > 0.01 && f < 0.95;
}

export function episodeLabel(item: Item): string | null {
  if (item.kind !== "episode") return null;
  const pad = (n: number) => String(n).padStart(2, "0");
  if (item.season != null && item.episode != null) return `S${pad(item.season)}E${pad(item.episode)}`;
  if (item.episode != null) return `E${pad(item.episode)}`;
  if (item.season != null) return `Season ${item.season}`;
  return null;
}

/** Secondary line under a card title: year, or episode label. */
export function subtitle(item: Item): string {
  return episodeLabel(item) ?? (item.year != null ? String(item.year) : "");
}

export function percent(part: number, whole: number): number {
  if (!(whole > 0)) return 0;
  return Math.min(100, Math.floor((part / whole) * 100));
}

export function peersText(n: number): string {
  return n === 1 ? "1 peer" : `${n} peers`;
}

/** Stable hue (0-359) for a title, used to tint thumbnail placeholders. */
export function titleHue(title: string): number {
  // FNV-1a: tiny, deterministic, and spreads similar titles apart.
  let h = 0x811c9dc5;
  for (let i = 0; i < title.length; i++) {
    h ^= title.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return (h >>> 0) % 360;
}
