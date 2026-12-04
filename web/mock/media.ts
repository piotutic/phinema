// Player data behind the mock API: media info, download stats, subtitles and
// activity. Each kind of file gets a profile that puts the player in one of
// its states: sidecar subtitles, embedded subtitles being extracted, a second
// audio track, sound the browser cannot play, video it cannot play.

import type { Transfer } from "../src/shared/api/activity";
import type { AudioStream, Extraction, ItemStats, MediaInfo, SubtitleTrack } from "../src/shared/api/playback";

/** What the mock needs of an item. */
export type MediaSource = {
  id: number;
  path: string;
  size: number;
  cached: number;
  peers: number;
  infoHash: string;
  name: string;
  /** Seconds. */
  duration: number;
};

const yes = { verdict: "yes" as const, reason: null };

function audio(index: number, codec: string, language: string | null, extra: Partial<AudioStream> = {}): AudioStream {
  const blocked = codec === "ac3" || codec === "eac3";
  return {
    index, codec, profile: "", channels: blocked ? 6 : 2, channelLayout: blocked ? "5.1(side)" : "stereo",
    language, title: "", default: index === 1,
    direct: blocked ? { verdict: "no", reason: "Dolby Digital audio (AC-3) plays only in Safari and Edge on some systems" } : yes,
    ...extra,
  };
}

function sidecar(id: number, n: number, language: string, extra: Partial<SubtitleTrack> = {}): SubtitleTrack {
  return {
    id: `s${n}`, source: "file", codec: "subrip", kind: "text", supported: true, ready: true, language,
    title: "", default: false, forced: false, hearingImpaired: false, url: `/api/items/${id}/subtitles/s${n}`, ...extra,
  };
}

function embedded(id: number, index: number, language: string, extra: Partial<SubtitleTrack> = {}): SubtitleTrack {
  const image = extra.kind === "image";
  return {
    id: `e${index}`, source: "embedded", codec: image ? "hdmv_pgs_subtitle" : "subrip", kind: "text",
    supported: !image, ready: !image, language, title: "", default: false, forced: false, hearingImpaired: false,
    url: image ? null : `/api/items/${id}/subtitles/e${index}`, ...extra,
  };
}

/** How long after it is first asked for an item's embedded track has cues. */
const EXTRACT_MS = 3000;

export class MockMedia {
  /** When each item's embedded subtitles were first asked for. */
  private extracting = new Map<number, number>();

  private extraction(id: number): Extraction {
    const started = this.extracting.get(id);
    if (started === undefined) return { state: "none", progress: 0, error: null };
    const progress = Math.min(1, (Date.now() - started) / EXTRACT_MS);
    return progress >= 1 ? { state: "ready", progress: 1, error: null } : { state: "running", progress: Math.round(progress * 1e4) / 1e4, error: null };
  }

  /**
   * Whether an item's embedded tracks are extracted whole. Until then the
   * server answers with the cues so far, which the mock keeps empty so the
   * player shows its loading state.
   */
  extracted(id: number): boolean {
    if (!this.extracting.has(id)) this.extracting.set(id, Date.now());
    return this.extraction(id).state === "ready";
  }

  info(src: MediaSource): MediaInfo {
    const p = src.path.toLowerCase();
    const container = p.endsWith(".webm") ? "webm" : p.endsWith(".mkv") ? "mkv" : p.endsWith(".mov") ? "mov" : "mp4";
    const containerHint = container === "mkv" ? "Matroska (MKV) plays in Chromium-based browsers and recent Firefox, not in Safari" : null;
    const m: MediaInfo = {
      container,
      duration: src.duration,
      bitrate: Math.round((src.size * 8) / src.duration),
      video: {
        index: 0, codec: container === "webm" ? "vp9" : "h264", profile: "High", width: 1920, height: 1080,
        frameRate: 24, bitDepth: 8, pixelFormat: "yuv420p", hdr: null, direct: yes,
      },
      audio: [audio(1, container === "webm" ? "opus" : "aac", "en")],
      subtitles: [],
      direct: { verdict: containerHint ? "maybe" : "yes", reasons: containerHint ? [containerHint] : [] },
      subtitleExtraction: null,
      previewInterval: 10,
    };

    if (p.includes("glass half final")) {
      // HEVC: nothing to watch in most browsers.
      const reason = "HEVC (H.265) plays only in Safari and in some browsers with hardware decoding";
      if (m.video) m.video = { ...m.video, codec: "hevc", profile: "Main 10", bitDepth: 10, direct: { verdict: "no", reason } };
      m.direct = { verdict: "no", reasons: [reason] };
    } else if (p.includes("big.buck.bunny.2008.1080p")) {
      // Dolby Digital only: the picture plays, the sound does not.
      m.audio = [audio(1, "ac3", "en")];
      m.direct = { verdict: "no", reasons: [containerHint ?? "", m.audio[0]?.direct.reason ?? ""].filter(Boolean) };
    } else if (p.includes("sintel")) {
      // Embedded subtitles extracted while watched, a picture-based track,
      // and two audio tracks.
      m.audio = [audio(1, "aac", "en", { title: "Stereo" }), audio(2, "ac3", "en", { title: "Surround", default: false })];
      m.subtitles = [
        embedded(src.id, 3, "en"),
        embedded(src.id, 4, "en", { hearingImpaired: true, title: "SDH" }),
        embedded(src.id, 5, "es"),
        embedded(src.id, 6, "de", { kind: "image" }),
      ];
      m.subtitleExtraction = this.extraction(src.id);
    } else if (p.includes("tears.of.steel")) {
      m.subtitles = [
        sidecar(src.id, 1, "en"),
        sidecar(src.id, 2, "en", { forced: true }),
        sidecar(src.id, 3, "de"),
        sidecar(src.id, 4, "es"),
      ];
    } else if (p.includes("pioneer")) {
      m.subtitles = [sidecar(src.id, 1, "en")];
    }
    return m;
  }

  stats(src: MediaSource): ItemStats {
    const done = src.size > 0 ? src.cached / src.size : 0;
    const loading = src.cached < src.size && src.peers > 0;
    const ranges: [number, number][] = done >= 1 ? [[0, 1]] : done > 0 ? [[0, round(done)], [0.9985, 1]] : [];
    return {
      loaded: src.peers > 0 || done < 1,
      peers: src.peers,
      seeders: Math.max(0, src.peers - 2),
      downloadRate: loading ? Math.round((1.2 + Math.random() * 2.4) * 1024 ** 2) : 0,
      uploadRate: src.peers > 0 ? Math.round(Math.random() * 180 * 1024) : 0,
      size: src.size,
      completed: src.cached,
      ranges,
    };
  }

  /** Torrents grouped from their items, as GET /api/activity lists them. */
  activity(items: MediaSource[]): Transfer[] {
    const byHash = new Map<string, MediaSource[]>();
    for (const it of items) byHash.set(it.infoHash, [...(byHash.get(it.infoHash) ?? []), it]);
    return [...byHash.values()].flatMap((files) => {
      const first = files[0];
      if (!first) return [];
      const size = files.reduce((n, f) => n + f.size, 0);
      const completed = files.reduce((n, f) => n + f.cached, 0);
      const peers = Math.max(...files.map((f) => f.peers));
      // Like the server, only torrents in the engine: here, those with peers.
      if (peers === 0) return [];
      const downloading = completed < size && peers > 0;
      const downloadRate = downloading ? Math.round((0.8 + Math.random() * 3) * 1024 ** 2) : 0;
      // A complete torrent shares in bursts, so its state flips between polls.
      const sharing = peers > 0 && (downloading || Math.random() < 0.4);
      const uploadRate = sharing ? Math.round((1 + Math.random() * 300) * 1024) : 0;
      // The torrent's own name: its folder when it has one.
      const name = first.path.includes("/") ? (first.path.split("/")[0] ?? first.name) : first.name;
      return [{
        infoHash: first.infoHash, name, size, completed, peers, seeders: Math.max(0, peers - 2),
        state: downloading ? "downloading" : uploadRate > 0 ? "seeding" : "idle",
        downloadRate, uploadRate, streaming: false, itemIds: files.map((f) => f.id),
      } satisfies Transfer];
    });
  }

  /** WebVTT with a line every few seconds, so sync and size can be judged. */
  vtt(src: MediaSource, track: string): string | null {
    const t = this.info(src).subtitles.find((s) => s.id === track);
    if (!t || !t.url) return null;
    const words: Record<string, [string, string]> = {
      en: ["Line", "Mock subtitles for checking timing and size."],
      de: ["Zeile", "Untertitel zum Prüfen von Timing und Größe."],
      es: ["Línea", "Subtítulos de prueba para revisar el tiempo y el tamaño."],
    };
    const [word, text] = words[t.language ?? "en"] ?? ["Line", "Mock subtitles."];
    const out = ["WEBVTT", ""];
    for (let n = 0, s = 1; s < src.duration; n++, s += 4) {
      const forced = t.forced && n % 5 !== 0;
      if (forced) continue;
      out.push(`${clock(s)} --> ${clock(s + 3)}`);
      out.push(t.hearingImpaired ? `[${word} ${n + 1}] <i>${text}</i>` : `${word} ${n + 1} · ${clock(s).slice(3, 8)}`);
      if (n % 3 === 0) out.push(`<i>${text}</i>`);
      out.push("");
    }
    return out.join("\n");
  }
}

const round = (n: number) => Math.round(n * 1e4) / 1e4;

function clock(s: number): string {
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  return `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}:${sec.toFixed(3).padStart(6, "0")}`;
}
