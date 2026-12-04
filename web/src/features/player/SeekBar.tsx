import { useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { formatClock } from "../../shared/lib/format";

type Props = {
  time: number;
  duration: number;
  /** Browser buffer, seconds. */
  buffered: [number, number][];
  /** Downloaded parts of the file, fractions of its size. */
  downloaded: [number, number][];
  /** The position being picked (drag or keys), or null. */
  scrub: number | null;
  onScrub: (t: number | null) => void;
  onCommit: (t: number) => void;
  /** Enter with nothing picked. */
  onActivate: () => void;
  step: number;
  /** A preview frame URL for a time, or null where there is none. */
  preview: (t: number) => string | null;
  hoverPreview: boolean;
};

const pct = (x: number) => `${Math.max(0, Math.min(100, x * 100))}%`;

/**
 * The seek slider. Pointer: hover shows a preview, drag scrubs, release
 * seeks. Keys (remote included): Left/Right move a marker without seeking,
 * faster while held; Enter seeks there; Back or leaving the bar cancels.
 */
export function SeekBar(p: Props) {
  const bar = useRef<HTMLDivElement>(null);
  const [hover, setHover] = useState<number | null>(null);
  const dragging = useRef(false);
  const held = useRef(0);
  const d = p.duration > 0 ? p.duration : 0;
  const shown = p.scrub ?? p.time;

  const timeAt = (clientX: number) => {
    const r = bar.current?.getBoundingClientRect();
    if (!r || r.width === 0 || d === 0) return 0;
    return Math.max(0, Math.min(1, (clientX - r.left) / r.width)) * d;
  };

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (d === 0 || e.button !== 0) return;
    dragging.current = true;
    e.currentTarget.setPointerCapture(e.pointerId);
    p.onScrub(timeAt(e.clientX));
  };
  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    if (dragging.current) p.onScrub(timeAt(e.clientX));
    else if (e.pointerType === "mouse" && p.hoverPreview) setHover(timeAt(e.clientX));
  };
  const onPointerUp = (e: PointerEvent<HTMLDivElement>) => {
    if (!dragging.current) return;
    dragging.current = false;
    p.onCommit(timeAt(e.clientX));
  };
  const onPointerCancel = () => {
    dragging.current = false;
    p.onScrub(null);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (d === 0) return;
    const from = p.scrub ?? p.time;
    // Holding the key speeds up: 1x, then 3x, then 6x the step.
    held.current = e.repeat ? held.current + 1 : 0;
    const step = p.step * (held.current > 16 ? 6 : held.current > 6 ? 3 : 1);
    switch (e.key) {
      case "ArrowLeft":
        p.onScrub(Math.max(0, from - step));
        break;
      case "ArrowRight":
        p.onScrub(Math.min(d, from + step));
        break;
      case "Home":
        p.onScrub(0);
        break;
      case "End":
        p.onScrub(Math.max(0, d - 1));
        break;
      case "PageDown":
        p.onScrub(Math.max(0, from - d / 10));
        break;
      case "PageUp":
        p.onScrub(Math.min(d, from + d / 10));
        break;
      case "Enter":
      case " ":
        if (p.scrub !== null) p.onCommit(p.scrub);
        else p.onActivate();
        break;
      default:
        return;
    }
    e.preventDefault();
    e.stopPropagation();
  };

  const bubbleAt = p.scrub ?? hover;
  const image = bubbleAt !== null ? p.preview(bubbleAt) : null;
  const valueText = `${formatClock(shown)} of ${formatClock(d)}${p.scrub !== null ? ", press Enter to go there" : ""}`;

  return (
    <div
      className={p.scrub !== null ? "seek scrubbing" : "seek"}
      role="slider"
      tabIndex={0}
      aria-label="Seek"
      aria-valuemin={0}
      aria-valuemax={Math.round(d)}
      aria-valuenow={Math.round(shown)}
      aria-valuetext={valueText}
      data-nav-id="player:seek"
      onKeyDown={onKeyDown}
      onBlur={() => p.scrub !== null && !dragging.current && p.onScrub(null)}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerCancel}
      onPointerLeave={() => setHover(null)}
    >
      <div className="seek-track" ref={bar}>
        {p.downloaded.map(([s, e], i) => (
          <span key={`d${i}`} className="seek-downloaded" style={{ left: pct(s), width: pct(e - s) }} />
        ))}
        {d > 0 &&
          p.buffered.map(([s, e], i) => (
            <span key={`b${i}`} className="seek-buffered" style={{ left: pct(s / d), width: pct((e - s) / d) }} />
          ))}
        <span className="seek-played" style={{ width: pct(d ? p.time / d : 0) }} />
        {p.scrub !== null && <span className="seek-marker" style={{ left: pct(p.scrub / d) }} />}
        <span className="seek-knob" style={{ left: pct(d ? shown / d : 0) }} />
      </div>
      {bubbleAt !== null && d > 0 && (
        <div className="seek-bubble" style={{ left: `clamp(5.5rem, ${pct(bubbleAt / d)}, calc(100% - 5.5rem))` }} aria-hidden="true">
          {image && <img key={image} src={image} alt="" onError={(e) => (e.currentTarget.hidden = true)} />}
          <span>{formatClock(bubbleAt)}</span>
        </div>
      )}
    </div>
  );
}
