// How quickly an item would start playing, in words the badges show.

import type { Item, Title } from "../api/library";
import { formatRate, plural, timeAgo } from "./format";
import { playTarget } from "./titles";

/** "checking" is an unknown item no tracker has been asked about yet. */
export type HealthTone = "ready" | "good" | "slow" | "unavailable" | "checking";

/**
 * The badge for an item, or null when its health is unknown after a check:
 * no tracker answered, so there is nothing worth saying. `now` is Unix seconds.
 */
export function healthBadge(item: Item, now: number): { tone: HealthTone; text: string; detail: string } | null {
  // timeAgo reads the clock itself; shifting by `now` keeps the caller's time.
  const checked = () => timeAgo(Date.now() / 1000 - (now - item.swarmCheckedAt));
  const seeders = item.seeders == null ? null : plural(item.seeders, "seeder");
  switch (item.health) {
    case "ready":
      return { tone: "ready", text: "Instant", detail: "On disk: starts at once" };
    case "good":
      return {
        tone: "good",
        // A missing count is left out of the text, never shown as "null" or 0.
        text: seeders ?? "Good",
        // Good before any check: ten or more seeders connected already.
        detail:
          item.speed > 0
            ? `Last downloaded at ${formatRate(item.speed)}`
            : item.swarmCheckedAt === 0
              ? "Connected now"
              : `Checked ${checked()}`,
      };
    case "slow": {
      const rate = item.speed > 0 ? formatRate(item.speed) : null;
      const detail =
        seeders && rate ? `${seeders}, last downloaded at ${rate}` : (seeders ?? (rate ? `Last downloaded at ${rate}` : ""));
      return { tone: "slow", text: "Slow start", detail };
    }
    case "unavailable":
      return { tone: "unavailable", text: "Unavailable", detail: `Nobody was seeding ${checked()}. It may not play.` };
    case "unknown":
      return item.swarmCheckedAt === 0 ? { tone: "checking", text: "Checking", detail: "Asking trackers" } : null;
  }
}

/** The health of what Play would start, when it is worth showing on a title. */
export function titleHealth(title: Pick<Title, "kind">, items: Item[]): "ready" | "slow" | "unavailable" | null {
  const h = playTarget(title, items)?.item.health;
  return h === "ready" || h === "slow" || h === "unavailable" ? h : null;
}

/** The four states the signal glyph draws; unknown and checking draw none. */
export type SignalTone = "ready" | "good" | "slow" | "unavailable";

/** What the glyph says to a screen reader. There are no visible words. */
export const signalWords: Record<SignalTone, string> = {
  ready: "Starts at once",
  good: "Should start quickly",
  slow: "Slow start",
  unavailable: "May not play",
};

export function signalTone(item: Item): SignalTone | null {
  const h = item.health;
  return h === "ready" || h === "good" || h === "slow" || h === "unavailable" ? h : null;
}
