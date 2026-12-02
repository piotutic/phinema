import { memo, useEffect, useRef, useState, type RefObject } from "react";
import { api, type Progress } from "../api";
import { formatClock, fraction } from "../format";
import { CopyLink } from "./CopyLink";

type Props = {
  id: number;
  streamUrl: string;
  /** Saved progress at the time the page opened; used once, for resuming. */
  initialProgress: Progress | null;
  /** File path, only to name the container in the error message. */
  path: string;
};

const REPORT_EVERY_MS = 5000;

type Failure = { title: string; detail: string };

/**
 * The <video> element and everything that talks to it: resume, progress
 * reports and keyboard shortcuts. Memoised with primitive props so library
 * polls never re-render (and never disturb) the element.
 */
export const VideoPlayer = memo(function VideoPlayer({ id, streamUrl, initialProgress, path }: Props) {
  const videoRef = useRef<HTMLVideoElement>(null);
  const [resumedAt, setResumedAt] = useState<number | null>(null);
  const [failure, setFailure] = useState<Failure | null>(null);
  const initial = useRef(initialProgress);

  // Wire up resume, progress reporting and error handling.
  useEffect(() => {
    const video = videoRef.current;
    if (!video) return;
    let metadataLoaded = false;
    let lastSent = -1;

    const report = (keepalive: boolean) => {
      const duration = video.duration;
      // Live/unknown lengths report NaN or Infinity; never send those.
      if (!metadataLoaded || !Number.isFinite(duration) || duration <= 0) return;
      const position = video.ended ? duration : video.currentTime;
      if (Math.abs(position - lastSent) < 0.5) return;
      lastSent = position;
      api.saveProgress(id, position, duration, keepalive).catch(() => {
        // A missed report is harmless; the next one carries the position.
        lastSent = -1;
      });
    };

    const onMetadata = () => {
      metadataLoaded = true;
      const saved = initial.current;
      const f = fraction(saved);
      if (saved && f >= 0.01 && f <= 0.95) {
        video.currentTime = saved.position;
        setResumedAt(saved.position);
      }
      video.play().catch(() => {
        // Autoplay can be refused; the controls are right there.
      });
    };
    const onPause = () => report(false);
    const onEnded = () => report(false);
    const onPageHide = () => report(true);
    const onVisibility = () => {
      if (document.hidden) report(true);
    };
    const onError = () => setFailure(describe(video.error, path));

    video.addEventListener("loadedmetadata", onMetadata);
    video.addEventListener("pause", onPause);
    video.addEventListener("ended", onEnded);
    video.addEventListener("error", onError);
    window.addEventListener("pagehide", onPageHide);
    document.addEventListener("visibilitychange", onVisibility);
    // The events may have fired before this effect attached its listeners.
    if (video.error) onError();
    else if (video.readyState >= HTMLMediaElement.HAVE_METADATA) onMetadata();

    const timer = window.setInterval(() => {
      if (!video.paused && !video.ended) report(false);
    }, REPORT_EVERY_MS);

    return () => {
      report(true);
      window.clearInterval(timer);
      video.removeEventListener("loadedmetadata", onMetadata);
      video.removeEventListener("pause", onPause);
      video.removeEventListener("ended", onEnded);
      video.removeEventListener("error", onError);
      window.removeEventListener("pagehide", onPageHide);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [id, path]);

  // Hide the resume note after a while; it is only a confirmation.
  useEffect(() => {
    if (resumedAt === null) return;
    const t = window.setTimeout(() => setResumedAt(null), 12000);
    return () => window.clearTimeout(t);
  }, [resumedAt]);

  useShortcuts(videoRef);

  const startOver = () => {
    const video = videoRef.current;
    if (video) video.currentTime = 0;
    setResumedAt(null);
    video?.focus();
  };

  const absoluteUrl = new URL(streamUrl, window.location.href).href;

  return (
    <div className="player">
      <div className="player-frame">
        <video
          ref={videoRef}
          src={streamUrl}
          controls
          playsInline
          preload="metadata"
          className={failure ? "failed" : undefined}
        />
        {failure && (
          <div className="player-failure" role="alert">
            <h2>{failure.title}</h2>
            <p>{failure.detail}</p>
            <CopyLink url={absoluteUrl} />
          </div>
        )}
      </div>
      <div className="resume-slot" aria-live="polite">
        {resumedAt !== null && (
          <p className="resume-note">
            Resumed at {formatClock(resumedAt)}
            <span aria-hidden="true"> · </span>
            <button type="button" className="link-button" onClick={startOver}>
              Start over
            </button>
          </p>
        )}
      </div>
    </div>
  );
});

function describe(error: MediaError | null, path: string): Failure {
  const ext = /\.([a-z0-9]{2,4})$/i.exec(path)?.[1]?.toUpperCase();
  const what = ext ? `this ${ext} file` : "this file";
  if (error?.code === MediaError.MEDIA_ERR_NETWORK) {
    return {
      title: "The stream stopped loading",
      detail: "The connection to the server was interrupted. Reload the page to try again, or play it in another player.",
    };
  }
  return {
    title: "This browser can’t play this file",
    detail: `The video or audio format of ${what} is not supported here. It still streams fine to a desktop player.`,
  };
}

function isTyping(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return (
    target.isContentEditable ||
    target instanceof HTMLInputElement ||
    target instanceof HTMLTextAreaElement ||
    target instanceof HTMLSelectElement
  );
}

type FullscreenVideo = HTMLVideoElement & { webkitEnterFullscreen?: () => void };

function toggleFullscreen(video: FullscreenVideo) {
  if (document.fullscreenElement) {
    void document.exitFullscreen();
  } else if (video.requestFullscreen) {
    void video.requestFullscreen().catch(() => undefined);
  } else {
    // iPhone Safari only supports fullscreen on the video element itself.
    video.webkitEnterFullscreen?.();
  }
}

/** Space: play/pause, ←/→: seek 10 s, f: fullscreen. */
function useShortcuts(videoRef: RefObject<HTMLVideoElement | null>) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const video = videoRef.current;
      if (!video || e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
      if (isTyping(e.target)) return;
      // Inside an open modal, keys belong to the modal.
      if (e.target instanceof Element && e.target.closest("dialog")) return;

      switch (e.key) {
        case " ":
          // Let a focused button or link handle its own Space press.
          if (e.target instanceof HTMLButtonElement || e.target instanceof HTMLAnchorElement) return;
          e.preventDefault();
          if (video.paused) void video.play().catch(() => undefined);
          else video.pause();
          break;
        case "ArrowLeft":
          e.preventDefault();
          video.currentTime = Math.max(0, video.currentTime - 10);
          break;
        case "ArrowRight":
          e.preventDefault();
          if (Number.isFinite(video.duration)) {
            video.currentTime = Math.min(video.duration, video.currentTime + 10);
          } else {
            video.currentTime += 10;
          }
          break;
        case "f":
        case "F":
          e.preventDefault();
          toggleFullscreen(video);
          break;
      }
    };
    // Capture phase so the native controls do not also act on the same key.
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [videoRef]);
}
