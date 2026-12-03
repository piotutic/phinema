// Typed wrappers for every backend endpoint. Each call throws an ApiError whose
// message is the server's `error` field when the request fails.

export type Progress = { position: number; duration: number; updatedAt: number };

export type Item = {
  id: number;
  infoHash: string;
  fileIndex: number;
  title: string;
  year: number | null;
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
export type Status = {
  cacheUsed: number;
  cacheLimit: number;
  ffmpeg: boolean;
  /** ffmpeg and ffprobe are present: media info, subtitles and previews work. */
  media: boolean;
  /** Files the browser can't play can be converted while they play. */
  conversion: boolean;
  // Started without DHT and trackers (development): ordinary torrents find no peers.
  offline: boolean;
  version: string;
  /** A TMDB key is set. */
  metadataEnabled: boolean;
  /** Titles waiting to be matched or fetched. */
  metadataPending: number;
  /** Why lookups stopped (such as a refused key), or "". */
  metadataError: string;
  /** A problem with the library the owner should know of, or "". */
  libraryNotice?: string;
};

/** Whether a browser can play something as it is: "maybe" depends on the browser. */
export type Verdict = "yes" | "maybe" | "no";
export type Hint = { verdict: Verdict; reason: string | null };

export type VideoStream = {
  index: number;
  codec: string;
  profile: string;
  width: number;
  height: number;
  frameRate: number;
  bitDepth: number;
  pixelFormat: string;
  hdr: string | null;
  direct: Hint;
};

export type AudioStream = {
  index: number;
  codec: string;
  profile: string;
  channels: number;
  channelLayout: string;
  /** BCP 47, such as "en" or "pt-BR". */
  language: string | null;
  title: string;
  default: boolean;
  direct: Hint;
};

export type SubtitleTrack = {
  /** "e<stream index>" for embedded tracks, "s<file index>" for subtitle files. */
  id: string;
  source: "embedded" | "file";
  codec: string;
  kind: "text" | "image" | "unknown";
  /** Can become WebVTT. */
  supported: boolean;
  /** Can be fetched now; embedded text tracks are extracted as they are fetched. */
  ready: boolean;
  language: string | null;
  title: string;
  default: boolean;
  forced: boolean;
  hearingImpaired: boolean;
  url: string | null;
};

export type Extraction = {
  state: "none" | "running" | "ready" | "failed";
  /** 0 to 1: how far into the file the running extraction has read. */
  progress: number;
  error: string | null;
};

/** Where the player is and what it has of a track being extracted. */
export type SubtitleCursor = { at: number; run: string; from: number; player: string };

/** A subtitle track, whole, or the cues extracted since a cursor. */
export type SubtitlePart = {
  text: string;
  complete: boolean;
  /** The cursor to send next. */
  run: string;
  next: number;
  /** Seconds into the file extraction has read. */
  reached: number;
  /** "queued" behind other extractions, "running", or "done": read to the end. */
  state: string;
};

/** GET /api/items/{id}/media. Durations in seconds. */
export type MediaInfo = {
  container: string;
  duration: number | null;
  bitrate: number | null;
  video: VideoStream | null;
  audio: AudioStream[];
  subtitles: SubtitleTrack[];
  direct: { verdict: Verdict; reasons: string[] };
  /** Null when the file has no embedded text subtitles. */
  subtitleExtraction: Extraction | null;
  /** Spacing of seek preview frames in seconds. */
  previewInterval: number;
};

/** Picture quality: the file's own, or converted to at most that many lines. */
export type Quality = "original" | "1080p" | "720p" | "480p";

/**
 * A conversion session: the file from `start` on, as HLS. Times are in
 * seconds of the file; the session's own time 0 is at `start`.
 */
export type ConversionSession = {
  id: string;
  itemId: number;
  playlistUrl: string;
  /** Where the output begins; for copied video, the keyframe at or before the time asked for. */
  start: number;
  video: "copy" | "transcode";
  audio: "copy" | "transcode" | "none";
  /** The height a transcode is capped to; null keeps the source's. */
  height: number | null;
  state: "starting" | "running" | "done" | "failed";
  /** The playlist lists a segment: playback can start. */
  ready: boolean;
  /** What can be played without a new session: deleted before, not made yet after. */
  from: number;
  to: number;
  /** Why it cannot keep up with playback, if it cannot. */
  slow: "download" | "conversion" | null;
  error: string | null;
};

/** POST /api/items/{id}/sessions. null audio is the file's default track. */
export type SessionRequest = { start: number; audio: number | null; quality: Quality; replace: string | null };

/** GET /api/items/{id}/stats. Rates in bytes per second. */
export type ItemStats = {
  loaded: boolean;
  peers: number;
  seeders: number;
  downloadRate: number;
  uploadRate: number;
  size: number;
  completed: number;
  /** Downloaded parts of the file as [start, end] fractions of its size. */
  ranges: [number, number][];
};

export type TransferState = "metadata" | "downloading" | "seeding" | "idle";

/** A torrent loaded in the engine, from GET /api/activity. */
export type Transfer = {
  infoHash: string;
  name: string;
  state: TransferState;
  downloadRate: number;
  uploadRate: number;
  peers: number;
  seeders: number;
  completed: number;
  size: number | null;
  streaming: boolean;
  itemIds: number[];
};

export type SettingType = "bool" | "int" | "number" | "string" | "enum" | "secret";
export type SettingValue = boolean | number | string;

/** One declared setting, as GET /api/settings describes it. */
export type Setting = {
  key: string;
  type: SettingType;
  label: string;
  help?: string;
  unit?: string;
  min?: number;
  max?: number;
  step?: number;
  options?: { value: string; label: string }[];
  /** Absent for secrets, which report `set` instead. */
  default?: SettingValue;
  value?: SettingValue;
  set?: boolean;
  source: "default" | "saved" | "env";
  /** The environment variable that pins the setting. */
  env?: string;
  /** Pinned by its environment variable; cannot be changed here. */
  locked: boolean;
  /** Can only ever come from the environment. */
  envOnly?: boolean;
  restart?: boolean;
  /** Saved, but takes effect only after a restart. */
  pendingRestart?: boolean;
};
export type SettingsGroup = { id: string; label: string; settings: Setting[] };
export type Settings = { groups: SettingsGroup[] };
/** New values by key; null resets a key to its default. */
export type SettingsPatch = Record<string, SettingValue | null>;
export type ItemPatch = {
  title?: string;
  pinned?: boolean;
  /** Makes the file an episode of a show in the library. */
  episodeOf?: { titleId: number; season: number; episode: number };
};

type RequestOptions = {
  method?: string;
  body?: BodyInit;
  contentType?: string;
  keepalive?: boolean;
  signal?: AbortSignal;
  /** Makes the request conditional; a 304 answer is then returned, not thrown. */
  ifNoneMatch?: string;
};

/** A failed request. `fields` holds per-setting messages from PATCH /api/settings. */
export class ApiError extends Error {
  fields: Record<string, string>;
  /** The HTTP status; 0 when the server could not be reached. */
  status: number;
  constructor(message: string, fields: Record<string, string> = {}, status = 0) {
    super(message);
    this.fields = fields;
    this.status = status;
  }
}

async function request(path: string, opts: RequestOptions = {}): Promise<Response> {
  const headers: Record<string, string> = {};
  if (opts.contentType) headers["Content-Type"] = opts.contentType;
  if (opts.ifNoneMatch) headers["If-None-Match"] = opts.ifNoneMatch;
  let res: Response;
  try {
    res = await fetch(path, {
      method: opts.method ?? "GET",
      headers,
      body: opts.body,
      keepalive: opts.keepalive,
      signal: opts.signal,
    });
  } catch (err) {
    if (opts.signal?.aborted) throw err;
    throw new ApiError("Cannot reach the Phinema server.");
  }
  if (!res.ok && !(opts.ifNoneMatch && res.status === 304)) throw await apiError(res);
  return res;
}

async function apiError(res: Response): Promise<ApiError> {
  try {
    const data: unknown = await res.json();
    if (data && typeof data === "object" && "error" in data && typeof data.error === "string") {
      const fields =
        "fields" in data && data.fields && typeof data.fields === "object"
          ? (data.fields as Record<string, string>)
          : {};
      return new ApiError(data.error, fields, res.status);
    }
  } catch {
    // Not JSON; fall through to the status text.
  }
  return new ApiError(res.statusText || `Request failed (${res.status})`, {}, res.status);
}

async function json<T>(path: string, opts?: RequestOptions): Promise<T> {
  const res = await request(path, opts);
  return (await res.json()) as T;
}

function jsonBody(value: unknown): RequestOptions {
  return { body: JSON.stringify(value), contentType: "application/json" };
}

const enc = encodeURIComponent;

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

  /** Probes the file the first time, which can take a while. */
  media: (id: number) => json<MediaInfo>(`/api/items/${id}/media`),

  /**
   * A subtitle track's WebVTT. An embedded track not extracted whole yet is
   * asked for with the playback position and the last answer's cursor, and
   * comes in parts (see getSubtitle in the server).
   */
  subtitlePart: async (url: string, cursor: SubtitleCursor | null): Promise<SubtitlePart> => {
    let path = url;
    if (cursor) {
      const q = new URLSearchParams({ at: cursor.at.toFixed(1), player: cursor.player });
      if (cursor.run) {
        q.set("run", cursor.run);
        q.set("from", String(cursor.from));
      }
      path += `?${q}`;
    }
    const res = await request(path);
    const h = res.headers;
    return {
      text: await res.text(),
      complete: h.get("X-Subtitles") !== "partial",
      run: h.get("X-Subtitles-Run") ?? "",
      next: Number(h.get("X-Subtitles-Next") ?? 0),
      reached: Number(h.get("X-Subtitles-Reached") ?? 0),
      state: h.get("X-Subtitles-State") ?? "",
    };
  },

  stats: (id: number) => json<ItemStats>(`/api/items/${id}/stats`),

  /** Starts converting an item from a time; `replace` ends the player's previous session. */
  startSession: (id: number, req: SessionRequest, signal?: AbortSignal) =>
    json<ConversionSession>(`/api/items/${id}/sessions`, { method: "POST", ...jsonBody(req), signal }),

  /** A session's state; asking keeps it alive. */
  session: (sid: string, signal?: AbortSignal) => json<ConversionSession>(`/api/sessions/${enc(sid)}`, { signal }),

  /** Ends a session; `keepalive` lets the request outlive the page. */
  endSession: async (sid: string, keepalive = false) => {
    await request(`/api/sessions/${enc(sid)}`, { method: "DELETE", keepalive });
  },

  activity: () => json<{ torrents: Transfer[] }>("/api/activity"),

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

  status: () => json<Status>("/api/status"),

  settings: () => json<Settings>("/api/settings"),

  /** Saves every key or none; on failure the ApiError's `fields` says why per key. */
  updateSettings: (patch: SettingsPatch) =>
    json<Settings>("/api/settings", { method: "PATCH", ...jsonBody(patch) }),
};

/** A seek preview frame; `t` is rounded down to its interval so the browser can cache it. */
export function previewUrl(id: number, t: number, interval: number): string {
  const step = interval > 0 ? interval : 10;
  return `/api/items/${id}/preview?t=${Math.floor(Math.max(0, t) / step) * step}`;
}

export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
