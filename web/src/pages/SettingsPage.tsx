import { useEffect, useId, useState, type FormEvent, type ReactNode } from "react";
import {
  api,
  ApiError,
  errorText,
  type Setting,
  type Settings,
  type SettingsGroup,
  type SettingsPatch,
  type SettingValue,
  type Status,
} from "../api";
import { formatSize, percent } from "../format";
import { href } from "../router";
import { BackIcon } from "../components/Icons";

// The page is drawn from the settings schema the server sends: one panel per
// group, one control per setting type. Only the cache usage meter and the
// System panel are not settings.

export function SettingsPage() {
  const [status, setStatus] = useState<Status | null>(null);
  const [settings, setSettings] = useState<Settings | null>(null);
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
      .then(setSettings)
      .catch((err: unknown) => setLoadError(errorText(err)));
    const t = window.setInterval(() => {
      if (!document.hidden) void loadStatus();
    }, 5000);
    return () => window.clearInterval(t);
  }, []);

  const onSaved = (s: Settings) => {
    setSettings(s);
    void loadStatus();
  };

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

      {settings?.groups.map((group) => (
        <GroupPanel key={group.id} group={group} onSaved={onSaved}>
          {group.id === "cache" && status && <CacheUsage status={status} />}
        </GroupPanel>
      ))}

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

/** What the user has typed or toggled but not saved yet, by key. */
type Drafts = Record<string, string | boolean>;

const editable = (s: Setting) => !s.locked && !s.envOnly;

/** The text an input shows for a saved value. */
function inputText(s: Setting): string {
  return s.value === undefined ? "" : String(s.value);
}

/** A value for reading, not editing. */
function displayValue(s: Setting, v: SettingValue | undefined): string {
  if (s.type === "secret") return s.set ? "Set" : "Not set";
  if (typeof v === "boolean") return v ? "On" : "Off";
  if (v === undefined || v === "") return "None";
  if (s.type === "enum") return s.options?.find((o) => o.value === v)?.label ?? String(v);
  return s.unit ? `${v} ${s.unit}` : String(v);
}

/** Turns a draft into the value to send, or a message saying what is wrong. */
function parseDraft(s: Setting, draft: string | boolean): { value: SettingValue } | { error: string } {
  if (typeof draft === "boolean") return { value: draft };
  if (s.type === "int" || s.type === "number") {
    const n = Number(draft.trim());
    if (draft.trim() === "" || !Number.isFinite(n)) return { error: "Enter a number." };
    return { value: n };
  }
  if (s.type === "secret" && draft === "") return { error: "Enter a value, or cancel." };
  return { value: draft };
}

type GroupProps = { group: SettingsGroup; onSaved: (s: Settings) => void; children?: ReactNode };

function GroupPanel({ group, onSaved, children }: GroupProps) {
  const [drafts, setDrafts] = useState<Drafts>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [message, setMessage] = useState<{ kind: "ok" | "error"; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const headingId = useId();
  const dirty = Object.keys(drafts).length > 0;

  const setDraft = (s: Setting, draft: string | boolean | undefined) => {
    setDrafts((d) => {
      const next = { ...d };
      // A draft equal to the saved value is no change at all.
      const unchanged = s.type !== "secret" && (draft === s.value || draft === inputText(s));
      if (draft === undefined || unchanged) delete next[s.key];
      else next[s.key] = draft;
      return next;
    });
    setErrors((e) => {
      const { [s.key]: _, ...rest } = e;
      return rest;
    });
    setMessage(null);
  };

  const send = async (patch: SettingsPatch) => {
    setBusy(true);
    setMessage(null);
    try {
      const saved = await api.updateSettings(patch);
      setDrafts((d) => {
        const next = { ...d };
        for (const key of Object.keys(patch)) delete next[key];
        return next;
      });
      setErrors({});
      onSaved(saved);
      setMessage({ kind: "ok", text: "Saved." });
    } catch (err) {
      const fields = err instanceof ApiError ? err.fields : {};
      setErrors(fields);
      setMessage({
        kind: "error",
        text: Object.keys(fields).length > 0 ? "Nothing was saved; fix the fields marked below." : errorText(err),
      });
    } finally {
      setBusy(false);
    }
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const patch: SettingsPatch = {};
    const invalid: Record<string, string> = {};
    for (const s of group.settings) {
      const draft = drafts[s.key];
      if (draft === undefined) continue;
      const parsed = parseDraft(s, draft);
      if ("error" in parsed) invalid[s.key] = parsed.error;
      else patch[s.key] = parsed.value;
    }
    if (Object.keys(invalid).length > 0) {
      setErrors(invalid);
      setMessage({ kind: "error", text: "Nothing was saved; fix the fields marked below." });
      return;
    }
    void send(patch);
  };

  const anyEditable = group.settings.some(editable);

  return (
    <section className="panel" aria-labelledby={headingId}>
      <h2 id={headingId} className="panel-title">
        {group.label}
      </h2>
      {children}
      <form className="settings-form" onSubmit={submit} noValidate>
        {group.settings.map((s) => (
          <SettingField
            key={s.key}
            setting={s}
            draft={drafts[s.key]}
            error={errors[s.key]}
            busy={busy}
            onDraft={(d) => setDraft(s, d)}
            onReset={() => void send({ [s.key]: null })}
          />
        ))}
        {anyEditable && (
          <div className="settings-actions">
            <button type="submit" className="button primary" disabled={busy || !dirty}>
              {busy ? "Saving…" : "Save"}
            </button>
            <p
              className={message?.kind === "error" ? "form-error" : "form-ok"}
              role={message?.kind === "error" ? "alert" : "status"}
            >
              {message?.text}
            </p>
          </div>
        )}
      </form>
    </section>
  );
}

type FieldProps = {
  setting: Setting;
  draft: string | boolean | undefined;
  error: string | undefined;
  busy: boolean;
  onDraft: (draft: string | boolean | undefined) => void;
  onReset: () => void;
};

function SettingField({ setting: s, draft, error, busy, onDraft, onReset }: FieldProps) {
  const id = useId();
  const helpId = `${id}-help`;
  const errorId = `${id}-error`;
  const describedBy = [s.help ? helpId : "", error ? errorId : ""].filter(Boolean).join(" ") || undefined;
  const canEdit = editable(s);

  let control: ReactNode;
  if (!canEdit) {
    control = <p className="setting-value">{displayValue(s, s.value)}</p>;
  } else if (s.type === "bool") {
    const on = typeof draft === "boolean" ? draft : s.value === true;
    control = (
      <button
        type="button"
        id={id}
        className="switch"
        role="switch"
        aria-checked={on}
        aria-describedby={describedBy}
        onClick={() => onDraft(!on)}
      >
        <span className="switch-track" aria-hidden="true" />
        <span>{on ? "On" : "Off"}</span>
      </button>
    );
  } else if (s.type === "enum") {
    control = (
      <select
        id={id}
        value={typeof draft === "string" ? draft : inputText(s)}
        aria-invalid={error ? true : undefined}
        aria-describedby={describedBy}
        onChange={(e) => onDraft(e.target.value)}
      >
        {s.options?.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
    );
  } else if (s.type === "secret") {
    control = (
      <SecretControl
        id={id}
        setting={s}
        draft={typeof draft === "string" ? draft : undefined}
        invalid={Boolean(error)}
        describedBy={describedBy}
        busy={busy}
        onDraft={onDraft}
        onClear={onReset}
      />
    );
  } else {
    const numeric = s.type === "int" || s.type === "number";
    const input = (
      <input
        id={id}
        type={numeric ? "number" : "text"}
        inputMode={s.type === "int" ? "numeric" : s.type === "number" ? "decimal" : undefined}
        min={s.min}
        max={s.max}
        step={s.step ?? (numeric ? "any" : undefined)}
        spellCheck={numeric ? undefined : false}
        autoComplete="off"
        value={typeof draft === "string" ? draft : inputText(s)}
        aria-invalid={error ? true : undefined}
        aria-describedby={describedBy}
        onChange={(e) => onDraft(e.target.value)}
      />
    );
    control = s.unit ? (
      <div className="input-unit">
        {input}
        <span aria-hidden="true">{s.unit}</span>
      </div>
    ) : (
      input
    );
  }

  return (
    <div className="setting">
      {canEdit ? (
        <label htmlFor={id} className="setting-label">
          {s.label}
          {s.unit && <span className="visually-hidden"> in {s.unit}</span>}
        </label>
      ) : (
        <span className="setting-label">{s.label}</span>
      )}
      {control}
      {s.help && (
        <p className="hint" id={helpId}>
          {s.help}
        </p>
      )}
      {s.locked && s.env && (
        <p className="setting-note">
          Set by <code>{s.env}</code>.
        </p>
      )}
      {!s.locked && s.envOnly && s.env && (
        <p className="setting-note">
          Can only be changed with <code>{s.env}</code>.
        </p>
      )}
      {s.pendingRestart && <p className="setting-note restart-note">Restart Phinema to apply.</p>}
      {canEdit && s.source === "saved" && s.type !== "secret" && (
        <button type="button" className="link-button setting-reset" disabled={busy} onClick={onReset}>
          Reset to default ({displayValue(s, s.default)})
        </button>
      )}
      {error && (
        <p className="form-error" id={errorId} role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

type SecretProps = {
  id: string;
  setting: Setting;
  /** Undefined while not being replaced. */
  draft: string | undefined;
  invalid: boolean;
  describedBy: string | undefined;
  busy: boolean;
  onDraft: (draft: string | undefined) => void;
  onClear: () => void;
};

/** A write-only field: the saved value is never shown, only whether one is set. */
function SecretControl({ id, setting: s, draft, invalid, describedBy, busy, onDraft, onClear }: SecretProps) {
  if (s.set && draft === undefined) {
    return (
      <div className="secret-row">
        <span className="setting-value" id={id}>
          Set
        </span>
        <button type="button" className="button small" disabled={busy} onClick={() => onDraft("")}>
          Replace
        </button>
        {s.source === "saved" && (
          <button type="button" className="button small" disabled={busy} onClick={onClear}>
            Clear
          </button>
        )}
      </div>
    );
  }
  return (
    <div className="secret-row">
      <input
        id={id}
        type="password"
        autoComplete="off"
        spellCheck={false}
        placeholder={s.set ? "New value" : "Not set"}
        value={draft ?? ""}
        aria-invalid={invalid ? true : undefined}
        aria-describedby={describedBy}
        onChange={(e) => onDraft(e.target.value === "" && !s.set ? undefined : e.target.value)}
      />
      {s.set && (
        <button type="button" className="button small" disabled={busy} onClick={() => onDraft(undefined)}>
          Cancel
        </button>
      )}
    </div>
  );
}
