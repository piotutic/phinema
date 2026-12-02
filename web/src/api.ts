// Typed wrappers for every backend endpoint. Each call throws an Error whose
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
export type Settings = { cacheLimitBytes: number };
export type ItemPatch = { title?: string; pinned?: boolean };

type RequestOptions = { method?: string; body?: BodyInit; contentType?: string; keepalive?: boolean };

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
    throw new Error("Cannot reach the Phinema server.");
  }
  if (!res.ok) throw new Error(await errorMessage(res));
  return res;
}

async function errorMessage(res: Response): Promise<string> {
  try {
    const data: unknown = await res.json();
    if (data && typeof data === "object" && "error" in data && typeof data.error === "string") {
      return data.error;
    }
  } catch {
    // Not JSON; fall through to the status text.
  }
  return res.statusText || `Request failed (${res.status})`;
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

  saveSettings: (s: Settings) => json<Settings>("/api/settings", { method: "PUT", ...jsonBody(s) }),
};

export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
