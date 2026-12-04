// What the typed wrappers in shared/api share. Each call throws an ApiError
// whose message is the server's `error` field when the request fails.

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

export async function request(path: string, opts: RequestOptions = {}): Promise<Response> {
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

export async function json<T>(path: string, opts?: RequestOptions): Promise<T> {
  const res = await request(path, opts);
  return (await res.json()) as T;
}

export function jsonBody(value: unknown): RequestOptions {
  return { body: JSON.stringify(value), contentType: "application/json" };
}

export const enc = encodeURIComponent;

export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
