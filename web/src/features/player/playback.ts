// Progress reports to the server: every few seconds while playing, on pause
// and when leaving, always in the file's own time.

import { useEffect, type RefObject } from "react";
import { api } from "../../shared/api/library";
import { fileDuration, fileTime, type Timeline } from "./timeline";

const REPORT_EVERY_MS = 5000;

export function useProgressReports(video: RefObject<HTMLVideoElement | null>, timeline: Timeline, id: number): void {
  useEffect(() => {
    const v = video.current;
    if (!v) return;
    let lastSent = -1;

    const report = (keepalive: boolean) => {
      // Between sources there is no position to report.
      if (timeline.pending !== null || v.readyState < HTMLMediaElement.HAVE_METADATA) return;
      const duration = fileDuration(v, timeline);
      // Live/unknown lengths report NaN or Infinity; never send those.
      if (!Number.isFinite(duration) || duration <= 0) return;
      const position = v.ended ? duration : Math.min(duration, fileTime(v, timeline));
      if (Math.abs(position - lastSent) < 0.5) return;
      lastSent = position;
      api.saveProgress(id, position, duration, keepalive).catch(() => {
        // A missed report is harmless; the next one carries the position.
        lastSent = -1;
      });
    };

    const onPause = () => report(false);
    const onPageHide = () => report(true);
    const onVisibility = () => {
      if (document.hidden) report(true);
    };
    v.addEventListener("pause", onPause);
    v.addEventListener("ended", onPause);
    window.addEventListener("pagehide", onPageHide);
    document.addEventListener("visibilitychange", onVisibility);
    const timer = window.setInterval(() => {
      if (!v.paused && !v.ended) report(false);
    }, REPORT_EVERY_MS);

    return () => {
      report(true);
      window.clearInterval(timer);
      v.removeEventListener("pause", onPause);
      v.removeEventListener("ended", onPause);
      window.removeEventListener("pagehide", onPageHide);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [video, timeline, id]);
}
