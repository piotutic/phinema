// What the browser can do around the video: fullscreen, picture-in-picture,
// AirPlay and other remote playback, volume. Only built-in APIs; the
// prefixed WebKit ones are typed here because the DOM library leaves them out.

type WebkitDocument = Document & {
  webkitFullscreenElement?: Element | null;
  webkitExitFullscreen?: () => void;
};

type WebkitElement = HTMLElement & { webkitRequestFullscreen?: () => void };

export type WebkitVideo = HTMLVideoElement & {
  /** iPhone Safari: fullscreen exists only for the video element itself. */
  webkitEnterFullscreen?: () => void;
  webkitSupportsFullscreen?: boolean;
  webkitShowPlaybackTargetPicker?: () => void;
  webkitSupportsPresentationMode?: (mode: string) => boolean;
  webkitSetPresentationMode?: (mode: string) => void;
  webkitPresentationMode?: string;
};

export function fullscreenElement(): Element | null {
  const doc = document as WebkitDocument;
  return document.fullscreenElement ?? doc.webkitFullscreenElement ?? null;
}

export function canFullscreen(video: WebkitVideo): boolean {
  const root = document.documentElement as WebkitElement;
  return typeof root.requestFullscreen === "function" || typeof root.webkitRequestFullscreen === "function" || Boolean(video.webkitSupportsFullscreen);
}

/** Fullscreen for the whole player, so its controls stay; the video alone on iPhone. */
export function toggleFullscreen(root: HTMLElement, video: WebkitVideo): void {
  const doc = document as WebkitDocument;
  if (fullscreenElement()) {
    if (document.exitFullscreen) void document.exitFullscreen().catch(() => undefined);
    else doc.webkitExitFullscreen?.();
    return;
  }
  const el = root as WebkitElement;
  if (typeof el.requestFullscreen === "function") {
    void el.requestFullscreen({ navigationUI: "hide" }).catch(() => video.webkitEnterFullscreen?.());
  } else if (el.webkitRequestFullscreen) {
    el.webkitRequestFullscreen();
  } else {
    video.webkitEnterFullscreen?.();
  }
}

export function canPip(video: WebkitVideo): boolean {
  if (document.pictureInPictureEnabled && !video.disablePictureInPicture) return true;
  return Boolean(video.webkitSupportsPresentationMode?.("picture-in-picture"));
}

export function inPip(video: WebkitVideo): boolean {
  return document.pictureInPictureElement === video || video.webkitPresentationMode === "picture-in-picture";
}

export function togglePip(video: WebkitVideo): void {
  if (document.pictureInPictureEnabled) {
    if (document.pictureInPictureElement) void document.exitPictureInPicture().catch(() => undefined);
    else void video.requestPictureInPicture().catch(() => undefined);
    return;
  }
  video.webkitSetPresentationMode?.(inPip(video) ? "inline" : "picture-in-picture");
}

let volumeSettable: boolean | null = null;

/** iOS ignores volume set from script (the hardware buttons own it). */
export function canSetVolume(): boolean {
  if (volumeSettable === null) {
    const probe = document.createElement("video");
    probe.volume = 0.5;
    volumeSettable = probe.volume === 0.5;
  }
  return volumeSettable;
}

/** Smart TV browsers, whose remotes have no keyboard and own the volume. */
export function isTv(): boolean {
  return /SMART-TV|SmartTV|Tizen|Web0S|webOS|NetCast|HbbTV|BRAVIA|AFT[A-Z]|Android TV|GoogleTV|CrKey|VIDAA/i.test(
    navigator.userAgent,
  );
}

/**
 * Up/Down change the volume on a computer with a mouse; on a TV and on touch
 * devices they bring up the controls instead (the TV's remote has volume).
 */
export function arrowsSetVolume(): boolean {
  return canSetVolume() && !isTv() && window.matchMedia("(any-pointer: fine)").matches;
}

/** Touch-first devices get no hover previews and bigger tap targets. */
export function coarsePointer(): boolean {
  return window.matchMedia("(pointer: coarse)").matches;
}
