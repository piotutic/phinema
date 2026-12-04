// Audio track switching of a directly played file where the browser
// supports it (Safari's HTMLMediaElement.audioTracks). Elsewhere, and in a
// conversion session, another track means another session.

import { useEffect, useState, type RefObject } from "react";
import type { AudioStream } from "../../shared/api/playback";
import { sameLanguage } from "./labels";

/** A track the browser offers to switch. */
export type SwitchableAudio = { enabled: boolean; enable: () => void };

type AudioTrackLike = { enabled: boolean; language: string };
type AudioTrackListLike = {
  readonly length: number;
  [index: number]: AudioTrackLike | undefined;
  addEventListener: (type: "change" | "addtrack" | "removetrack", fn: () => void) => void;
  removeEventListener: (type: "change" | "addtrack" | "removetrack", fn: () => void) => void;
};

function trackList(v: HTMLVideoElement): AudioTrackListLike | null {
  const list = (v as HTMLVideoElement & { audioTracks?: AudioTrackListLike }).audioTracks;
  return list ?? null;
}

/**
 * One switch per media info track when the browser lists the same tracks,
 * else null. The preferred language is picked once, when the tracks appear.
 */
export function useAudioTracks(
  video: RefObject<HTMLVideoElement | null>,
  audio: AudioStream[],
  language: string,
): SwitchableAudio[] | null {
  const [enabled, setEnabled] = useState<boolean[] | null>(null);
  const count = audio.length;
  const wanted = audio.findIndex((a) => sameLanguage(a.language, language));

  useEffect(() => {
    const v = video.current;
    const list = v ? trackList(v) : null;
    if (!list || count < 2) return;
    let picked = false;
    const read = () => {
      if (list.length !== count) {
        setEnabled(null);
        return;
      }
      if (!picked && wanted >= 0) {
        picked = true;
        for (let i = 0; i < list.length; i++) {
          const t = list[i];
          if (t) t.enabled = i === wanted;
        }
      }
      setEnabled(Array.from({ length: list.length }, (_, i) => Boolean(list[i]?.enabled)));
    };
    read();
    list.addEventListener("change", read);
    list.addEventListener("addtrack", read);
    list.addEventListener("removetrack", read);
    return () => {
      list.removeEventListener("change", read);
      list.removeEventListener("addtrack", read);
      list.removeEventListener("removetrack", read);
    };
  }, [video, count, wanted]);

  if (!enabled) return null;
  return enabled.map((on, i) => ({
    enabled: on,
    enable: () => {
      const list = video.current ? trackList(video.current) : null;
      if (!list) return;
      for (let k = 0; k < list.length; k++) {
        const t = list[k];
        if (t) t.enabled = k === i;
      }
    },
  }));
}
