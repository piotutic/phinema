// Focus helpers shared by spatial navigation, dialogs and route changes.

let lastInput: "keyboard" | "pointer" = "pointer";

window.addEventListener("keydown", () => (lastInput = "keyboard"), true);
window.addEventListener("pointerdown", () => (lastInput = "pointer"), true);

const usingKeyboard = () => lastInput === "keyboard";

const reducedMotion = () => window.matchMedia("(prefers-reduced-motion: reduce)").matches;

export const scrollBehavior = (): ScrollBehavior => (reducedMotion() ? "auto" : "smooth");

const FOCUSABLE = [
  "a[href]",
  "button:not([disabled])",
  "input:not([disabled]):not([type=hidden])",
  "select:not([disabled])",
  "textarea:not([disabled])",
  "video[controls]",
  "[tabindex]:not([tabindex='-1'])",
].join(",");

export function isNavigable(el: HTMLElement): boolean {
  if (el.closest("[inert], [hidden], [data-nav-skip]")) return false;
  const r = el.getBoundingClientRect();
  if (r.width === 0 || r.height === 0) return false;
  return getComputedStyle(el).visibility !== "hidden";
}

export function focusables(root: ParentNode): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(FOCUSABLE)].filter(isNavigable);
}

/** The open modal on top, which owns all focus while it is open. */
export function topDialog(): HTMLDialogElement | null {
  return [...document.querySelectorAll<HTMLDialogElement>("dialog[open]")].at(-1) ?? null;
}

/**
 * Focuses an element and brings it into view. Containers marked
 * data-nav-reveal="manual" scroll themselves (see Home).
 */
export function focusElement(el: HTMLElement): void {
  const opts: FocusOptions & { focusVisible?: boolean } = { preventScroll: true };
  if (usingKeyboard()) opts.focusVisible = true;
  el.focus(opts);
  if (!el.closest("[data-nav-reveal='manual']")) {
    el.scrollIntoView({ block: "nearest", inline: "nearest", behavior: scrollBehavior() });
  }
}

/** Where a page wants focus to start: [data-autofocus], else its first control. */
export function focusStart(root: ParentNode = document.getElementById("main") ?? document): boolean {
  const preferred = [...root.querySelectorAll<HTMLElement>("[data-autofocus]")].find(isNavigable);
  const el = preferred ?? firstControl(root);
  if (!el) return false;
  focusElement(el);
  return true;
}

/**
 * The first control, passing over text fields: focusing one on arrival can
 * pop up a TV's on-screen keyboard.
 */
function firstControl(root: ParentNode): HTMLElement | undefined {
  const all = focusables(root);
  return all.find((el) => !(el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement)) ?? all[0];
}

// Focus memory per history entry, so Back lands where you left.
const saved = new Map<string, string>();

export function rememberFocus(key: string): void {
  const el = document.activeElement;
  const id = el instanceof HTMLElement ? el.closest<HTMLElement>("[data-nav-id]")?.dataset.navId : undefined;
  if (id) saved.set(key, id);
}

/**
 * Restores the remembered element of an entry, or the page's start. Content
 * may still be loading, so it keeps looking for a short while.
 */
export function restoreFocus(key: string): () => void {
  const id = saved.get(key);
  const started = performance.now();
  let timer = 0;
  const attempt = () => {
    const waited = performance.now() - started;
    if (topDialog()) return;
    const main = document.getElementById("main");
    if (!main) return;
    // Something inside the page was focused meanwhile (a click, an autofocus).
    if (main.contains(document.activeElement) && document.activeElement !== main) return;
    const remembered = id ? document.querySelector<HTMLElement>(`[data-nav-id="${CSS.escape(id)}"]`) : null;
    const preferred = [...main.querySelectorAll<HTMLElement>("[data-autofocus]")].find(isNavigable);
    // Wait a little for the remembered element, then for the page's
    // preferred start, then take its first control.
    let el: HTMLElement | undefined;
    if (remembered && isNavigable(remembered)) el = remembered;
    else if (id && waited < 700) el = undefined;
    else if (preferred) el = preferred;
    else if (waited > 400) el = firstControl(main);
    if (el) focusElement(el);
    else if (waited < 3000) timer = window.setTimeout(attempt, 40);
  };
  timer = window.setTimeout(attempt, 0);
  return () => window.clearTimeout(timer);
}
