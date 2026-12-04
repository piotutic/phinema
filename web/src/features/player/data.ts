// What the player asks the server besides the stream and subtitles (see
// Subtitles.tsx): media info, live download stats (polled every second) and
// the show's episodes. Every poll stops when the player closes.

import { useCallback, useEffect, useRef, useState } from "react";
import { api as libraryApi, type TitleDetail } from "../../shared/api/library";
import { api, type ItemStats, type MediaInfo } from "../../shared/api/playback";

const STATS_MS = 1000;

/**
 * Media info, or null while it loads and when it cannot be had (no ffmpeg,
 * an unreadable file): the player then simply does without it.
 */
export function useMediaInfo(id: number): { media: MediaInfo | null; settled: boolean } {
  const [media, setMedia] = useState<MediaInfo | null>(null);
  const [settled, setSettled] = useState(false);
  const alive = useRef(true);

  const load = useCallback(async () => {
    try {
      const m = await api.media(id);
      if (alive.current) setMedia(m);
    } catch {
      // Without media info there are no subtitle or audio menus, and no
      // conversion; the file is played as it is.
    } finally {
      if (alive.current) setSettled(true);
    }
  }, [id]);

  useEffect(() => {
    alive.current = true;
    setMedia(null);
    setSettled(false);
    void load();
    return () => {
      alive.current = false;
    };
  }, [load]);

  return { media, settled };
}

/** Peers, speeds and downloaded ranges, every second while the tab is visible. */
export function useStats(id: number): ItemStats | null {
  const [stats, setStats] = useState<ItemStats | null>(null);
  useEffect(() => {
    let timer = 0;
    let stopped = false;
    const tick = async () => {
      if (!document.hidden) {
        try {
          const s = await api.stats(id);
          if (!stopped) setStats(s);
        } catch {
          // Shown as unknown until the next answer.
        }
      }
      if (!stopped) timer = window.setTimeout(() => void tick(), STATS_MS);
    };
    void tick();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [id]);
  return stats;
}

/** The show an episode belongs to, for its name, the episode list and Previous. */
export function useTitleDetail(titleId: number | null): TitleDetail | null {
  const [detail, setDetail] = useState<TitleDetail | null>(null);
  useEffect(() => {
    if (titleId == null) return;
    let cancelled = false;
    libraryApi
      .title(titleId)
      .then((d) => !cancelled && setDetail(d))
      .catch(() => {
        // The player works without it; it only loses the episode list.
      });
    return () => {
      cancelled = true;
    };
  }, [titleId]);
  return detail;
}

/** Whether the byte fraction `f` of the file is downloaded. */
export function downloadedAt(stats: ItemStats | null, f: number): boolean {
  return Boolean(stats?.ranges.some(([s, e]) => f >= s && f <= e));
}
