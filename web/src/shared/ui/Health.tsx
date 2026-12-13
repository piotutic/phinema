import type { ReactNode } from "react";
import { signalWords, type SignalTone } from "../lib/health";

// Three rising bars on a 24 px grid: how many are lit says how soon a video
// starts, and a corner mark says why (bolt: on disk, clock: slow, cross:
// nobody seeding). Lit parts take currentColor from the tone's class.
const bars = [
  <rect x="3" y="14" width="4.5" height="7" rx="1.3" />,
  <rect x="9.75" y="9.5" width="4.5" height="11.5" rx="1.3" />,
  <rect x="16.5" y="4" width="4.5" height="17" rx="1.3" />,
];
const lit: Record<SignalTone, number> = { ready: 3, good: 3, slow: 1, unavailable: 0 };

const marks: Partial<Record<SignalTone, ReactNode>> = {
  ready: <path d="M5.67 0.63 1.89 5.54h2.6l-.59 3.91 3.86-5.12H5.11z" />,
  slow: (
    <g fill="none" stroke="currentColor" strokeLinecap="round">
      <circle cx="5.2" cy="5.2" r="3.6" strokeWidth="1.5" />
      <path d="M5.2 3.4v1.9l1.2.8" strokeWidth="1.3" />
    </g>
  ),
  unavailable: <path d="M2.6 2.6l5 5m0-5-5 5" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />,
};

/** How soon a video would start, as a glyph with no words. Not focusable. */
export function HealthSignal({ tone, className }: { tone: SignalTone | null; className?: string }) {
  if (!tone) return null;
  return (
    <svg
      className={`signal signal-${tone}${className ? " " + className : ""}`}
      viewBox="0 0 24 24"
      role="img"
      aria-label={signalWords[tone]}
      fill="currentColor"
    >
      {bars.map((bar, i) => (
        // One key scheme for lit and dim bars, so no two siblings share a key.
        <g key={i} className={i < lit[tone] ? undefined : "signal-dim"}>
          {bar}
        </g>
      ))}
      {marks[tone]}
    </svg>
  );
}
