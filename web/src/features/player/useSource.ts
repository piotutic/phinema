// The Source as React state: it is made per file, and once media info, the
// status and the settings are in, it loads what plays best from where the
// viewer left off; later changes of track, quality or conversion switch it.

import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import type { Item, Progress } from "../../shared/api/library";
import type { MediaInfo, Quality } from "../../shared/api/playback";
import type { Status } from "../../shared/api/status";
import { fraction } from "../../shared/lib/progress";
import { chooseTarget, type Target } from "./direct";
import { Source, type SourceState } from "./source";
import type { Timeline } from "./timeline";

type Inputs = {
  media: MediaInfo | null;
  /** Media info has arrived, or failed to. */
  mediaSettled: boolean;
  status: Status | null;
  settingsReady: boolean;
  /** Stream index, or null for the file's default track. */
  audio: number | null;
  quality: Quality;
};

const RESUME_NOTE_MS = 12000;
/** Past this, play with what is known rather than wait for the rest. */
const DECIDE_ANYWAY_MS = 4000;

const initial: SourceState = { target: null, session: null, starting: false, error: null };

/** Where to start: the saved position, unless it is at either end or for a file of another length. */
function resumePosition(saved: Progress | null, duration: number): number {
  const f = fraction(saved);
  if (!saved || f < 0.01 || f > 0.95) return 0;
  if (duration > 0 && Math.abs(duration - saved.duration) >= 30) return 0;
  return saved.position;
}

export function useSource(
  video: RefObject<HTMLVideoElement | null>,
  timeline: Timeline,
  item: Item,
  inputs: Inputs,
): { state: SourceState; retry: () => void; resumedAt: number | null; startOver: () => void } {
  const [state, setState] = useState<SourceState>(initial);
  const [resumedAt, setResumedAt] = useState<number | null>(null);
  const [waited, setWaited] = useState(false);
  const source = useRef<Source | null>(null);
  const latest = useRef(inputs);
  latest.current = inputs;
  const saved = useRef(item.progress);

  useEffect(() => {
    const v = video.current;
    if (!v) return;
    const src = new Source({
      video: v,
      timeline,
      itemId: item.id,
      streamUrl: item.streamUrl,
      canConvert: () => latest.current.status?.conversion === true,
      fallback: () => ({ kind: "session", audio: latest.current.audio, quality: latest.current.quality }),
      onChange: setState,
    });
    source.current = src;
    saved.current = item.progress;
    setState(initial);
    setResumedAt(null);
    setWaited(false);
    const t = window.setTimeout(() => setWaited(true), DECIDE_ANYWAY_MS);
    return () => {
      window.clearTimeout(t);
      src.destroy();
      source.current = null;
    };
    // item.progress is read with the item: it is the progress as it was
    // when this file was opened.
  }, [video, timeline, item.id, item.streamUrl]);

  const { media, mediaSettled, status, settingsReady, audio, quality } = inputs;
  useEffect(() => {
    timeline.duration = media?.duration ?? 0;
  }, [timeline, media]);

  const conversion = status?.conversion === true;
  const ready = waited || (settingsReady && status !== null && (mediaSettled || !status.media));
  useEffect(() => {
    const src = source.current;
    const v = video.current;
    if (!src || !v || !ready) return;
    let want: Target = chooseTarget(v, media, conversion, audio, quality);
    if (want.kind === "direct" && src.fellBackToConversion) want = { kind: "session", audio, quality };
    if (src.current) {
      src.switchTo(want);
      return;
    }
    const at = resumePosition(saved.current, media?.duration ?? 0);
    src.load(want, at, true);
    if (at > 0) setResumedAt(at);
  }, [video, ready, media, conversion, audio, quality]);

  // The resume note is only a confirmation; it goes away by itself.
  useEffect(() => {
    if (resumedAt === null) return;
    const t = window.setTimeout(() => setResumedAt(null), RESUME_NOTE_MS);
    return () => window.clearTimeout(t);
  }, [resumedAt]);

  const retry = useCallback(() => source.current?.retry(), []);
  const startOver = useCallback(() => {
    setResumedAt(null);
    source.current?.seek(0);
  }, []);
  return { state, retry, resumedAt, startOver };
}
