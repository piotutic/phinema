import { useEffect, useRef, useState, type RefObject } from "react";
import { api, type MediaInfo, type SubtitleTrack } from "../api";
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
  failed: boolean;
  /** Seconds added to every cue; positive shows them later. */
  offset: number;
  setOffset: (s: number) => void;
};

const playable = (t: SubtitleTrack) => t.kind === "text" && t.supported && t.ready && t.url !== null;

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

/** Which subtitle track shows, its cues, and the sync offset. */
export function useSubtitleChoice(media: MediaInfo | null, language: string): SubtitleChoice {
  const tracks = media?.subtitles ?? [];
  const [selected, setSelected] = useState<string | null>(null);
  const [cues, setCues] = useState<Cue[]>([]);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const [offset, setOffset] = useState(0);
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
  useEffect(() => {
    setFailed(false);
    if (!selected || !url) {
      setCues([]);
      return;
    }
    const hit = cache.current.get(selected);
    if (hit) {
      setCues(hit);
      return;
    }
    let cancelled = false;
    setLoading(true);
    api
      .subtitleText(url)
      .then((text) => {
        if (cancelled) return;
        const parsed = parseVtt(text);
        cache.current.set(selected, parsed);
        setCues(parsed);
      })
      .catch(() => !cancelled && setFailed(true))
      .finally(() => !cancelled && setLoading(false));
    return () => {
      cancelled = true;
    };
  }, [selected, url]);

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
  return { tracks, selected, select, toggle, cues, loading, failed, offset, setOffset };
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
