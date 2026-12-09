// Typed wrappers for the library endpoints: items, titles, torrents,
// matching and progress.

import { enc, json, jsonBody, request } from "./client";

export type Progress = { position: number; duration: number; updatedAt: number };

/**
 * How quickly an item would start: its start is on disk, the swarm is healthy,
 * slow, empty, or not known yet.
 */
export type Health = "ready" | "good" | "slow" | "unavailable" | "unknown";

export type Item = {
  id: number;
  infoHash: string;
  fileIndex: number;
  title: string;
  year: number | null;
  health: Health;
  /** null when no tracker has answered; 0 means nobody is seeding. */
  seeders: number | null;
  /** Unix seconds of the last tracker check; 0 for never. */
  swarmCheckedAt: number;
  /** Bytes per second of the last real download; 0 when unknown. */
  speed: number;
  kind: "movie" | "episode";
  season: number | null;
  episode: number | null;
  /** The last episode of a file holding several, such as S01E01E02. */
  episodeEnd?: number;
  path: string;
  size: number;
  cached: number;
  pinned: boolean;
  thumbUrl: string | null;
  streamUrl: string;
  addedAt: number;
  progress: Progress | null;
  peers: number;
  /** The title (movie or show) the file belongs to. */
  titleId: number | null;
  /** The next episode of the same show that has a file. */
  nextId: number | null;
};

/**
 * How a title relates to TMDB: waiting to be looked up, matched automatically
 * or by hand, looked up without a confident result, failed, or unmatched by
 * the user (it then keeps its parsed name).
 */
export type MatchState = "pending" | "matched" | "manual" | "none" | "failed" | "unmatched";

/** A movie, or a show whose items are its episodes. Image URLs are Phinema's own. */
export type Title = {
  id: number;
  kind: "movie" | "show";
  /** TMDB's title once matched, else the name parsed from the files. */
  title: string;
  year: number | null;
  /** The name and year parsed from the files, or as corrected by the user. */
  localTitle: string;
  localYear: number | null;
  overview: string;
  /** Minutes; for a show, a typical episode's. */
  runtime: number | null;
  genres: string[];
  /** TMDB's average vote, 0 to 10. */
  rating: number | null;
  posterUrl: string | null;
  backdropUrl: string | null;
  match: MatchState;
  provider: string;
  providerId: number | null;
  itemCount: number;
  /** When the newest item was added. */
  addedAt: number;
  /** Shows only: seasons and episodes known, and episodes with a file. */
  seasonCount?: number;
  episodeCount?: number;
  availableEpisodeCount?: number;
};

export type CastMember = { name: string; character: string; photoUrl: string | null };

export type Episode = {
  episode: number;
  name: string;
  overview: string;
  /** YYYY-MM-DD */
  airDate: string | null;
  runtime: number | null;
  stillUrl: string | null;
  /** Items that are this episode; empty when there is no file for it. */
  itemIds: number[];
};

export type Season = { season: number; episodes: Episode[] };

export type TitleDetail = Title & {
  cast: CastMember[];
  items: Item[];
  /** Shows only. */
  seasons?: Season[];
};

/** A TMDB entry offered when fixing a match. */
export type MatchCandidate = {
  providerId: number;
  title: string;
  originalTitle: string;
  year: number | null;
  overview: string;
  posterUrl: string | null;
};

/** null clears the year. */
export type TitlePatch = { title?: string; year?: number | null };

export type Pending = {
  infoHash: string;
  name: string;
  peers: number;
  addedAt: number;
};

export type Library = { items: Item[]; pending: Pending[]; titles: Title[] };
export type AddResult = { infoHash: string; name: string; ready: boolean };

export type ItemPatch = {
  title?: string;
  pinned?: boolean;
  /** Makes the file an episode of a show in the library. */
  episodeOf?: { titleId: number; season: number; episode: number };
};

export const api = {
  library: () => json<Library>("/api/library"),

  /**
   * The library, or null while it still has the ETag given: an unchanged
   * library costs a 304 and no parsing.
   */
  libraryIfChanged: async (etag: string | null): Promise<{ library: Library; etag: string | null } | null> => {
    const res = await request("/api/library", { ifNoneMatch: etag ?? undefined });
    if (res.status === 304) return null;
    return { library: (await res.json()) as Library, etag: res.headers.get("ETag") };
  },

  addMagnet: (magnet: string) =>
    json<AddResult>("/api/torrents", { method: "POST", ...jsonBody({ magnet }) }),

  addTorrentFile: (file: Blob) =>
    json<AddResult>("/api/torrents", {
      method: "POST",
      body: file,
      contentType: "application/x-bittorrent",
    }),

  removeTorrent: async (infoHash: string) => {
    await request(`/api/torrents/${enc(infoHash)}`, { method: "DELETE" });
  },

  item: (id: number) => json<Item>(`/api/items/${id}`),

  updateItem: (id: number, patch: ItemPatch) =>
    json<Item>(`/api/items/${id}`, { method: "PATCH", ...jsonBody(patch) }),

  removeItem: async (id: number) => {
    await request(`/api/items/${id}`, { method: "DELETE" });
  },

  /** `keepalive` lets the report outlive the page (pagehide / navigation). */
  saveProgress: async (id: number, position: number, duration: number, keepalive = false) => {
    await request(`/api/items/${id}/progress`, {
      method: "PUT",
      ...jsonBody({ position, duration }),
      keepalive,
    });
  },

  title: (id: number) => json<TitleDetail>(`/api/titles/${id}`),

  /** Removes a title with all its files and their cached data. */
  removeTitle: async (id: number) => {
    await request(`/api/titles/${id}`, { method: "DELETE" });
  },

  /** Corrects the name or year; the title is then looked up again. */
  updateTitle: (id: number, patch: TitlePatch) =>
    json<TitleDetail>(`/api/titles/${id}`, { method: "PATCH", ...jsonBody(patch) }),

  /** TMDB entries for a manual fix; the query defaults to the title's parsed name. */
  matches: (id: number, query?: string, year?: number) => {
    const params = new URLSearchParams();
    if (query) params.set("q", query);
    if (year !== undefined) params.set("year", String(year));
    const qs = params.toString();
    return json<{ candidates: MatchCandidate[] }>(`/api/titles/${id}/matches${qs ? `?${qs}` : ""}`);
  },

  applyMatch: (id: number, providerId: number) =>
    json<TitleDetail>(`/api/titles/${id}/match`, { method: "PUT", ...jsonBody({ providerId }) }),

  unmatch: (id: number) => json<TitleDetail>(`/api/titles/${id}/match`, { method: "DELETE" }),

  /** Queues the title to be fetched (or looked up) again in the background. */
  refreshTitle: (id: number) => json<TitleDetail>(`/api/titles/${id}/refresh`, { method: "POST" }),
};
