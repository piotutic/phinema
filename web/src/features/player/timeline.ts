// The file's own time, which everything in the player shows and saves. A
// file played directly has the element's time; a conversion session starts
// part of the way in, so its element time 0 is the session's start, and
// while a new session is on its way there is no element time at all.

/** Shared by the source and everything that reads or sets the position. */
export type Timeline = {
  /** File time of the element's time 0: a session's start, 0 when playing directly. */
  offset: number;
  /** The element's duration is not the file's (a session): use `duration`. */
  converted: boolean;
  /** The file's length from media info; 0 when unknown. */
  duration: number;
  /** While a new source loads: the file time it will start at. */
  pending: number | null;
  /** Seeks to a file time: within what the source has, or by starting a new one. */
  seek: ((t: number) => void) | null;
};

export function newTimeline(): Timeline {
  return { offset: 0, converted: false, duration: 0, pending: null, seek: null };
}

/** Fired on the video element when the timeline changes without a media event. */
export const TIMELINE_EVENT = "phinema-timeline";

export function timelineChanged(v: HTMLVideoElement): void {
  v.dispatchEvent(new Event(TIMELINE_EVENT));
}

/** The position in the file. */
export function fileTime(v: HTMLVideoElement, tl: Timeline): number {
  return tl.pending ?? v.currentTime + tl.offset;
}

/** The file's length, or 0 while unknown. */
export function fileDuration(v: HTMLVideoElement, tl: Timeline): number {
  const own = Number.isFinite(v.duration) && v.duration > 0 ? v.duration : 0;
  if (tl.converted) return tl.duration > 0 ? tl.duration : own + tl.offset;
  return own > 0 ? own : tl.duration;
}

/** The element's buffered ranges in file time. */
export function fileBuffered(v: HTMLVideoElement, tl: Timeline): [number, number][] {
  if (tl.pending !== null) return [];
  const out: [number, number][] = [];
  for (let i = 0; i < v.buffered.length; i++) out.push([v.buffered.start(i) + tl.offset, v.buffered.end(i) + tl.offset]);
  return out;
}

/** Seeks to a file time through the timeline's source, or on the element itself. */
export function seekFile(v: HTMLVideoElement, tl: Timeline, t: number): void {
  if (tl.seek) tl.seek(t);
  else v.currentTime = t;
}
