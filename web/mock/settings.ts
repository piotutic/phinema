// The settings schema as the Go server declares it, with a locked setting, a
// saved one waiting for a restart and a stored secret.

import type { Setting, Settings, SettingValue } from "../src/shared/api/settings";

type Def = Omit<Setting, "source" | "locked" | "value" | "set"> & { group: string; pattern?: RegExp };

const groups: [string, string][] = [
  ["playback", "Playback"],
  ["cache", "Cache"],
  ["metadata", "Metadata"],
  ["torrent", "BitTorrent"],
  ["server", "Server"],
];

// The shapes the server takes, in any case; it also checks the region is real.
const lang = /^[a-z]{2,3}(-[a-z]{4})?(-([a-z]{2}|\d{3}))?$/i;

const defs: Def[] = [
  { group: "playback", key: "playback.autoplay_next", type: "bool", label: "Play next episode", default: true, env: "PHINEMA_AUTOPLAY_NEXT",
    help: "Starts the next episode after a short countdown." },
  { group: "playback", key: "playback.skip_seconds", type: "int", label: "Skip length", unit: "s", min: 5, max: 120, step: 5, default: 10, env: "PHINEMA_SKIP_SECONDS",
    help: "How far skip back, skip forward and the arrow keys jump." },
  { group: "playback", key: "playback.subtitle_language", type: "string", label: "Subtitle language", default: "", env: "PHINEMA_SUBTITLE_LANGUAGE",
    help: "Shows subtitles in this language when there are some, for example en or pt-BR. Empty is off.", pattern: lang },
  { group: "playback", key: "playback.audio_language", type: "string", label: "Audio language", default: "", env: "PHINEMA_AUDIO_LANGUAGE",
    help: "Plays the audio track in this language, for example en or ja. Empty keeps the file's default.", pattern: lang },
  { group: "playback", key: "playback.subtitle_size", type: "enum", label: "Subtitle size", default: "medium", env: "PHINEMA_SUBTITLE_SIZE",
    options: [{ value: "small", label: "Small" }, { value: "medium", label: "Medium" }, { value: "large", label: "Large" }, { value: "huge", label: "Extra large" }] },
  { group: "playback", key: "playback.conversion", type: "bool", label: "Convert when needed", default: true, env: "PHINEMA_CONVERSION",
    help: "Converts video or sound the browser can't play while it plays. Turn off on a machine too slow for it." },
  { group: "playback", key: "playback.max_conversions", type: "int", label: "Simultaneous conversions", min: 1, max: 8, step: 1, default: 2, env: "PHINEMA_MAX_CONVERSIONS",
    help: "Each one keeps a processor core or more busy." },
  { group: "playback", key: "playback.hardware_encoding", type: "bool", label: "Convert on the graphics chip", default: true, env: "PHINEMA_HARDWARE_ENCODING",
    help: "Uses the machine's video hardware to convert, when it has some that works, which keeps the processor free. Turn off if converted video looks wrong." },
  { group: "playback", key: "playback.quality", type: "enum", label: "Default quality", default: "original", env: "PHINEMA_QUALITY",
    help: "Lower qualities convert the video, for slow networks.",
    options: [{ value: "original", label: "Original" }, { value: "1080p", label: "1080p" }, { value: "720p", label: "720p" }, { value: "480p", label: "480p" }] },
  { group: "cache", key: "cache.limit_gb", type: "number", label: "Cache limit", unit: "GB", min: 1, default: 20, env: "PHINEMA_CACHE_LIMIT_GB",
    help: "Past this size, the least recently watched items leave the disk. They stay in your library." },
  { group: "cache", key: "cache.preload", type: "int", label: "Keep ready to play", min: 0, max: 10, step: 1, default: 3, env: "PHINEMA_PRELOAD",
    help: "Downloads the first minutes of this many next episodes and newest unwatched titles ahead of time, so they start at once. 0 is off." },
  { group: "metadata", key: "metadata.tmdb_key", type: "secret", label: "TMDB API key", env: "PHINEMA_TMDB_KEY",
    help: "Fetches posters, descriptions and cast. Sends the titles in your library to TMDB. Free key at themoviedb.org." },
  { group: "metadata", key: "metadata.language", type: "string", label: "Metadata language", default: "en-US", env: "PHINEMA_METADATA_LANGUAGE",
    help: "For example en-US or pt-BR.", pattern: /^[a-z]{2,3}(-[a-z]{2})?$/i },
  { group: "torrent", key: "torrent.peer_port", type: "int", label: "Peer port", min: 0, max: 65535, step: 1, default: 42069, env: "PHINEMA_PEER_PORT", restart: true,
    help: "Forward it on your router for more peers. 0 picks a random port." },
  { group: "torrent", key: "torrent.seed", type: "bool", label: "Seed", default: true, env: "PHINEMA_SEED", restart: true,
    help: "Keep sharing what is in the cache." },
  { group: "torrent", key: "torrent.upload_limit_kbps", type: "int", label: "Upload limit", unit: "KB/s", min: 0, step: 1, default: 0, env: "PHINEMA_UPLOAD_LIMIT_KBPS",
    help: "0 is unlimited." },
  { group: "torrent", key: "torrent.download_limit_kbps", type: "int", label: "Download limit", unit: "KB/s", min: 0, step: 1, default: 0, env: "PHINEMA_DOWNLOAD_LIMIT_KBPS",
    help: "0 is unlimited. Too low and video stalls." },
  { group: "torrent", key: "torrent.encryption", type: "enum", label: "Encryption", default: "prefer", env: "PHINEMA_ENCRYPTION",
    options: [{ value: "prefer", label: "Prefer" }, { value: "require", label: "Require" }, { value: "off", label: "Off" }],
    help: "Mock only: shows how a choice renders." },
  { group: "server", key: "server.allowed_hosts", type: "string", label: "Allowed hosts", default: "", env: "PHINEMA_ALLOWED_HOSTS",
    help: "Extra hostnames Phinema may be opened under, comma separated. * allows any." },
  { group: "server", key: "server.listen", type: "string", label: "Listen address", default: ":8080", env: "PHINEMA_LISTEN", envOnly: true },
  { group: "server", key: "server.data_dir", type: "string", label: "Data directory", default: "data", env: "PHINEMA_DATA", envOnly: true },
  { group: "server", key: "server.offline", type: "bool", label: "Offline mode", default: false, env: "PHINEMA_OFFLINE", envOnly: true,
    help: "No DHT or trackers. For development." },
];

/** Values pinned by the environment. */
const env: Record<string, SettingValue> = { "torrent.peer_port": 51413, "server.listen": "0.0.0.0:8080" };

export class MockSettings {
  saved: Record<string, SettingValue> = { "cache.limit_gb": 50, "torrent.seed": false, "metadata.tmdb_key": "mock-key" };
  /** Restart settings as they were at startup, to tell what still needs a restart. */
  private boot: Record<string, SettingValue> = { "torrent.seed": true };

  value(key: string): SettingValue | undefined {
    const d = defs.find((x) => x.key === key);
    return env[key] ?? this.saved[key] ?? d?.default;
  }

  snapshot(): Settings {
    return {
      groups: groups.map(([id, label]) => ({
        id,
        label,
        settings: defs
          .filter((d) => d.group === id)
          .map(({ group: _g, pattern: _p, ...d }) => {
            const locked = d.key in env;
            const source: Setting["source"] = locked ? "env" : d.key in this.saved ? "saved" : "default";
            const s: Setting = { ...d, source, locked };
            if (d.type === "secret") {
              delete s.default;
              s.set = Boolean(this.value(d.key));
            } else {
              s.value = this.value(d.key);
            }
            if (d.restart) {
              const bootValue = this.boot[d.key] ?? this.value(d.key);
              s.pendingRestart = !locked && bootValue !== this.value(d.key);
            }
            return s;
          }),
      })),
    };
  }

  /** Applies every key or none; returns per-key messages on failure. */
  update(patch: Record<string, unknown>): Record<string, string> | null {
    const errors: Record<string, string> = {};
    const next: Record<string, SettingValue | null> = {};
    for (const [key, raw] of Object.entries(patch)) {
      const d = defs.find((x) => x.key === key);
      if (!d) {
        errors[key] = "unknown setting";
        continue;
      }
      if (key in env || d.envOnly) {
        errors[key] = `set by ${d.env}; change it there`;
        continue;
      }
      if (raw === null) {
        next[key] = null;
        continue;
      }
      const msg = check(d, raw);
      if (msg) errors[key] = msg;
      else next[key] = (d.pattern && typeof raw === "string" && raw.trim() ? Intl.getCanonicalLocales(raw.trim())[0] : raw) as SettingValue;
    }
    if (Object.keys(errors).length) return errors;
    for (const [key, v] of Object.entries(next)) {
      if (v === null) delete this.saved[key];
      else this.saved[key] = v;
    }
    return null;
  }
}

function check(d: Def, v: unknown): string | null {
  switch (d.type) {
    case "bool":
      return typeof v === "boolean" ? null : "must be true or false";
    case "int":
    case "number": {
      if (typeof v !== "number" || !Number.isFinite(v)) return "must be a number";
      if (d.type === "int" && !Number.isInteger(v)) return "must be a whole number";
      if (d.min !== undefined && v < d.min) return `must be at least ${d.min}`;
      if (d.max !== undefined && v > d.max) return `must be at most ${d.max}`;
      return null;
    }
    case "enum":
      return d.options?.some((o) => o.value === v) ? null : "is not one of the choices";
    default:
      if (typeof v !== "string") return "must be text";
      if (d.pattern && v.trim() !== "" && !d.pattern.test(v.trim())) return "must be a language code such as en or pt-BR";
      return null;
  }
}
