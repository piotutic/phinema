// Views of the library the screens share: what to play next, what is in
// progress, genre and sort helpers.

import type { Item, Library, Title } from "../api/library";
import { isInProgress, isWatched } from "./progress";
import type { SortKey } from "../nav/router";

export function itemsByTitle(lib: Library): Map<number, Item[]> {
  const map = new Map<number, Item[]>();
  for (const it of lib.items) {
    if (it.titleId == null) continue;
    const list = map.get(it.titleId);
    if (list) list.push(it);
    else map.set(it.titleId, [it]);
  }
  return map;
}

const byEpisode = (a: Item, b: Item) => (a.season ?? 0) - (b.season ?? 0) || (a.episode ?? 0) - (b.episode ?? 0);
const lastUpdate = (i: Item) => i.progress?.updatedAt ?? 0;

/** S1:E2, or S1:E1–2 for a file of several episodes. */
export function episodeCode(item: Item): string {
  if (item.episode == null) return "";
  const range = item.episodeEnd != null && item.episodeEnd > item.episode ? `${item.episode}–${item.episodeEnd}` : String(item.episode);
  return item.season != null ? `S${item.season}:E${range}` : `E${range}`;
}

export type PlayTarget = { item: Item; resume: boolean; label: string };

/** What Play does for a title: resume, the next episode, or the start. */
export function playTarget(title: Pick<Title, "kind">, items: Item[]): PlayTarget | null {
  if (items.length === 0) return null;
  const inProgress = items.filter(isInProgress).sort((a, b) => lastUpdate(b) - lastUpdate(a))[0];
  if (title.kind === "movie") {
    if (inProgress) return { item: inProgress, resume: true, label: "Resume" };
    // Prefer the version with the most already on disk.
    const best = [...items].sort((a, b) => fraction2(b) - fraction2(a) || a.addedAt - b.addedAt)[0];
    return best ? { item: best, resume: false, label: "Play" } : null;
  }
  const eps = [...items].sort(byEpisode);
  if (inProgress) return { item: inProgress, resume: true, label: `Resume ${episodeCode(inProgress)}` };
  const watched = eps.filter(isWatched).sort((a, b) => lastUpdate(b) - lastUpdate(a))[0];
  // After a file of several episodes comes the one after its last.
  const last = watched && { ...watched, episode: Math.max(watched.episode ?? 0, watched.episodeEnd ?? 0) };
  const after = last ? eps.find((e) => byEpisode(e, last) > 0) : undefined;
  const item = after ?? eps[0];
  if (!item) return null;
  const code = episodeCode(item);
  return { item, resume: false, label: code ? `Play ${code}` : "Play" };
}

const fraction2 = (i: Item) => (i.size > 0 ? i.cached / i.size : 0);

export type ResumeEntry = { item: Item; title: Title | undefined };

/** Items in progress, newest first, one per title. */
export function continueWatching(lib: Library): ResumeEntry[] {
  const titles = new Map(lib.titles.map((t) => [t.id, t]));
  const seen = new Set<number>();
  const out: ResumeEntry[] = [];
  for (const item of lib.items.filter(isInProgress).sort((a, b) => lastUpdate(b) - lastUpdate(a))) {
    if (item.titleId != null) {
      if (seen.has(item.titleId)) continue;
      seen.add(item.titleId);
    }
    out.push({ item, title: item.titleId == null ? undefined : titles.get(item.titleId) });
  }
  return out;
}

/** Genres with how many titles carry them, most common first. */
export function genreCounts(titles: Title[]): [string, number][] {
  const counts = new Map<string, number>();
  for (const t of titles) for (const g of t.genres) counts.set(g, (counts.get(g) ?? 0) + 1);
  return [...counts].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
}

const collator = new Intl.Collator(undefined, { sensitivity: "base", numeric: true });

export function sortTitles(titles: Title[], sort: SortKey): Title[] {
  const list = [...titles];
  switch (sort) {
    case "recent":
      return list.sort((a, b) => b.addedAt - a.addedAt);
    case "az":
      return list.sort((a, b) => collator.compare(sortName(a.title), sortName(b.title)));
    case "year":
      return list.sort((a, b) => (b.year ?? -1) - (a.year ?? -1) || collator.compare(a.title, b.title));
    case "rating":
      return list.sort((a, b) => (b.rating ?? -1) - (a.rating ?? -1) || collator.compare(a.title, b.title));
  }
}

/** "The General" sorts under G. */
const sortName = (s: string) => s.replace(/^(the|a|an)\s+/i, "");

function normalize(s: string): string {
  return s
    .normalize("NFD")
    .replace(/[̀-ͯ]/g, "")
    .toLowerCase();
}

/** A name as plain words: "The.Film.1927" reads "the film 1927". */
function fileWords(s: string): string {
  return normalize(s)
    .replace(/[._\-[\](){}]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

/** A video or subtitle file's extension; a year or other dotted word is kept. */
const mediaExtension = /\.(mkv|mp4|m4v|avi|mov|wmv|webm|mpe?g|ts|m2ts|flv|ogv|3gp|srt|vtt|ass|ssa|sub|idx)$/i;

/** A path's base name without its extension. */
const baseName = (path: string) => (path.split(/[\\/]/).pop() ?? path).replace(mediaExtension, "");

type TitleEntry = { title: Title; names: string[]; words: string[][]; hay: string; files: string[] };

/** The library's searchable text, normalised once rather than per keystroke. */
export type SearchIndex = TitleEntry[];

export function searchIndex(lib: Library): SearchIndex {
  const files = new Map<number, string[]>();
  for (const it of lib.items) {
    if (it.titleId == null) continue;
    const list = files.get(it.titleId) ?? [];
    for (const s of [it.title, baseName(it.path)]) {
      const w = fileWords(s);
      if (w && !list.includes(w)) list.push(w);
    }
    files.set(it.titleId, list);
  }
  return lib.titles.map((t) => {
    const names = [t.title, t.localTitle].map(normalize);
    return {
      title: t,
      names,
      words: names.map((n) => n.split(/[^a-z0-9]+/)),
      hay: [...names, String(t.year ?? ""), ...t.genres.map(normalize)].join(" "),
      files: files.get(t.id) ?? [],
    };
  });
}

/** How well a title matches a search; 0 is no match. */
function searchScore(e: TitleEntry, q: string, terms: string[]): number {
  let best = 0;
  e.names.forEach((name, i) => {
    if (name.startsWith(q)) best = Math.max(best, 100);
    else if (e.words[i]?.some((w) => w.startsWith(q))) best = Math.max(best, 70);
    else if (name.includes(q)) best = Math.max(best, 50);
  });
  if (best) return best;
  return terms.every((term) => e.hay.includes(term)) ? 20 : 0;
}

export type SearchResults = {
  titles: Title[];
  /** Titles found only by the name of one of their files. */
  files: Title[];
};

export function searchLibrary(index: SearchIndex, query: string): SearchResults {
  const q = normalize(query.trim());
  if (!q) return { titles: [], files: [] };
  const terms = q.split(/\s+/);
  const fileTerms = fileWords(q).split(" ").filter(Boolean);
  const scored: { t: Title; s: number }[] = [];
  const files: Title[] = [];
  for (const e of index) {
    const s = searchScore(e, q, terms);
    if (s > 0) scored.push({ t: e.title, s });
    else if (fileTerms.length && e.files.some((f) => fileTerms.every((t) => f.includes(t)))) files.push(e.title);
  }
  return {
    titles: scored.sort((a, b) => b.s - a.s || b.t.addedAt - a.t.addedAt).map((x) => x.t),
    files: files.sort((a, b) => b.addedAt - a.addedAt),
  };
}
