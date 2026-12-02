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
  path: string;
  size: number;
  cached: number;
  pinned: boolean;
  thumbUrl: string | null;
  streamUrl: string;
  addedAt: number;
  progress: Progress | null;
  peers: number;
};

export type Pending = {
  infoHash: string;
  name: string;
  peers: number;
  addedAt: number;
};

export type Library = { items: Item[]; pending: Pending[] };
export type AddResult = { infoHash: string; name: string; ready: boolean };
export type Status = {
  cacheUsed: number;
  cacheLimit: number;
  ffmpeg: boolean;
  // Started without DHT and trackers (development): ordinary torrents find no peers.
  offline: boolean;
  version: string;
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
export type ItemPatch = { title?: string; pinned?: boolean };

type RequestOptions = { method?: string; body?: BodyInit; contentType?: string; keepalive?: boolean };

/** A failed request. `fields` holds per-setting messages from PATCH /api/settings. */
export class ApiError extends Error {
  fields: Record<string, string>;
  constructor(message: string, fields: Record<string, string> = {}) {
    super(message);
    this.fields = fields;
  }
}

async function request(path: string, opts: RequestOptions = {}): Promise<Response> {
  const headers: Record<string, string> = {};
  if (opts.contentType) headers["Content-Type"] = opts.contentType;
  let res: Response;
  try {
    res = await fetch(path, {
      method: opts.method ?? "GET",
      headers,
      body: opts.body,
      keepalive: opts.keepalive,
    });
  } catch {
    throw new ApiError("Cannot reach the Phinema server.");
  }
  if (!res.ok) throw await apiError(res);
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
      return new ApiError(data.error, fields);
    }
  } catch {
    // Not JSON; fall through to the status text.
  }
  return new ApiError(res.statusText || `Request failed (${res.status})`);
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

  status: () => json<Status>("/api/status"),

  settings: () => json<Settings>("/api/settings"),

  /** Saves every key or none; on failure the ApiError's `fields` says why per key. */
  updateSettings: (patch: SettingsPatch) =>
    json<Settings>("/api/settings", { method: "PATCH", ...jsonBody(patch) }),
};

export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
