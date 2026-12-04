// Dev-only mock of the Phinema API, as a Vite dev-server plugin. Enabled by
// `pnpm dev:mock` (vite --mode mock); never part of the production build.
//
// Scenarios, switched at runtime with POST /__mock/scenario?name=<name>:
//   full    a rich library with metadata (default)
//   empty   first run, nothing added yet
//   nometa  no TMDB key: titles keep their parsed names, no images
//   offline every API request fails as if the server were down
//
// There is no video by default: every stream answers 404, which shows the
// player's "can't play" state. Set MOCK_VIDEO to the path of a small, free
// to share video file to play it for every item instead. Conversion
// sessions exist as states only (see sessions.ts).

import { createReadStream, statSync } from "node:fs";
import type { IncomingMessage, ServerResponse } from "node:http";
import type { Plugin } from "vite";
import * as art from "./art.ts";
import { catalog } from "./catalog.ts";
import { MockMedia } from "./media.ts";
import { MockSessions } from "./sessions.ts";
import { MockSettings } from "./settings.ts";
import { MockState, type Scenario } from "./state.ts";

type Req = IncomingMessage;
type Res = ServerResponse;
type Handler = (req: Req, res: Res, m: RegExpExecArray, url: URL) => Promise<void> | void;

const scenarios: Scenario[] = ["full", "empty", "nometa", "offline"];

export function mockApi(): Plugin {
  const initial = process.env.MOCK_SCENARIO as Scenario | undefined;
  let state = new MockState(initial && scenarios.includes(initial) ? initial : "full");
  const settings = new MockSettings();
  let media = new MockMedia();
  let sessions = new MockSessions();
  const video = process.env.MOCK_VIDEO;

  const send = (res: Res, status: number, body?: unknown): void => {
    res.statusCode = status;
    if (body === undefined) {
      res.end();
      return;
    }
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify(body));
  };
  const image = (res: Res, svg: string): void => {
    res.setHeader("Content-Type", "image/svg+xml");
    res.setHeader("Cache-Control", "private, max-age=31536000, immutable");
    res.end(svg);
  };
  const notFound = (res: Res) => send(res, 404, { error: "not found" });
  const disabled = (res: Res) => send(res, 409, { error: "metadata is off: set a TMDB API key in Settings" });

  const readBody = (req: Req) =>
    new Promise<Buffer>((resolve) => {
      const chunks: Buffer[] = [];
      req.on("data", (c: Buffer) => chunks.push(c));
      req.on("end", () => resolve(Buffer.concat(chunks)));
    });
  const readJSON = async (req: Req): Promise<Record<string, unknown>> => {
    try {
      const v: unknown = JSON.parse((await readBody(req)).toString("utf8"));
      return v && typeof v === "object" ? (v as Record<string, unknown>) : {};
    } catch {
      return {};
    }
  };

  const source = (res: Res, m: RegExpExecArray) => {
    const it = state.findItem(Number(m[1]));
    if (!it) notFound(res);
    return it ? state.mediaSource(it) : undefined;
  };

  /** Serves MOCK_VIDEO with Range support, as the real stream endpoint does. */
  const stream = (req: Req, res: Res) => {
    if (!video) return notFound(res);
    const size = statSync(video).size;
    const m = /^bytes=(\d*)-(\d*)$/.exec(req.headers.range ?? "");
    const start = m?.[1] ? Number(m[1]) : 0;
    const end = m?.[2] ? Math.min(size - 1, Number(m[2])) : size - 1;
    res.setHeader("Accept-Ranges", "bytes");
    res.setHeader("Content-Type", video.endsWith(".webm") ? "video/webm" : "video/mp4");
    if (m && start >= size) {
      res.statusCode = 416;
      res.setHeader("Content-Range", `bytes */${size}`);
      return res.end();
    }
    res.statusCode = m ? 206 : 200;
    if (m) res.setHeader("Content-Range", `bytes ${start}-${end}/${size}`);
    res.setHeader("Content-Length", end - start + 1);
    createReadStream(video, { start, end }).pipe(res);
  };

  const title = (res: Res, m: RegExpExecArray) => {
    const t = state.findTitle(Number(m[1]));
    if (!t) notFound(res);
    return t;
  };

  const routes: [string, RegExp, Handler][] = [
    ["GET", /^\/api\/library$/, (_q, res) => send(res, 200, state.library())],
    ["POST", /^\/api\/torrents$/, async (req, res) => {
      const type = req.headers["content-type"] ?? "";
      if (type.startsWith("application/json")) {
        const { magnet } = await readJSON(req);
        if (typeof magnet !== "string" || !magnet.startsWith("magnet:?")) {
          return send(res, 400, { error: "not a magnet link" });
        }
        const name = /[?&]dn=([^&]+)/.exec(magnet)?.[1];
        const infoHash = state.addPending(name ? decodeURIComponent(name.replace(/\+/g, " ")) : "");
        return send(res, 201, { infoHash, name: name ?? "", ready: false });
      }
      if (type.startsWith("application/x-bittorrent")) {
        await readBody(req);
        const infoHash = state.addPending("Uploaded torrent");
        return send(res, 201, { infoHash, name: "Uploaded torrent", ready: false });
      }
      send(res, 415, { error: "send application/json with a magnet, or application/x-bittorrent" });
    }],
    ["DELETE", /^\/api\/torrents\/(\w+)$/, (_q, res, m) => {
      state.pending = state.pending.filter((p) => p.infoHash !== m[1]);
      state.items = state.items.filter((i) => i.infoHash !== m[1]);
      send(res, 204);
    }],
    ["GET", /^\/api\/items\/(\d+)$/, (_q, res, m) => {
      const it = state.findItem(Number(m[1]));
      if (!it) return notFound(res);
      send(res, 200, state.item(it));
    }],
    ["PATCH", /^\/api\/items\/(\d+)$/, async (req, res, m) => {
      const it = state.findItem(Number(m[1]));
      if (!it) return notFound(res);
      const body = await readJSON(req);
      // As library.UpdateItem: one or the other, checked before any change.
      if (body.title != null && body.episodeOf != null) {
        return send(res, 400, { error: "rename a file or make it an episode, not both" });
      }
      if (typeof body.pinned === "boolean") it.pinned = body.pinned;
      if (typeof body.title === "string" && body.title.trim()) it.localTitle = body.title.trim();
      const of = body.episodeOf as { titleId: number; season: number; episode: number } | undefined;
      if (of && typeof of === "object") {
        const show = state.titles.find((t) => t.id === of.titleId && t.kind === "show");
        if (!show) return notFound(res);
        if (!(of.season >= 0 && of.season <= 999) || !(of.episode >= 1 && of.episode <= 9999)) return send(res, 400, { error: "season must be from 0 to 999 and episode from 1 to 9999" });
        const left = it.titleId;
        Object.assign(it, { kind: "episode", titleId: show.id, season: of.season, episode: of.episode, localTitle: show.localTitle });
        if (!state.items.some((i) => i.titleId === left)) state.titles = state.titles.filter((t) => t.id !== left);
      }
      send(res, 200, state.item(it));
    }],
    ["DELETE", /^\/api\/items\/(\d+)$/, (_q, res, m) => {
      state.items = state.items.filter((i) => i.id !== Number(m[1]));
      send(res, 204);
    }],
    ["PUT", /^\/api\/items\/(\d+)\/progress$/, async (req, res, m) => {
      const it = state.findItem(Number(m[1]));
      if (!it) return notFound(res);
      const { position, duration } = await readJSON(req);
      if (typeof position === "number" && typeof duration === "number") {
        it.progress = { position, duration, updatedAt: Math.floor(Date.now() / 1000) };
      }
      send(res, 204);
    }],
    ["GET", /^\/api\/items\/(\d+)\/media$/, (_q, res, m) => {
      const src = source(res, m);
      // Probing takes a moment on the real server.
      if (src) setTimeout(() => send(res, 200, media.info(src)), 600);
    }],
    ["GET", /^\/api\/items\/(\d+)\/subtitles\/([es]\d+)$/, (_q, res, m) => {
      const src = source(res, m);
      if (!src) return;
      const track = media.info(src).subtitles.find((t) => t.id === m[2]);
      if (!track) return notFound(res);
      if (track.kind === "image") return send(res, 422, { error: "image-based subtitles cannot be shown as text" });
      const text = media.vtt(src, m[2] ?? "");
      if (text === null) return notFound(res);
      res.setHeader("Content-Type", "text/vtt; charset=utf-8");
      if (track.source === "embedded" && !media.extracted(src.id)) {
        // Extraction under way: no cues yet.
        res.setHeader("Cache-Control", "no-store");
        res.setHeader("X-Subtitles", "partial");
        res.setHeader("X-Subtitles-Run", "mock");
        res.setHeader("X-Subtitles-Next", "0");
        res.setHeader("X-Subtitles-Reached", "0");
        res.setHeader("X-Subtitles-State", "running");
        return res.end("");
      }
      res.setHeader("X-Subtitles", "complete");
      res.end(text);
    }],
    ["GET", /^\/api\/items\/(\d+)\/stats$/, (_q, res, m) => {
      const src = source(res, m);
      if (src) send(res, 200, media.stats(src));
    }],
    ["GET", /^\/api\/items\/(\d+)\/preview$/, (_q, res, m, url) => {
      const src = source(res, m);
      if (!src) return;
      const t = Number(url.searchParams.get("t"));
      if (!Number.isFinite(t) || t < 0) return send(res, 400, { error: "t must be a time in seconds" });
      if (src.size === 0 || t / src.duration > src.cached / src.size) return notFound(res);
      res.setHeader("Cache-Control", "private, max-age=3600");
      image(res, art.still(`preview/${src.id}/${Math.floor(t / 10)}`));
    }],
    ["POST", /^\/api\/items\/(\d+)\/sessions$/, async (req, res, m) => {
      const src = source(res, m);
      if (!src) return;
      const out = sessions.start(src.id, media.info(src), await readJSON(req));
      if ("status" in out) return send(res, out.status, { error: out.error });
      send(res, 201, out);
    }],
    ["GET", /^\/api\/sessions\/([0-9a-f]{32})$/, (_q, res, m) => {
      const s = sessions.get(m[1] ?? "");
      if (!s) return notFound(res);
      res.setHeader("Cache-Control", "no-store");
      send(res, 200, s);
    }],
    ["DELETE", /^\/api\/sessions\/([0-9a-f]{32})$/, (_q, res, m) => {
      if (!sessions.end(m[1] ?? "")) return notFound(res);
      send(res, 204);
    }],
    // No segments in the mock: the playlist and its files are not found.
    ["GET", /^\/api\/sessions\/([0-9a-f]{32})\/[^/]+$/, (_q, res) => notFound(res)],
    ["GET", /^\/api\/activity$/, (_q, res) => {
      send(res, 200, { torrents: media.activity(state.items.map((i) => state.mediaSource(i))) });
    }],
    ["GET", /^\/api\/items\/(\d+)\/thumb$/, (_q, res, m) => image(res, art.still(`thumb/${m[1]}`))],
    ["GET", /^\/api\/titles\/(\d+)$/, (_q, res, m) => {
      const t = title(res, m);
      if (t) send(res, 200, state.detail(t));
    }],
    ["PATCH", /^\/api\/titles\/(\d+)$/, async (req, res, m) => {
      const t = title(res, m);
      if (!t) return;
      const body = await readJSON(req);
      if (typeof body.title === "string") {
        if (!body.title.trim()) return send(res, 400, { error: "title cannot be empty" });
        t.localTitle = body.title.trim();
      }
      if ("year" in body) t.localYear = typeof body.year === "number" ? body.year : null;
      t.entry = null;
      state.relookup(t);
      send(res, 200, state.detail(t));
    }],
    ["DELETE", /^\/api\/titles\/(\d+)$/, (_q, res, m) => {
      if (!title(res, m)) return;
      state.items = state.items.filter((i) => i.titleId !== Number(m[1]));
      send(res, 204);
    }],
    ["GET", /^\/api\/titles\/(\d+)\/matches$/, (_q, res, m, url) => {
      const t = title(res, m);
      if (!t) return;
      if (!state.metadataOn) return disabled(res);
      const year = url.searchParams.get("year");
      setTimeout(() => send(res, 200, {
        candidates: state.candidates(t, url.searchParams.get("q") ?? "", year ? Number(year) : undefined),
      }), 350);
    }],
    ["GET", /^\/api\/titles\/(\d+)\/matches\/(\d+)\/poster$/, (_q, res, m) => {
      const c = catalog.find((x) => x.providerId === Number(m[2]));
      if (!c) return notFound(res);
      image(res, art.poster(c.title, c.year));
    }],
    ["PUT", /^\/api\/titles\/(\d+)\/match$/, async (req, res, m) => {
      const t = title(res, m);
      if (!t) return;
      if (!state.metadataOn) return disabled(res);
      const { providerId } = await readJSON(req);
      const entry = catalog.find((c) => c.providerId === providerId);
      if (!entry) return notFound(res);
      t.entry = entry;
      t.match = "manual";
      t.version++;
      send(res, 200, state.detail(t));
    }],
    ["DELETE", /^\/api\/titles\/(\d+)\/match$/, (_q, res, m) => {
      const t = title(res, m);
      if (!t) return;
      if (!state.metadataOn) return disabled(res);
      t.match = "unmatched";
      send(res, 200, state.detail(t));
    }],
    ["POST", /^\/api\/titles\/(\d+)\/refresh$/, (_q, res, m) => {
      const t = title(res, m);
      if (!t) return;
      if (!state.metadataOn) return disabled(res);
      state.relookup(t);
      send(res, 202, state.detail(t));
    }],
    ["GET", /^\/api\/titles\/(\d+)\/poster$/, (_q, res, m) => {
      const t = state.findTitle(Number(m[1]));
      if (!t?.entry) return notFound(res);
      image(res, art.poster(t.entry.title, t.entry.year));
    }],
    ["GET", /^\/api\/titles\/(\d+)\/backdrop$/, (_q, res, m) => {
      const t = state.findTitle(Number(m[1]));
      if (!t?.entry) return notFound(res);
      image(res, art.backdrop(t.entry.title));
    }],
    ["GET", /^\/api\/titles\/(\d+)\/seasons\/(\d+)\/episodes\/(\d+)\/still$/, (_q, res, m) =>
      image(res, art.still(`${m[1]}/${m[2]}/${m[3]}`))],
    ["GET", /^\/api\/titles\/(\d+)\/cast\/(\d+)\/photo$/, (_q, res, m) => image(res, art.photo(`${m[1]}/${m[2]}`))],
    ["GET", /^\/api\/status$/, (_q, res) => {
      const lib = state.library();
      send(res, 200, {
        cacheUsed: lib.items.reduce((n, i) => n + i.cached, 0),
        cacheLimit: Number(settings.value("cache.limit_gb")) * 1024 ** 3,
        ffmpeg: true,
        media: true,
        conversion: settings.value("playback.conversion") !== false,
        offline: false,
        version: "0.4.0-mock",
        metadataEnabled: state.metadataOn,
        metadataPending: lib.titles.filter((t) => t.match === "pending").length,
        metadataError: "",
        libraryNotice: "",
      });
    }],
    ["GET", /^\/api\/settings$/, (_q, res) => send(res, 200, settings.snapshot())],
    ["PATCH", /^\/api\/settings$/, async (req, res) => {
      const fields = settings.update(await readJSON(req));
      if (fields) return send(res, 400, { error: "some settings were not saved", fields });
      send(res, 200, settings.snapshot());
    }],
    ["GET", /^\/stream\//, (req, res) => stream(req, res)],
  ];

  return {
    name: "phinema-mock-api",
    apply: "serve",
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const url = new URL(req.url ?? "/", "http://mock");
        if (url.pathname === "/__mock/scenario") {
          const name = url.searchParams.get("name") as Scenario;
          if (req.method === "POST" && scenarios.includes(name)) {
            state = new MockState(name);
            media = new MockMedia();
            sessions = new MockSessions();
          }
          return send(res, 200, { scenario: state.scenario });
        }
        if (!url.pathname.startsWith("/api/") && !url.pathname.startsWith("/stream/")) return next();
        if (state.scenario === "offline") {
          req.socket.destroy();
          return;
        }
        for (const [method, pattern, handler] of routes) {
          const m = pattern.exec(url.pathname);
          if (m && method === req.method) {
            void Promise.resolve(handler(req, res, m, url)).catch((err: unknown) =>
              send(res, 500, { error: String(err) }),
            );
            return;
          }
        }
        notFound(res);
      });
    },
  };
}
