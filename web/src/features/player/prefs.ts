// The player's preferences. Shared ones are server settings (the Playback
// group in Settings); volume, speed and display toggles belong to the device
// and live in localStorage.

import { useEffect, useState } from "react";
import type { Quality } from "../../shared/api/playback";
import { api, type Settings } from "../../shared/api/settings";
import { qualities } from "./direct";

export type SubtitleSize = "small" | "medium" | "large" | "huge";

export const subtitleSizes: { value: SubtitleSize; label: string }[] = [
  { value: "small", label: "Small" },
  { value: "medium", label: "Medium" },
  { value: "large", label: "Large" },
  { value: "huge", label: "Extra large" },
];

export type PlaybackSettings = {
  autoplayNext: boolean;
  skipSeconds: number;
  subtitleLanguage: string;
  audioLanguage: string;
  subtitleSize: SubtitleSize;
  /** The quality the player starts with. */
  quality: Quality;
};

const defaults: PlaybackSettings = {
  autoplayNext: true,
  skipSeconds: 10,
  subtitleLanguage: "",
  audioLanguage: "",
  subtitleSize: "medium",
  quality: "original",
};

function read(s: Settings): PlaybackSettings {
  const values = new Map(s.groups.flatMap((g) => g.settings.map((x) => [x.key, x.value] as const)));
  const bool = (k: string, d: boolean) => (typeof values.get(k) === "boolean" ? (values.get(k) as boolean) : d);
  const num = (k: string, d: number) => (typeof values.get(k) === "number" ? (values.get(k) as number) : d);
  const str = (k: string, d: string) => (typeof values.get(k) === "string" ? (values.get(k) as string) : d);
  const size = str("playback.subtitle_size", defaults.subtitleSize);
  const quality = str("playback.quality", defaults.quality);
  return {
    autoplayNext: bool("playback.autoplay_next", defaults.autoplayNext),
    skipSeconds: Math.max(1, num("playback.skip_seconds", defaults.skipSeconds)),
    subtitleLanguage: str("playback.subtitle_language", ""),
    audioLanguage: str("playback.audio_language", ""),
    subtitleSize: subtitleSizes.some((o) => o.value === size) ? (size as SubtitleSize) : defaults.subtitleSize,
    quality: qualities.find((o) => o.value === quality)?.value ?? defaults.quality,
  };
}

/**
 * The Playback settings, read once when the player opens. Until they arrive
 * (or if they cannot be read) the defaults apply; `ready` says they are in
 * or will not come.
 */
export function usePlaybackSettings(): [PlaybackSettings & { ready: boolean }, (size: SubtitleSize) => void] {
  const [settings, setSettings] = useState({ ...defaults, ready: false });
  useEffect(() => {
    let cancelled = false;
    api
      .settings()
      .then((s) => !cancelled && setSettings({ ...read(s), ready: true }))
      .catch(() => {
        // The defaults are fine to play with.
        if (!cancelled) setSettings((s) => ({ ...s, ready: true }));
      });
    return () => {
      cancelled = true;
    };
  }, []);
  const setSubtitleSize = (size: SubtitleSize) => {
    setSettings((s) => ({ ...s, subtitleSize: size }));
    api.updateSettings({ "playback.subtitle_size": size }).catch(() => {
      // Still applied here; it just is not remembered.
    });
  };
  return [settings, setSubtitleSize];
}

const PREFIX = "phinema.player.";

/** A per-device value; storage can be missing or full, which only loses it. */
export function loadPref<T extends string | number | boolean>(key: string, fallback: T): T {
  try {
    const raw = window.localStorage.getItem(PREFIX + key);
    if (raw === null) return fallback;
    const v: unknown = JSON.parse(raw);
    return typeof v === typeof fallback ? (v as T) : fallback;
  } catch {
    return fallback;
  }
}

export function savePref(key: string, value: string | number | boolean): void {
  try {
    window.localStorage.setItem(PREFIX + key, JSON.stringify(value));
  } catch {
    // Private mode or full storage.
  }
}

/** useState backed by a per-device preference. */
export function useDevicePref<T extends string | number | boolean>(key: string, fallback: T): [T, (v: T) => void] {
  const [value, setValue] = useState(() => loadPref(key, fallback));
  const set = (v: T) => {
    setValue(v);
    savePref(key, v);
  };
  return [value, set];
}
