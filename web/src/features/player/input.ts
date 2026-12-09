// How the player listens: when its controls show and hide, the keyboard and
// TV remote (with the app's spatial navigation), media keys, and touch.
//
// Keys, when no control has focus (the controls are hidden, or were shown
// by the mouse):
//   Left/Right   seek by the skip length
//   Up/Down      volume on a computer with a mouse; elsewhere they show the
//                controls and focus Play
//   Enter        play/pause, and show the controls with Play focused
//   Space        play/pause
// With a control focused, arrows move between controls (spatial navigation)
// and the seek bar scrubs with Left/Right until Enter. Shortcuts work
// anywhere in the player: K, M, F, C, N, P, <, >, 0-9, Home, End, ?.
// Back (Escape, Backspace, the remote's Back) closes a menu, then hides the
// controls, then leaves; that order lives in the Player's Back handler.

import { useCallback, useEffect, useRef, useState, type PointerEvent as ReactPointerEvent, type RefObject } from "react";
import { topDialog } from "../../shared/nav/focus";
import { closedPanel } from "./Panel";

const HIDE_AFTER_MS = 3200;

/**
 * Controls show on any input and hide after a few quiet seconds unless
 * `keepOpen` (paused, a menu open, hovering, scrubbing). Hiding moves focus
 * off the controls onto the player itself.
 */
export function useAutoHide(root: RefObject<HTMLElement | null>, keepOpen: boolean) {
  const [visible, setVisible] = useState(true);
  const timer = useRef(0);
  const keep = useRef(keepOpen);
  keep.current = keepOpen;

  const arm = useCallback(() => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => {
      if (!keep.current) setVisible(false);
    }, HIDE_AFTER_MS);
  }, []);
  const wake = useCallback(() => {
    setVisible(true);
    arm();
  }, [arm]);
  const hide = useCallback(() => {
    window.clearTimeout(timer.current);
    setVisible(false);
  }, []);

  useEffect(() => {
    if (!keepOpen) arm();
  }, [keepOpen, arm]);

  useEffect(() => {
    const el = root.current;
    if (!el) return;
    let x = -1;
    let y = -1;
    const onMove = (e: PointerEvent) => {
      if (e.pointerType !== "mouse") return;
      // Some TVs and mice send moves without moving.
      if (Math.abs(e.clientX - x) + Math.abs(e.clientY - y) < 3) return;
      x = e.clientX;
      y = e.clientY;
      wake();
    };
    el.addEventListener("pointermove", onMove);
    return () => {
      el.removeEventListener("pointermove", onMove);
      window.clearTimeout(timer.current);
    };
  }, [root, wake]);

  useEffect(() => {
    const el = root.current;
    const active = document.activeElement;
    if (visible || !el || !(active instanceof HTMLElement) || !active.closest(".player-chrome")) return;
    el.focus({ preventScroll: true });
  }, [visible, root]);

  return { visible, wake, hide };
}

export type KeyActions = {
  toggle: () => void;
  play: () => void;
  pause: () => void;
  stop: () => void;
  seekBy: (delta: number) => void;
  seekTo: (t: number) => void;
  volumeBy: (delta: number) => void;
  toggleMute: () => void;
  toggleFullscreen: () => void;
  toggleSubtitles: () => void;
  speedStep: (dir: 1 | -1) => void;
  next: (() => void) | null;
  previous: (() => void) | null;
  toggleShortcuts: () => void;
  /** Show the controls; with focus, Play gets it. */
  show: (focus: boolean) => void;
};

type KeyState = {
  actions: KeyActions;
  visible: boolean;
  skip: number;
  duration: number;
  arrowsSetVolume: boolean;
};

/** Legacy keyCodes of media keys on keyboards and TV remotes (webOS, Tizen, Fire TV). */
const mediaKeyCodes: Record<number, string> = {
  179: "MediaPlayPause",
  10252: "MediaPlayPause",
  415: "MediaPlay",
  19: "MediaPause",
  178: "MediaStop",
  413: "MediaStop",
  176: "MediaTrackNext",
  177: "MediaTrackPrevious",
  417: "MediaFastForward",
  412: "MediaRewind",
};

function keyName(e: KeyboardEvent): string {
  if (e.key.startsWith("Media")) return e.key;
  const legacy = mediaKeyCodes[e.keyCode];
  if (legacy && (e.key === "Unidentified" || e.key === "" || e.key === "Pause")) return legacy;
  return e.key;
}

function isTyping(el: Element): boolean {
  return (
    (el instanceof HTMLElement && el.isContentEditable) ||
    el instanceof HTMLTextAreaElement ||
    el instanceof HTMLSelectElement ||
    (el instanceof HTMLInputElement && el.type !== "range")
  );
}

/** Keyboard, remote and media keys, ahead of spatial navigation. */
export function usePlayerKeys(state: KeyState): void {
  const ref = useRef(state);
  ref.current = state;

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey) return;
      const t = e.target instanceof Element ? e.target : null;
      if (t && isTyping(t)) return;
      // Another modal (from elsewhere in the app) owns the keys.
      const modal = topDialog();
      if (modal && !modal.classList.contains("player-panel")) return;
      const { actions: a, visible, skip, duration, arrowsSetVolume } = ref.current;
      const key = keyName(e);
      const inPanel = Boolean(t?.closest(".player-panel"));
      const onSlider = Boolean(t?.closest("[role='slider']"));
      const onControl = !inPanel && Boolean(t?.closest(".player-chrome, .next-card"));

      const done = () => {
        e.preventDefault();
        e.stopPropagation();
      };
      const run = (fn: () => void) => {
        done();
        fn();
        a.show(false);
      };

      // Media keys, wherever focus is.
      switch (key) {
        case "MediaPlayPause":
          return run(a.toggle);
        case "MediaPlay":
          return run(a.play);
        case "MediaPause":
          return run(a.pause);
        case "MediaStop":
          done();
          return a.stop();
        case "MediaFastForward":
          return run(() => a.seekBy(skip * 3));
        case "MediaRewind":
          return run(() => a.seekBy(-skip * 3));
        case "MediaTrackNext":
          if (a.next) run(a.next);
          return;
        case "MediaTrackPrevious":
          if (a.previous) run(a.previous);
          return;
      }

      // Shortcuts: letters anywhere; digits, Home and End outside menus and sliders.
      const letter = key.length === 1 ? key.toLowerCase() : "";
      switch (letter) {
        case "k":
          return run(a.toggle);
        case "m":
          return run(a.toggleMute);
        case "f":
          return run(a.toggleFullscreen);
        case "c":
          return run(a.toggleSubtitles);
        case "n":
          if (a.next) run(a.next);
          return;
        case "p":
          if (a.previous) run(a.previous);
          return;
        case "<":
          return run(() => a.speedStep(-1));
        case ">":
          return run(() => a.speedStep(1));
        case "?":
          done();
          return a.toggleShortcuts();
      }
      if (inPanel || onSlider) return;
      if (/^[0-9]$/.test(key) && duration > 0) return run(() => a.seekTo((duration * Number(key)) / 10));
      if (key === "Home") return run(() => a.seekTo(0));
      if (key === "End" && duration > 0) return run(() => a.seekTo(Math.max(0, duration - 1)));

      // A focused control: the native button and spatial navigation take it.
      if (onControl) {
        a.show(false);
        return;
      }

      // The player itself has focus.
      switch (key) {
        case " ":
          return run(a.toggle);
        case "Enter":
          done();
          a.toggle();
          return a.show(true);
        case "ArrowLeft":
          return run(() => a.seekBy(-skip));
        case "ArrowRight":
          return run(() => a.seekBy(skip));
        case "ArrowUp":
        case "ArrowDown":
          done();
          if (visible && arrowsSetVolume) {
            a.volumeBy(key === "ArrowUp" ? 0.05 : -0.05);
            return a.show(false);
          }
          return a.show(true);
      }
    };
    // Capture: ahead of spatial navigation, which skips prevented events.
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);
}

const DOUBLE_TAP_MS = 320;

/**
 * The area behind the controls. Mouse: click plays or pauses, double-click
 * toggles fullscreen; a click that closes an open menu does nothing else.
 * Touch: tap shows or hides the controls, double-tap on the left or right
 * third skips.
 */
export function useSurface(opts: {
  visible: boolean;
  wake: () => void;
  hide: () => void;
  toggle: () => void;
  skip: (dir: 1 | -1) => void;
  fullscreen: () => void;
}) {
  const ref = useRef(opts);
  ref.current = opts;
  const last = useRef({ at: 0, side: 0, type: "" });
  const skipDouble = useRef(-Infinity);

  const onPointerUp = useCallback((e: ReactPointerEvent<HTMLElement>) => {
    const o = ref.current;
    if (e.button !== 0) return;
    // A press that closed a menu only closes the menu.
    if (closedPanel(e.pointerId)) {
      skipDouble.current = performance.now();
      return;
    }
    if (e.pointerType === "mouse") {
      last.current.type = "mouse";
      o.toggle();
      o.wake();
      return;
    }
    const r = e.currentTarget.getBoundingClientRect();
    const x = (e.clientX - r.left) / r.width;
    const side = x < 1 / 3 ? -1 : x > 2 / 3 ? 1 : 0;
    const now = performance.now();
    const prev = last.current;
    last.current = { at: now, side, type: e.pointerType };
    if (side !== 0 && prev.side === side && now - prev.at < DOUBLE_TAP_MS) {
      o.skip(side === 1 ? 1 : -1);
      o.wake();
      return;
    }
    if (o.visible) o.hide();
    else o.wake();
  }, []);

  const onDoubleClick = useCallback(() => {
    // A double click whose first click closed a menu is that click and one more, not a pair.
    if (performance.now() - skipDouble.current < 600) return;
    if (last.current.type === "mouse") ref.current.fullscreen();
  }, []);

  return { onPointerUp, onDoubleClick };
}
