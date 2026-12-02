import { useEffect, useState } from "react";

export type Route =
  | { name: "library" }
  | { name: "play"; id: number }
  | { name: "settings" }
  | { name: "notFound" };

export const href = {
  library: "#/",
  play: (id: number) => `#/play/${id}`,
  settings: "#/settings",
};

export function parseHash(hash: string): Route {
  const path = hash.replace(/^#/, "") || "/";
  if (path === "/") return { name: "library" };
  if (path === "/settings") return { name: "settings" };
  const play = /^\/play\/(\d+)$/.exec(path);
  if (play?.[1]) return { name: "play", id: Number(play[1]) };
  return { name: "notFound" };
}

export function useRoute(): Route {
  const [route, setRoute] = useState(() => parseHash(window.location.hash));
  useEffect(() => {
    const onChange = () => setRoute(parseHash(window.location.hash));
    window.addEventListener("hashchange", onChange);
    return () => window.removeEventListener("hashchange", onChange);
  }, []);
  return route;
}

export function navigate(to: string): void {
  window.location.hash = to;
}
