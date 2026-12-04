import { useSyncExternalStore } from "react";

// Whether the Add dialog is open. It can be opened from the rail, the empty
// library and the Activity page, so it lives outside any one screen.

let addOpen = false;
const listeners = new Set<() => void>();

function set(v: boolean) {
  addOpen = v;
  for (const l of listeners) l();
}

export const openAdd = () => set(true);
export const closeAdd = () => set(false);

export function useAddOpen(): boolean {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => addOpen,
  );
}
