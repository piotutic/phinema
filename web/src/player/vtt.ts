// A small WebVTT reader. Phinema draws subtitles itself, so they can move
// above the controls, follow a sync offset and take a size from settings.
// Text is never parsed as HTML: only <i>, <b> and <u> survive, as styles.

export type Span = { text: string; italic: boolean; bold: boolean; underline: boolean };
export type Cue = { start: number; end: number; lines: Span[][] };

const TIME = /^(?:(\d+):)?(\d{1,2}):(\d{2})[.,](\d{1,3})$/;

function seconds(s: string): number | null {
  const m = TIME.exec(s.trim());
  if (!m) return null;
  const [, h = "0", min = "0", sec = "0", ms = "0"] = m;
  return Number(h) * 3600 + Number(min) * 60 + Number(sec) + Number(ms.padEnd(3, "0")) / 1000;
}

const entities: Record<string, string> = { amp: "&", lt: "<", gt: ">", nbsp: " ", lrm: "‎", rlm: "‏", quot: '"', apos: "'" };

function decode(s: string): string {
  return s.replace(/&(amp|lt|gt|nbsp|lrm|rlm|quot|apos);/g, (_, e: string) => entities[e] ?? "");
}

/** Splits a cue line into styled runs; other tags (voices, classes, timestamps) are dropped. */
function spans(line: string): Span[] {
  const out: Span[] = [];
  const style = { italic: false, bold: false, underline: false };
  for (const part of line.split(/(<[^>]*>)/)) {
    if (!part) continue;
    const tag = /^<(\/?)([a-z]+)/i.exec(part);
    if (part.startsWith("<")) {
      const on = tag?.[1] !== "/";
      const name = tag?.[2]?.toLowerCase();
      if (name === "i") style.italic = on;
      else if (name === "b") style.bold = on;
      else if (name === "u") style.underline = on;
      continue;
    }
    out.push({ text: decode(part), ...style });
  }
  return out;
}

export function parseVtt(text: string): Cue[] {
  const cues: Cue[] = [];
  const blocks = text.replace(/^﻿/, "").replace(/\r\n?/g, "\n").split(/\n{2,}/);
  for (const block of blocks) {
    const lines = block.split("\n");
    const at = lines.findIndex((l) => l.includes("-->"));
    if (at < 0) continue;
    const [from = "", rest = ""] = (lines[at] ?? "").split("-->");
    const start = seconds(from);
    const end = seconds(rest.trim().split(/\s+/)[0] ?? "");
    if (start === null || end === null || end <= start) continue;
    const body = lines.slice(at + 1).filter((l) => l.trim() !== "");
    if (body.length) cues.push({ start, end, lines: body.map(spans) });
  }
  return cues.sort((a, b) => a.start - b.start);
}

/** The cues showing at `t`; `cues` is sorted by start. */
export function activeCues(cues: Cue[], t: number): Cue[] {
  let lo = 0;
  let hi = cues.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if ((cues[mid]?.start ?? 0) <= t) lo = mid + 1;
    else hi = mid;
  }
  const out: Cue[] = [];
  // Overlapping cues are rare and short: looking a few back is enough.
  for (let i = lo - 1; i >= 0 && i >= lo - 8; i--) {
    const c = cues[i];
    if (c && c.end > t) out.unshift(c);
  }
  return out;
}
