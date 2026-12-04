// Small pieces of the player's chrome: buttons, volume, time, the stats chip.

import { useRef, type KeyboardEvent, type PointerEvent, type ReactNode, type Ref } from "react";
import type { ItemStats } from "../../shared/api/playback";
import { Icon, type IconName } from "../../shared/ui/Icons";
import { formatClock, formatRate, peersText } from "../../shared/lib/format";

type RoundProps = {
  icon: IconName;
  label: string;
  onClick: () => void;
  big?: boolean;
  pressed?: boolean;
  /** Marks the button that opens a panel, so clicking it again does not reopen it. */
  panel?: string;
  expanded?: boolean;
  navId?: string;
  buttonRef?: Ref<HTMLButtonElement>;
};

export function RoundButton({ icon, label, onClick, big, pressed, panel, expanded, navId, buttonRef }: RoundProps) {
  return (
    <button
      ref={buttonRef}
      type="button"
      className={big ? "round-btn big" : "round-btn"}
      aria-label={label}
      title={label}
      aria-pressed={pressed}
      aria-haspopup={panel ? "dialog" : undefined}
      aria-expanded={panel ? expanded : undefined}
      data-panel-toggle={panel}
      data-nav-id={navId}
      onClick={onClick}
    >
      <Icon name={icon} />
    </button>
  );
}

type TextProps = {
  icon?: IconName;
  label: string;
  /** Visible text when it differs from the accessible label. */
  children?: ReactNode;
  onClick: () => void;
  panel: string;
  expanded: boolean;
};

/** A labelled button that opens a menu (Episodes, Subtitles, Audio, speed). */
export function MenuButton({ icon, label, children, onClick, panel, expanded }: TextProps) {
  return (
    <button
      type="button"
      className={icon ? "text-btn has-icon" : "text-btn"}
      aria-label={label}
      title={label}
      aria-haspopup="dialog"
      aria-expanded={expanded}
      data-panel-toggle={panel}
      data-nav-id={`player:${panel}`}
      onClick={onClick}
    >
      {icon && <Icon name={icon} />}
      <span className="text-btn-label">{children ?? label}</span>
    </button>
  );
}

type VolumeProps = {
  volume: number;
  muted: boolean;
  setVolume: (v: number) => void;
  setMuted: (m: boolean) => void;
  /** False where only the hardware sets volume (iOS): only mute is offered. */
  slider: boolean;
};

export function Volume({ volume, muted, setVolume, setMuted, slider }: VolumeProps) {
  const track = useRef<HTMLDivElement>(null);
  const dragging = useRef(false);
  const level = muted ? 0 : volume;
  const icon: IconName = level === 0 ? "muted" : level < 0.5 ? "volumeLow" : "volume";

  const at = (x: number) => {
    const r = track.current?.getBoundingClientRect();
    return r && r.width ? Math.max(0, Math.min(1, (x - r.left) / r.width)) : level;
  };
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = { ArrowLeft: -0.05, ArrowRight: 0.05, PageDown: -0.2, PageUp: 0.2 }[e.key];
    if (step !== undefined) setVolume(level + step);
    else if (e.key === "Home") setVolume(0);
    else if (e.key === "End") setVolume(1);
    else if (e.key === "Enter" || e.key === " ") setMuted(!muted);
    else return;
    e.preventDefault();
    e.stopPropagation();
  };
  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    dragging.current = true;
    e.currentTarget.setPointerCapture(e.pointerId);
    setVolume(at(e.clientX));
  };

  return (
    <div className="volume">
      <RoundButton icon={icon} label={muted ? "Unmute" : "Mute"} onClick={() => setMuted(!muted)} navId="player:mute" />
      {slider && (
        <div
          className="volume-slider"
          role="slider"
          tabIndex={0}
          aria-label="Volume"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(level * 100)}
          aria-valuetext={muted ? "Muted" : `${Math.round(level * 100)}%`}
          onKeyDown={onKeyDown}
          onPointerDown={onPointerDown}
          onPointerMove={(e) => dragging.current && setVolume(at(e.clientX))}
          onPointerUp={() => (dragging.current = false)}
          onPointerCancel={() => (dragging.current = false)}
        >
          <div className="volume-track" ref={track}>
            <span style={{ width: `${level * 100}%` }} />
          </div>
        </div>
      )}
    </div>
  );
}

/** Elapsed and total, or elapsed and remaining; pressing it switches. */
export function TimeButton({ time, duration, remaining, onToggle }: { time: number; duration: number; remaining: boolean; onToggle: () => void }) {
  const total = duration > 0 ? (remaining ? `−${formatClock(duration - time)}` : formatClock(duration)) : "--:--";
  return (
    <button
      type="button"
      className="time-btn"
      onClick={onToggle}
      aria-label={`${formatClock(time)} ${remaining ? "played, " + formatClock(Math.max(0, duration - time)) + " left" : "of " + formatClock(duration)}. Show ${remaining ? "total time" : "time left"}`}
    >
      {formatClock(time)} <em>/ {total}</em>
    </button>
  );
}

export function StatsChip({ stats, ahead, mode }: { stats: ItemStats | null; ahead: number; mode: string | null }) {
  if (!stats) return null;
  return (
    <div className="player-stats" role="status" aria-label="Download">
      {mode && <span>{mode}</span>}
      <span>
        <i className={stats.peers > 0 ? "dot" : "dot off"} aria-hidden="true" />
        {peersText(stats.peers)}
      </span>
      <span>{formatRate(stats.downloadRate)}</span>
      <span>{Math.floor(ahead)} s buffered</span>
    </div>
  );
}
