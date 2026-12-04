// Search over the library: titles by name, year and genre, and titles found
// only by the name of one of their files.

import type { Library, Title } from "../../shared/api/library";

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
