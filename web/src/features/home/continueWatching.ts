import type { Item, Library, Title } from "../../shared/api/library";
import { isInProgress } from "../../shared/lib/progress";
import { lastUpdate } from "../../shared/lib/titles";

export type ResumeEntry = { item: Item; title: Title | undefined };

/** Items in progress, newest first, one per title. */
export function continueWatching(lib: Library): ResumeEntry[] {
  const titles = new Map(lib.titles.map((t) => [t.id, t]));
  const seen = new Set<number>();
  const out: ResumeEntry[] = [];
  for (const item of lib.items.filter(isInProgress).sort((a, b) => lastUpdate(b) - lastUpdate(a))) {
    if (item.titleId != null) {
      if (seen.has(item.titleId)) continue;
      seen.add(item.titleId);
    }
    out.push({ item, title: item.titleId == null ? undefined : titles.get(item.titleId) });
  }
  return out;
}
