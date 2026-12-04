import { useEffect, useRef, useState, type RefObject } from "react";
import { api, type MediaInfo, type SubtitleTrack } from "../../shared/api/playback";
import { sameLanguage } from "./labels";
import type { SubtitleSize } from "./prefs";
import { TIMELINE_EVENT, fileTime, type Timeline } from "./timeline";
import { activeCues, parseVtt, type Cue } from "./vtt";

export type SubtitleChoice = {
  tracks: SubtitleTrack[];
  selected: string | null;
  select: (id: string | null) => void;
  /** C: off, or back on with the last (or preferred) track. */
  toggle: () => void;
  cues: Cue[];
  loading: boolean;
  /** The server is busy with other subtitles (other videos, or other parts of this one); this track waits its turn. */
  queued: boolean;
  failed: boolean;
  /** Seconds added to every cue; positive shows them later. */
  offset: number;
  setOffset: (s: number) => void;
};

const playable = (t: SubtitleTrack) => t.kind === "text" && t.supported && t.ready && t.url !== null;

/** How often a track is asked for again while it is still being extracted. */
const PART_MS = 2000;
/** How soon to ask again while the first cues are awaited. */
const FIRST_MS = 500;
/** Failed asks tried again (after 4, 8 and 16 s) before giving up. */
const RETRIES = 3;
/** While paused, asking stops once extraction is this many seconds past the position. */
const PAUSED_AHEAD = 60;

const cueKey = (c: Cue) => `${c.start}|${c.end}|${JSON.stringify(c.lines)}`;

/** The preferred language's best track: full subtitles before forced or SDH ones. */
function preferred(tracks: SubtitleTrack[], language: string): SubtitleTrack | undefined {
  const inLanguage = tracks.filter((t) => playable(t) && sameLanguage(t.language, language));
  return inLanguage.find((t) => !t.forced && !t.hearingImpaired) ?? inLanguage.find((t) => !t.forced) ?? inLanguage[0];
}

/**
 * The languages to look for when subtitles are turned on: the preferred
 * one, or else the browser's languages and then English.
 */
function fallbackLanguages(preferredLanguage: string): string[] {
  if (preferredLanguage) return [preferredLanguage];
  const browser = navigator.languages?.length ? navigator.languages : [navigator.language];
  return [...browser.filter(Boolean), "en"];
}

/**
 * Which subtitle track shows, its cues, and the sync offset.
 *
 * Embedded tracks that are not extracted whole yet come in parts: the
 * server extracts them from near the playback position while they are asked
 * for. The track is asked for every couple of seconds (and at once after a
 * seek) with the position and the cursor of the last answer, and the new
 * cues are added to those already here, until an answer has the whole
 * track. The server paces extraction to the positions it is asked from, so
 * asking stops while it is not needed (the tab hidden, playback paused with
 * cues well ahead, the run at the end) and starts again on play, a seek or
 * the tab showing. Stopping the asking (another track, or the player
 * closing) lets the server stop extracting. A failed ask is tried again a
 * few times before the track is marked failed; a seek or play tries again.
 */
export function useSubtitleChoice(
  media: MediaInfo | null,
  language: string,
  video: RefObject<HTMLVideoElement | null>,
  timeline: Timeline,
): SubtitleChoice {
  const tracks = media?.subtitles ?? [];
  const [selected, setSelected] = useState<string | null>(null);
  const [cues, setCues] = useState<Cue[]>([]);
  const [loading, setLoading] = useState(false);
  const [queued, setQueued] = useState(false);
  const [failed, setFailed] = useState(false);
  const [offset, setOffset] = useState(0);
  // Tells this player from others on the same video, which keep runs of
  // their own on the server.
  const player = useRef(Math.random().toString(36).slice(2, 12));
  const last = useRef<string | null>(null);
  const chose = useRef(false);
  const cache = useRef(new Map<string, Cue[]>());

  // Turn on the preferred language once, when media info first arrives.
  useEffect(() => {
    if (chose.current || !media) return;
    if (!language) {
      chose.current = true;
      return;
    }
    const t = preferred(media.subtitles, language);
    if (t) {
      chose.current = true;
      setSelected(t.id);
    }
  }, [media, language]);

  const track = tracks.find((t) => t.id === selected);
  const url = track && playable(track) ? track.url : null;
  const embedded = track?.source === "embedded";
  useEffect(() => {
    setFailed(false);
    setLoading(false);
    setQueued(false);
    if (!selected || !url) {
      setCues([]);
      return;
    }
    const hit = cache.current.get(selected);
    if (hit) {
      setCues(hit);
      return;
    }
    setCues([]);
    setLoading(true);
    const v = video.current;
    const position = () => (v ? fileTime(v, timeline) : 0);
    const have = new Map<string, Cue>();
    let run = "";
    let from = 0;
    let reached = 0;
    let done = false; // whole, or the run read to the end
    let closed = false;
    let busy = false;
    let again = false;
    let failures = 0;
    let timer = 0;

    // Whether to keep asking on a timer. Not while the tab is hidden, nor
    // while paused once cues are there well past the position, nor once
    // the run has read to the end; play, a seek or the tab showing again
    // asks at once.
    const wanted = () => {
      if (done || document.hidden) return false;
      return !(v?.paused && reached >= position() + PAUSED_AHEAD);
    };
    const schedule = (ms: number) => {
      window.clearTimeout(timer);
      timer = window.setTimeout(() => void ask(), ms);
    };
    const ask = async (): Promise<void> => {
      if (closed) return;
      if (busy) {
        again = true; // asked for while an answer is on its way: once more after it
        return;
      }
      busy = true;
      window.clearTimeout(timer);
      let next = PART_MS;
      try {
        const at = position();
        const part = await api.subtitlePart(url, embedded ? { at, run, from, player: player.current } : null);
        if (closed) return;
        failures = 0;
        setFailed(false);
        if (part.complete) {
          const all = parseVtt(part.text);
          cache.current.set(selected, all);
          setCues(all);
          setLoading(false);
          setQueued(false);
          done = true;
          closed = true;
          return;
        }
        run = part.run;
        from = part.next;
        reached = part.reached;
        done = part.state === "done";
        setQueued(part.state === "queued");
        let added = false;
        for (const c of parseVtt(part.text)) {
          const k = cueKey(c);
          if (!have.has(k)) {
            have.set(k, c);
            added = true;
          }
        }
        if (added) setCues([...have.values()].sort((a, b) => a.start - b.start));
        // Loading until the first cues, or until extraction is past the
        // position without finding one there; until then, ask sooner.
        if (have.size > 0 || reached > at || done) setLoading(false);
        else next = FIRST_MS;
      } catch {
        if (closed) return;
        failures++;
        if (failures > RETRIES) {
          // Given up until the next seek or play.
          setFailed(true);
          setLoading(false);
          return;
        }
        next = PART_MS * 2 ** failures;
      } finally {
        busy = false;
      }
      if (again) {
        again = false;
        void ask();
      } else if (wanted()) {
        schedule(next);
      }
    };
    // A seek may need another run; play and the tab showing again resume
    // the asking. Each also retries after giving up.
    const resume = () => {
      if (closed) return;
      failures = 0;
      done = false;
      void ask();
    };
    const visible = () => !document.hidden && resume();
    void ask();
    v?.addEventListener("seeked", resume);
    v?.addEventListener("play", resume);
    document.addEventListener("visibilitychange", visible);
    return () => {
      closed = true;
      window.clearTimeout(timer);
      v?.removeEventListener("seeked", resume);
      v?.removeEventListener("play", resume);
      document.removeEventListener("visibilitychange", visible);
    };
  }, [selected, url, embedded, video, timeline]);

  const select = (id: string | null) => {
    chose.current = true;
    if (id) last.current = id;
    setSelected(id);
  };
  const toggle = () => {
    if (selected) return select(null);
    const again = tracks.find((t) => t.id === last.current && playable(t));
    let pick = again;
    for (const l of fallbackLanguages(language)) pick ??= preferred(tracks, l);
    pick ??= tracks.find(playable);
    if (pick) select(pick.id);
  };
  return { tracks, selected, select, toggle, cues, loading, queued, failed, offset, setOffset };
}

type Props = {
  video: RefObject<HTMLVideoElement | null>;
  timeline: Timeline;
  cues: Cue[];
  offset: number;
  size: SubtitleSize;
};

/** Draws the cues showing now, checked every frame while playing. */
export function Subtitles({ video, timeline, cues, offset, size }: Props) {
  const [shown, setShown] = useState<Cue[]>([]);

  useEffect(() => {
    const v = video.current;
    if (!v || cues.length === 0) {
      setShown([]);
      return;
    }
    let frame = 0;
    let current: Cue[] = [];
    const check = () => {
      const next = activeCues(cues, fileTime(v, timeline) - offset);
      if (next.length !== current.length || next.some((c, i) => c !== current[i])) {
        current = next;
        setShown(next);
      }
    };
    const loop = () => {
      check();
      frame = requestAnimationFrame(loop);
    };
    const start = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(loop);
    };
    const stop = () => {
      cancelAnimationFrame(frame);
      check();
    };
    if (!v.paused) start();
    else check();
    v.addEventListener("play", start);
    v.addEventListener("pause", stop);
    v.addEventListener("seeked", check);
    v.addEventListener("timeupdate", check);
    v.addEventListener(TIMELINE_EVENT, check);
    return () => {
      cancelAnimationFrame(frame);
      v.removeEventListener("play", start);
      v.removeEventListener("pause", stop);
      v.removeEventListener("seeked", check);
      v.removeEventListener("timeupdate", check);
      v.removeEventListener(TIMELINE_EVENT, check);
    };
  }, [video, timeline, cues, offset]);

  if (shown.length === 0) return null;
  return (
    <div className={`subtitles sub-${size}`} aria-live="off">
      {shown.map((cue, ci) => (
        <p key={`${cue.start}-${ci}`}>
          {cue.lines.map((line, li) => (
            <span className="sub-line" key={li}>
              {line.map((s, si) => (
                <span
                  key={si}
                  className={[s.italic && "i", s.bold && "b", s.underline && "u"].filter(Boolean).join(" ") || undefined}
                >
                  {s.text}
                </span>
              ))}
            </span>
          ))}
        </p>
      ))}
    </div>
  );
}
