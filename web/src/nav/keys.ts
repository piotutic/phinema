// The remote: arrows move focus, Enter activates (native), Back goes back.

import { useEffect, useRef } from "react";
import { goBack } from "../router";
import { topDialog } from "./focus";
import { move, type Direction } from "./spatial";

const directions: Record<string, Direction> = {
  ArrowLeft: "left",
  ArrowRight: "right",
  ArrowUp: "up",
  ArrowDown: "down",
};

/** keyCodes of the Back key on webOS (461) and Tizen (10009) remotes. */
const backKeyCodes = new Set([461, 10009]);

function isBackKey(e: KeyboardEvent): boolean {
  return (
    e.key === "Escape" ||
    e.key === "Backspace" ||
    e.key === "GoBack" ||
    e.key === "BrowserBack" ||
    backKeyCodes.has(e.keyCode)
  );
}

const textTypes = new Set(["text", "search", "url", "email", "password", "number", "tel", ""]);

function textField(el: EventTarget | null): HTMLInputElement | HTMLTextAreaElement | null {
  if (el instanceof HTMLTextAreaElement) return el;
  if (el instanceof HTMLInputElement && textTypes.has(el.getAttribute("type") ?? "")) return el;
  return null;
}

/**
 * Up and Down go to a field's suggestions only while it is being typed in
 * (data-editing) and what it holds starts a longer suggestion. Otherwise,
 * and on TVs without a suggestion list, they move between rows.
 */
function pickingSuggestion(field: HTMLInputElement | HTMLTextAreaElement | null): boolean {
  if (!(field instanceof HTMLInputElement) || !field.list || field.dataset.editing === undefined) return false;
  const typed = field.value.toLowerCase();
  if (!typed) return false;
  return [...field.list.options].some((o) => {
    const v = o.value.toLowerCase();
    return v !== typed && v.startsWith(typed);
  });
}

// Pages may take Back first (Home scrolls to the top before leaving).
const backHandlers: (() => boolean)[] = [];

/** Registers a Back handler for as long as the component is mounted. */
export function useBackHandler(handler: () => boolean): void {
  const ref = useRef(handler);
  ref.current = handler;
  useEffect(() => {
    const fn = () => ref.current();
    backHandlers.push(fn);
    return () => {
      backHandlers.splice(backHandlers.indexOf(fn), 1);
    };
  }, []);
}

export function back(): void {
  const dialog = topDialog();
  if (dialog) {
    // The same path the browser takes for Escape: Dialog listens for it.
    dialog.dispatchEvent(new Event("cancel", { cancelable: true }));
    return;
  }
  for (let i = backHandlers.length - 1; i >= 0; i--) {
    if (backHandlers[i]?.()) return;
  }
  goBack();
}

function onKeyDown(e: KeyboardEvent) {
  if (e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey) return;
  const field = textField(e.target);
  const dir = directions[e.key];
  if (dir) {
    if (field && (horizontalKey(dir) || field instanceof HTMLTextAreaElement)) return;
    if (pickingSuggestion(field)) return;
    if (e.target instanceof HTMLSelectElement) return;
    if (e.target instanceof HTMLInputElement && e.target.type === "range") return;
    // With nowhere to go, let the page scroll to show what is left.
    if (move(dir)) e.preventDefault();
    return;
  }
  if (isBackKey(e)) {
    if (e.key === "Backspace" && field) return;
    if (e.repeat) return;
    e.preventDefault();
    back();
  }
}

const horizontalKey = (d: Direction) => d === "left" || d === "right";

export function installRemote(): () => void {
  window.addEventListener("keydown", onKeyDown);
  return () => window.removeEventListener("keydown", onKeyDown);
}
