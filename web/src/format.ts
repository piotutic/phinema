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

/** Bytes per second as "1.5 MB/s". */
export const formatRate = (bytesPerSecond: number) => `${formatSize(bytesPerSecond)}/s`;

/** 754 -> "12:34", 4000 -> "1:06:40" */
export function formatClock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = String(s % 60).padStart(2, "0");
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${sec}` : `${m}:${sec}`;
}

/** 94 -> "1 h 34 min", 12 -> "12 min" */
export function formatRuntime(minutes: number): string {
  if (minutes < 60) return `${minutes} min`;
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  return m ? `${h} h ${m} min` : `${h} h`;
}

/** Remaining time as "1 h 12 min left" / "8 min left". */
export function formatRemaining(p: Progress): string {
  return `${formatRuntime(Math.max(1, Math.round((p.duration - p.position) / 60)))} left`;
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

export function percent(part: number, whole: number): number {
  if (!(whole > 0)) return 0;
  return Math.min(100, Math.floor((part / whole) * 100));
}

export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

export const peersText = (n: number) => plural(n, "peer");

/** Unix seconds as "just now", "5 min ago", "3 days ago". */
export function timeAgo(seconds: number): string {
  const d = Math.max(0, Date.now() / 1000 - seconds);
  if (d < 60) return "just now";
  if (d < 3600) return `${Math.floor(d / 60)} min ago`;
  if (d < 86400) return `${plural(Math.floor(d / 3600), "hour")} ago`;
  return `${plural(Math.floor(d / 86400), "day")} ago`;
}

/** Stable hue (0-359) for a title, used to tint generated art. */
export function titleHue(title: string): number {
  // FNV-1a: tiny, deterministic, and spreads similar titles apart.
  let h = 0x811c9dc5;
  for (let i = 0; i < title.length; i++) {
    h ^= title.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return (h >>> 0) % 360;
}

/** "2160p" / "1080p" / "720p" when the file name says so. */
export function resolutionOf(path: string): string | null {
  const m = /(2160|1080|720|480)p/i.exec(path);
  if (m) return `${m[1]}p`;
  return /\b4k\b/i.test(path) ? "2160p" : null;
}

/** The last path segment. */
export const fileName = (path: string) => path.split("/").pop() ?? path;
