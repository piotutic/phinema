import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from "react";
import type { Setting, SettingValue } from "../../shared/api/settings";
import { Picker, Segmented, Switch } from "../../components/Controls";
import { Icon } from "../../components/Icons";
import { focusables, focusElement } from "../../shared/nav/focus";
import type { Save } from "../SettingsPage";
import { suggestionsFor } from "../../features/settings";

/** A value for reading, not editing. */
export function displayValue(s: Setting, v: SettingValue | undefined): string {
  if (s.type === "secret") return s.set ? "Set" : "Not set";
  if (typeof v === "boolean") return v ? "On" : "Off";
  if (v === undefined || v === "") return "None";
  if (s.type === "enum") return s.options?.find((o) => o.value === v)?.label ?? String(v);
  return s.unit ? `${v} ${s.unit}` : String(v);
}

type RowProps = { setting: Setting; save: Save };

/**
 * One setting: its label and one line of help on the left, the control on
 * the right. Switches and choices save at once; text and numbers on Enter
 * or Save.
 */
export function SettingRow({ setting: s, save }: RowProps) {
  const id = useId();
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const rowRef = useRef<HTMLDivElement>(null);
  const helpId = `${id}-help`;
  const errorId = `${id}-error`;
  const restartId = `${id}-restart`;
  const describedBy =
    [s.pendingRestart ? restartId : "", s.help ? helpId : "", error ? errorId : ""].filter(Boolean).join(" ") || undefined;

  useEffect(() => {
    if (!saved) return;
    const t = window.setTimeout(() => setSaved(false), 1800);
    return () => window.clearTimeout(t);
  }, [saved]);

  /** Puts focus back on the row's control after the focused button went away. */
  const refocus = () =>
    requestAnimationFrame(() => {
      const row = rowRef.current;
      if (!row || row.contains(document.activeElement)) return;
      const first = focusables(row.querySelector(".setting-control") ?? row)[0];
      if (first) focusElement(first);
    });

  const commit = async (value: SettingValue | null): Promise<boolean> => {
    // Controls stay enabled while saving so they keep focus; repeats wait.
    if (busy) return false;
    setBusy(true);
    setError(null);
    const res = await save({ [s.key]: value });
    setBusy(false);
    if (res.ok) setSaved(true);
    else setError(res.error);
    refocus();
    return res.ok;
  };

  const ctl = { id, describedBy, busy, commit, label: s.label, refocus };
  let control: ReactNode;
  if (s.locked) {
    control = <span className="setting-value">{displayValue(s, s.value)}</span>;
  } else if (s.type === "bool") {
    control = <Switch label={s.label} checked={s.value === true} describedBy={describedBy} onChange={(v) => void commit(v)} />;
  } else if (s.type === "enum") {
    const options = s.options ?? [];
    const short = options.length <= 3 && options.every((o) => o.label.length <= 10);
    const Choice = short ? Segmented : Picker;
    control = (
      <Choice label={s.label} options={options} value={String(s.value ?? "")} onChange={(v) => void commit(v)} />
    );
  } else if (s.type === "secret") {
    control = <SecretControl setting={s} {...ctl} />;
  } else {
    control = <TextControl setting={s} {...ctl} />;
  }

  const resettable = !s.locked && s.source === "saved" && s.type !== "secret";

  return (
    <div className={error ? "setting-row invalid" : "setting-row"} ref={rowRef} aria-busy={busy || undefined}>
      <div className="setting-text">
        <label className="setting-label" htmlFor={s.locked || s.type === "bool" || s.type === "enum" ? undefined : id}>
          <span id={`${id}-label`}>{s.label}</span>
          {s.pendingRestart && (
            <span className="tag tag-accent" id={restartId}>
              Restart to apply
            </span>
          )}
        </label>
        {s.help && (
          <span className="setting-help" id={helpId}>
            {s.help}
          </span>
        )}
        {error && (
          <span className="setting-error" id={errorId} role="alert">
            {error}
          </span>
        )}
      </div>
      <div className="setting-control">
        {control}
        {s.locked && s.env && (
          <span className="lock" title={`Set by the ${s.env} environment variable`}>
            <Icon name="lock" />
            <code>{s.env}</code>
          </span>
        )}
        {/* Always there, so the control does not move when it fills. */}
        <span className="setting-reset">
          {resettable && (
            <button
              type="button"
              className="icon-btn small"
              aria-label={`Reset ${s.label} to ${displayValue(s, s.default)}`}
              title={`Reset to ${displayValue(s, s.default)}`}
              onClick={() => void commit(null)}
            >
              <Icon name="reset" />
            </button>
          )}
        </span>
        <span className={saved ? "saved on" : "saved"} aria-live="polite">
          {saved && (
            <>
              <Icon name="check" />
              <span className="visually-hidden">Saved</span>
            </>
          )}
        </span>
      </div>
    </div>
  );
}

type ControlProps = {
  setting: Setting;
  id: string;
  label: string;
  describedBy: string | undefined;
  busy: boolean;
  commit: (v: SettingValue | null) => Promise<boolean>;
  refocus: () => void;
};

/** Text and number settings: edit, then Enter or Save. Escape puts it back. */
function TextControl({ setting: s, id, describedBy, busy, commit }: ControlProps) {
  const saved = s.value === undefined ? "" : String(s.value);
  // null shows the saved value: after a save the field takes the server's
  // form of it (pt-br is saved as pt-BR).
  const [edit, setEdit] = useState<string | null>(null);
  const [base, setBase] = useState(saved);
  const [localError, setLocalError] = useState<string | null>(null);
  // Typed in since it was focused, saved or reverted: only then do Up and
  // Down go to the suggestions instead of the next row (see shared/nav/keys).
  const [typing, setTyping] = useState(false);
  // A save elsewhere (a reset) moves the value; follow it unless editing.
  if (saved !== base) {
    setBase(saved);
    if (edit === base) setEdit(null);
  }
  const draft = edit ?? saved;
  const dirty = draft !== saved;
  const suggestions = suggestionsFor(s.key);
  const listId = `${id}-list`;
  const numeric = s.type === "int" || s.type === "number";

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!dirty) return;
    let value: SettingValue = draft;
    if (numeric) {
      const n = Number(draft.trim());
      if (draft.trim() === "" || !Number.isFinite(n)) return setLocalError("Enter a number.");
      value = n;
    }
    setLocalError(null);
    setTyping(false);
    const submitted = draft;
    // Show the saved form of the value, unless typing went on meanwhile.
    if (await commit(value)) setEdit((current) => (current === submitted ? null : current));
  };

  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key !== "Escape") return;
    setTyping(false);
    if (dirty) {
      // Undo the edit instead of leaving the page.
      e.preventDefault();
      setEdit(null);
      setLocalError(null);
    }
  };

  return (
    <form className="text-control" onSubmit={submit} noValidate>
      <span className={numeric ? "input-num" : "input-plain"}>
        <input
          id={id}
          className="input"
          type="text"
          inputMode={s.type === "int" ? "numeric" : s.type === "number" ? "decimal" : undefined}
          spellCheck={false}
          autoComplete="off"
          value={draft}
          placeholder={s.default === "" ? "None" : undefined}
          list={suggestions ? listId : undefined}
          aria-labelledby={`${id}-label`}
          aria-invalid={localError ? true : undefined}
          aria-describedby={describedBy}
          data-editing={typing || undefined}
          onChange={(e) => {
            setEdit(e.target.value);
            setTyping(true);
            setLocalError(null);
          }}
          onKeyDown={onKey}
          onBlur={() => setTyping(false)}
        />
        {s.unit && <span aria-hidden="true">{s.unit}</span>}
      </span>
      {suggestions && (
        <datalist id={listId}>
          {suggestions.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </datalist>
      )}
      {dirty && (
        <button type="submit" className="btn small primary" disabled={busy}>
          Save
        </button>
      )}
      {localError && (
        <span className="setting-error" role="alert">
          {localError}
        </span>
      )}
    </form>
  );
}

/** Write-only: shows whether a value is set, never the value. */
function SecretControl({ setting: s, id, label, describedBy, busy, commit, refocus }: ControlProps) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState("");

  if (!editing) {
    return (
      <span className="secret">
        <span className={s.set ? "setting-value" : "setting-value muted"}>{s.set ? "Set" : "Not set"}</span>
        <button type="button" className="btn small" onClick={() => setEditing(true)} aria-describedby={describedBy}>
          {s.set ? "Replace" : "Add"}
        </button>
        {s.set && s.source === "saved" && (
          <button type="button" className="btn small" onClick={() => void commit(null)}>
            Clear
          </button>
        )}
      </span>
    );
  }

  const cancel = () => {
    setEditing(false);
    setDraft("");
    refocus();
  };
  return (
    <form
      className="text-control"
      onSubmit={(e) => {
        e.preventDefault();
        if (!draft) return;
        void commit(draft).then((ok) => ok && cancel());
      }}
    >
      <input
        id={id}
        className="input"
        type="password"
        autoComplete="off"
        spellCheck={false}
        placeholder={s.set ? "New value" : "Paste the key"}
        aria-label={label}
        aria-describedby={describedBy}
        value={draft}
        autoFocus
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.preventDefault();
            cancel();
          }
        }}
      />
      <button type="submit" className="btn small primary" disabled={busy || !draft}>
        Save
      </button>
      <button type="button" className="btn small" onClick={cancel}>
        Cancel
      </button>
    </form>
  );
}
