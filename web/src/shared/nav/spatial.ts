// Spatial navigation: arrow keys move focus to the nearest focusable element
// in that direction, so the whole app works with a TV remote.
//
// Rules, declared in markup:
// - data-nav-group="row": Left/Right stay inside the row while they can.
//   Coming back to a row from above or below lands on the element it had
//   last. With data-nav-wall (card rows) Right stops at the row's end;
//   Left at its start still leads out to the rail.
// - data-nav-group="column": the same, vertically.
// - data-nav-group="rail": entering it focuses the current page's entry;
//   Up/Down stay in it; leaving it to the right returns to where you were
//   in the page.
// - An open <dialog> is the only scope: focus never leaves it.
// - Text fields keep Left/Right (and textareas Up/Down) for editing.

import { focusables, focusElement, focusStart, isNavigable, topDialog } from "./focus";

export type Direction = "left" | "right" | "up" | "down";

const memory = new WeakMap<Element, HTMLElement>();
let lastInPage: HTMLElement | null = null;
let lastRect: DOMRect | null = null;

document.addEventListener("focusin", (e) => {
  const el = e.target;
  if (!(el instanceof HTMLElement)) return;
  for (let g = groupOf(el); g; g = groupOf(g)) memory.set(g, el);
  if (!el.closest("[data-nav-group='rail'], dialog")) {
    lastInPage = el;
    lastRect = el.getBoundingClientRect();
  }
});

/**
 * Focus fell back to the page body (the focused row was removed, say): pick
 * up where it was, on the nearest control still there.
 */
function recover(): boolean {
  if (lastInPage?.isConnected && isNavigable(lastInPage)) {
    focusElement(lastInPage);
    return true;
  }
  const main = document.getElementById("main");
  if (lastRect && main) {
    const cx = lastRect.left + lastRect.width / 2;
    const cy = lastRect.top + lastRect.height / 2;
    let best: HTMLElement | null = null;
    let bestDist = Infinity;
    for (const el of focusables(main)) {
      const r = el.getBoundingClientRect();
      const d = Math.hypot(r.left + r.width / 2 - cx, r.top + r.height / 2 - cy);
      if (d < bestDist) {
        bestDist = d;
        best = el;
      }
    }
    if (best) {
      focusElement(best);
      return true;
    }
  }
  return focusStart();
}

function groupOf(el: Element): HTMLElement | null {
  return el.parentElement?.closest<HTMLElement>("[data-nav-group]") ?? null;
}

const horizontal = (d: Direction) => d === "left" || d === "right";

/** Lower is better; null when `b` is not in direction `d` from `a`. */
function score(a: DOMRect, b: DOMRect, d: Direction): number | null {
  const acx = a.left + a.width / 2;
  const acy = a.top + a.height / 2;
  const bcx = b.left + b.width / 2;
  const bcy = b.top + b.height / 2;
  let along: number;
  let overlap: number;
  let offset: number;
  if (horizontal(d)) {
    const ahead = d === "right" ? bcx > acx + 1 && b.right > a.right - 1 : bcx < acx - 1 && b.left < a.left + 1;
    if (!ahead) return null;
    along = Math.max(0, d === "right" ? b.left - a.right : a.left - b.right);
    overlap = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
    offset = Math.abs(bcy - acy);
  } else {
    const ahead = d === "down" ? bcy > acy + 1 && b.bottom > a.bottom - 1 : bcy < acy - 1 && b.top < a.top + 1;
    if (!ahead) return null;
    along = Math.max(0, d === "down" ? b.top - a.bottom : a.top - b.bottom);
    overlap = Math.min(a.right, b.right) - Math.max(a.left, b.left);
    offset = Math.abs(bcx - acx);
  }
  const gap = overlap > 0 ? 0 : -overlap;
  return along + gap * 4 + offset * 0.3;
}

function nearest(from: HTMLElement, candidates: HTMLElement[], d: Direction): HTMLElement | null {
  const a = from.getBoundingClientRect();
  let best: HTMLElement | null = null;
  let bestScore = Infinity;
  for (const el of candidates) {
    if (el === from) continue;
    const s = score(a, el.getBoundingClientRect(), d);
    if (s !== null && s < bestScore) {
      bestScore = s;
      best = el;
    }
  }
  return best;
}

/** Where focus lands when it enters `group` from outside. */
function entry(group: HTMLElement, fallback: HTMLElement, all: HTMLElement[]): HTMLElement {
  if (group.dataset.navGroup === "rail") {
    const current = group.querySelector<HTMLElement>("[aria-current='page']");
    if (current && isNavigable(current)) return current;
  }
  const remembered = memory.get(group);
  if (remembered?.isConnected && all.includes(remembered)) return remembered;
  return fallback;
}

/** Moves focus one step. Returns false when there is nowhere to go. */
export function move(d: Direction): boolean {
  const dialog = topDialog();
  const root: ParentNode = dialog ?? document;
  const all = focusables(root);
  const cur = document.activeElement instanceof HTMLElement ? document.activeElement : null;

  if (!cur || cur === document.body || !root.contains(cur) || !all.includes(cur)) {
    if (dialog) {
      const first = all[0];
      if (first) focusElement(first);
      return Boolean(first);
    }
    return recover();
  }

  const group = groupOf(cur);
  if (group) {
    const kind = group.dataset.navGroup;
    // The rail is a tab bar along the bottom on phones.
    const flat = kind === "row" || (kind === "rail" && group.clientWidth > group.clientHeight);
    const alongGroup = flat ? horizontal(d) : !horizontal(d);
    if (alongGroup) {
      const inside = nearest(cur, all.filter((el) => groupOf(el) === group), d);
      if (inside) {
        focusElement(inside);
        return true;
      }
      // The end of a card row is a wall; its start lets you out to the rail.
      if (d === "right" && group.hasAttribute("data-nav-wall")) return true;
      // The rail's ends are walls too.
      if (kind === "rail") return true;
    }
    if (kind === "rail" && d === "right" && lastInPage?.isConnected && all.includes(lastInPage)) {
      focusElement(lastInPage);
      return true;
    }
  }

  let target = nearest(cur, all.filter((el) => !group || !group.contains(el)), d);
  if (!target) return false;
  const targetGroup = groupOf(target);
  if (targetGroup && targetGroup !== group && !targetGroup.contains(cur)) {
    target = entry(targetGroup, target, all);
  }
  focusElement(target);
  return true;
}
