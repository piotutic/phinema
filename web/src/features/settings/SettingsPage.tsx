import { useCallback, useEffect, useState } from "react";
import { ApiError, errorText } from "../../shared/api/client";
import { api, type Setting, type Settings, type SettingsPatch } from "../../shared/api/settings";
import type { Status } from "../../shared/api/status";
import { Icon } from "../../shared/ui/Icons";
import { ErrorState } from "../../shared/ui/States";
import { formatSize, percent, plural } from "../../shared/lib/format";
import { refreshStatus, useStatus } from "../../shared/api/status";
import { SettingRow, displayValue } from "./SettingRow";

// Drawn from the schema GET /api/settings sends: one section per group, one
// row per setting. Settings only the environment can set, and facts about
// the server, are listed quietly under About.

export type SaveResult = { ok: true } | { ok: false; error: string };
export type Save = (patch: SettingsPatch) => Promise<SaveResult>;

export function SettingsPage() {
  const status = useStatus();
  const [settings, setSettings] = useState<Settings | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);

  useEffect(() => {
    api
      .settings()
      .then(setSettings)
      .catch((err: unknown) => setLoadError(errorText(err)));
  }, []);

  const save: Save = useCallback(async (patch) => {
    try {
      setSettings(await api.updateSettings(patch));
      void refreshStatus();
      return { ok: true };
    } catch (err) {
      const key = Object.keys(patch)[0] ?? "";
      const fields = err instanceof ApiError ? err.fields : {};
      return { ok: false, error: fields[key] ? sentence(fields[key]) : errorText(err) };
    }
  }, []);

  if (loadError && !settings) return <ErrorState message={loadError} />;

  const envOnly = settings?.groups.flatMap((g) => g.settings.filter((s) => s.envOnly)) ?? [];

  return (
    <div className="page settings">
      <header className="page-head">
        <h1>Settings</h1>
      </header>
      {!settings ? (
        <div className="settings-section skel" style={{ height: "18rem" }} aria-busy="true" aria-label="Loading" />
      ) : (
        settings.groups.map((group) => {
          const rows = group.settings.filter((s) => !s.envOnly);
          if (rows.length === 0) return null;
          return (
            <section key={group.id} className="settings-group" aria-labelledby={`group-${group.id}`}>
              <h2 id={`group-${group.id}`} className="section-title">
                {group.label}
              </h2>
              <div className="settings-section">
                {group.id === "cache" && status && <CacheUsage status={status} />}
                {group.id === "metadata" && status && <MetadataState status={status} />}
                {rows.map((s) => (
                  <SettingRow key={s.key} setting={s} save={save} />
                ))}
              </div>
            </section>
          );
        })
      )}
      <About status={status} envOnly={envOnly} />
    </div>
  );
}

/** "must be at least 1" -> "Must be at least 1." */
function sentence(text: string): string {
  const t = text.charAt(0).toUpperCase() + text.slice(1);
  return /[.!?]$/.test(t) ? t : `${t}.`;
}

function CacheUsage({ status }: { status: Status }) {
  const pct = percent(status.cacheUsed, status.cacheLimit);
  const over = status.cacheLimit > 0 && status.cacheUsed > status.cacheLimit;
  return (
    <div className="setting-row setting-usage">
      <div className="setting-text">
        <span className="setting-label">In use</span>
        <span className="setting-help">
          {formatSize(status.cacheUsed)} of {formatSize(status.cacheLimit)}
        </span>
      </div>
      <div
        className={over ? "meter over" : "meter"}
        role="progressbar"
        aria-label="Cache used"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct}
        aria-valuetext={`${formatSize(status.cacheUsed)} of ${formatSize(status.cacheLimit)}`}
      >
        <span style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

function MetadataState({ status }: { status: Status }) {
  if (status.metadataError) {
    return (
      <p className="setting-banner error" role="alert">
        <Icon name="alert" />
        {status.metadataError}
      </p>
    );
  }
  const n = status.metadataPending;
  if (!status.metadataEnabled || n === 0) return null;
  return (
    <p className="setting-banner">
      <span className="spinner" aria-hidden="true" />
      {plural(n, "title")} waiting to be looked up
    </p>
  );
}

function About({ status, envOnly }: { status: Status | null; envOnly: Setting[] }) {
  return (
    <section className="settings-group about" aria-labelledby="group-about">
      <h2 id="group-about" className="section-title">
        About
      </h2>
      <dl className="about-list">
        {envOnly.map((s) => (
          <div key={s.key}>
            <dt>{s.label}</dt>
            <dd>
              <span className={s.type === "string" ? "about-value mono" : "about-value"}>{displayValue(s, s.value)}</span>
              {s.env && <code className="about-env">{s.env}</code>}
            </dd>
          </div>
        ))}
        <div>
          <dt>ffmpeg</dt>
          <dd>{status === null ? "…" : status.ffmpeg ? "Found" : <span className="warn">Not found: no thumbnails</span>}</dd>
        </div>
        <div>
          <dt>Version</dt>
          <dd>{status?.version || "…"}</dd>
        </div>
      </dl>
      <p className="attribution">
        Movie and TV information and images come from TMDB. This product uses TMDB and the TMDB APIs but is not
        endorsed, certified, or otherwise approved by TMDB.
      </p>
    </section>
  );
}
