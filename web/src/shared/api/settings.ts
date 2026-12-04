// Typed wrappers for the settings endpoints.

import { json, jsonBody } from "./client";

export type SettingType = "bool" | "int" | "number" | "string" | "enum" | "secret";
export type SettingValue = boolean | number | string;

/** One declared setting, as GET /api/settings describes it. */
export type Setting = {
  key: string;
  type: SettingType;
  label: string;
  help?: string;
  unit?: string;
  min?: number;
  max?: number;
  step?: number;
  options?: { value: string; label: string }[];
  /** Absent for secrets, which report `set` instead. */
  default?: SettingValue;
  value?: SettingValue;
  set?: boolean;
  source: "default" | "saved" | "env";
  /** The environment variable that pins the setting. */
  env?: string;
  /** Pinned by its environment variable; cannot be changed here. */
  locked: boolean;
  /** Can only ever come from the environment. */
  envOnly?: boolean;
  restart?: boolean;
  /** Saved, but takes effect only after a restart. */
  pendingRestart?: boolean;
};
export type SettingsGroup = { id: string; label: string; settings: Setting[] };
export type Settings = { groups: SettingsGroup[] };
/** New values by key; null resets a key to its default. */
export type SettingsPatch = Record<string, SettingValue | null>;

export const api = {
  settings: () => json<Settings>("/api/settings"),

  /** Saves every key or none; on failure the ApiError's `fields` says why per key. */
  updateSettings: (patch: SettingsPatch) =>
    json<Settings>("/api/settings", { method: "PATCH", ...jsonBody(patch) }),
};
