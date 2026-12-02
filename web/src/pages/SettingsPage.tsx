import { useEffect, useId, useState, type FormEvent } from "react";
import { api, errorText, type Status } from "../api";
import { formatSize, percent } from "../format";
import { href } from "../router";
import { BackIcon } from "../components/Icons";

// The limit field is in GB using the same 1024-based units as formatSize, so
// the number typed matches the number shown on the usage bar.
const GB = 1024 ** 3;

function toGB(bytes: number): string {
  return String(Math.round((bytes / GB) * 10) / 10);
}

export function SettingsPage() {
  const [status, setStatus] = useState<Status | null>(null);
  const [limit, setLimit] = useState("");
  const [loadError, setLoadError] = useState<string | null>(null);

  const loadStatus = () =>
    api
      .status()
      .then(setStatus)
      .catch((err: unknown) => setLoadError(errorText(err)));

  useEffect(() => {
    void loadStatus();
    api
      .settings()
      .then((s) => setLimit(toGB(s.cacheLimitBytes)))
      .catch((err: unknown) => setLoadError(errorText(err)));
    const t = window.setInterval(() => {
      if (!document.hidden) void loadStatus();
    }, 5000);
    return () => window.clearInterval(t);
  }, []);

  return (
    <div className="page narrow">
      <a className="back-link" href={href.library}>
        <BackIcon size={16} />
        <span>Library</span>
      </a>
      <h1 className="page-title">Settings</h1>
      {loadError && (
        <div className="banner error" role="alert">
          {loadError}
        </div>
      )}

      <section className="panel" aria-labelledby="cache-heading">
        <h2 id="cache-heading" className="panel-title">
          Cache
        </h2>
        {status && <CacheUsage status={status} />}
        <CacheLimitForm
          value={limit}
          onChange={setLimit}
          onSaved={(bytes) => {
            setLimit(toGB(bytes));
            void loadStatus();
          }}
        />
        <p className="hint">
          When the cache grows past this limit, the least recently watched items that are not kept
          are removed from disk; they stay in your library and download again when you play them.
        </p>
      </section>

      <section className="panel" aria-labelledby="system-heading">
        <h2 id="system-heading" className="panel-title">
          System
        </h2>
        <dl className="facts">
          <dt>ffmpeg</dt>
          <dd>
            {status === null ? "…" : status.ffmpeg ? (
              <span className="ok">Found</span>
            ) : (
              <span className="warn">Not found</span>
            )}
          </dd>
          <dt>Version</dt>
          <dd>{status?.version || "…"}</dd>
        </dl>
      </section>
    </div>
  );
}

function CacheUsage({ status }: { status: Status }) {
  const pct = percent(status.cacheUsed, status.cacheLimit);
  const over = status.cacheLimit > 0 && status.cacheUsed > status.cacheLimit;
  return (
    <div className="usage">
      <div
        className={over ? "meter large over" : "meter large"}
        role="progressbar"
        aria-label="Cache used"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct}
        aria-valuetext={`${formatSize(status.cacheUsed)} of ${formatSize(status.cacheLimit)}`}
      >
        <span style={{ width: `${pct}%` }} />
      </div>
      <p className="small">
        <strong>{formatSize(status.cacheUsed)}</strong>
        <span className="muted"> of {formatSize(status.cacheLimit)} used</span>
      </p>
    </div>
  );
}

type FormProps = {
  value: string;
  onChange: (v: string) => void;
  onSaved: (bytes: number) => void;
};

function CacheLimitForm({ value, onChange, onSaved }: FormProps) {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ kind: "ok" | "error"; text: string } | null>(null);
  const id = useId();

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const gb = Number(value);
    if (!Number.isFinite(gb) || gb <= 0) {
      setMessage({ kind: "error", text: "Enter a size in GB greater than zero." });
      return;
    }
    setBusy(true);
    setMessage(null);
    try {
      const saved = await api.saveSettings({ cacheLimitBytes: Math.round(gb * GB) });
      onSaved(saved.cacheLimitBytes);
      setMessage({ kind: "ok", text: "Saved." });
    } catch (err) {
      setMessage({ kind: "error", text: errorText(err) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <form className="limit-form" onSubmit={submit}>
      <label htmlFor={`${id}-limit`}>
        Cache limit <span className="visually-hidden">in GB</span>
      </label>
      <div className="limit-row">
        <div className="input-unit">
          <input
            id={`${id}-limit`}
            type="number"
            inputMode="decimal"
            min="0.1"
            step="any"
            value={value}
            onChange={(e) => {
              onChange(e.target.value);
              setMessage(null);
            }}
            aria-describedby={`${id}-msg`}
          />
          <span aria-hidden="true">GB</span>
        </div>
        <button type="submit" className="button primary" disabled={busy}>
          {busy ? "Saving…" : "Save"}
        </button>
      </div>
      <p
        id={`${id}-msg`}
        className={message?.kind === "error" ? "form-error" : "form-ok"}
        role={message?.kind === "error" ? "alert" : "status"}
      >
        {message?.text}
      </p>
    </form>
  );
}
