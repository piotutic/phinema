import { useSyncExternalStore } from "react";

// Short confirmations and failures that are not tied to a form field.

export type Toast = { id: number; text: string; kind: "info" | "error" };

let toasts: Toast[] = [];
let next = 1;
const listeners = new Set<() => void>();

function emit(list: Toast[]) {
  toasts = list;
  for (const l of listeners) l();
}

export function toast(text: string, kind: Toast["kind"] = "info"): void {
  const id = next++;
  emit([...toasts.slice(-2), { id, text, kind }]);
  window.setTimeout(() => emit(toasts.filter((t) => t.id !== id)), kind === "error" ? 6000 : 3500);
}

export function useToasts(): Toast[] {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => toasts,
  );
}
