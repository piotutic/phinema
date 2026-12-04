import type { Item, Progress } from "../api/library";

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
