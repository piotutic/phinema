import type { Item } from "../api/library";
import { healthBadge } from "../lib/health";

/** How soon an item would start playing, in a word or two. Not focusable. */
export function HealthBadge({ item }: { item: Item }) {
  const badge = healthBadge(item, Date.now() / 1000);
  if (!badge) return null;
  const { tone, text, detail } = badge;
  // The tooltip is for a mouse; the hidden copy is what a screen reader hears.
  return (
    <span className={"health health-" + tone} title={detail || undefined}>
      {text}
      {detail && <span className="visually-hidden">, {detail}</span>}
    </span>
  );
}

type DotHealth = "ready" | "slow" | "unavailable";

/** The dot's words, the same as the badge text for these states. */
export const healthDotText: Record<DotHealth, string> = {
  ready: "Instant",
  slow: "Slow start",
  unavailable: "Unavailable",
};

/** A coloured dot on a poster; its words carry the meaning, not the colour. */
export function HealthDot({ health }: { health: DotHealth }) {
  return <span className={"health-dot health-" + health} role="img" aria-label={healthDotText[health]} />;
}
