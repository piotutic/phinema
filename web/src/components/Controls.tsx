import { useState } from "react";
import { Modal } from "./Dialog";
import { Icon } from "./Icons";

export type Option = { value: string; label: string };

/** A row of mutually exclusive buttons; Left/Right moves between them. */
export function Segmented({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: Option[];
  value: string;
  onChange: (v: string) => void;
}) {
  return (
    <div className="segmented" role="radiogroup" aria-label={label} data-nav-group="row">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={o.value === value}
          onClick={() => o.value !== value && onChange(o.value)}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** An on/off switch with its state written next to it. */
export function Switch({
  checked,
  onChange,
  label,
  describedBy,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label: string;
  describedBy?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      className="switch"
      aria-checked={checked}
      aria-label={label}
      aria-describedby={describedBy}
      onClick={() => onChange(!checked)}
    >
      <span className="switch-track" aria-hidden="true">
        <span className="switch-knob" />
      </span>
      <span className="switch-text" aria-hidden="true">
        {checked ? "On" : "Off"}
      </span>
    </button>
  );
}

/**
 * A button showing the current choice that opens a list of all of them:
 * easier with a remote than a native select, which grabs the arrow keys.
 */
export function Picker({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: Option[];
  value: string;
  onChange: (v: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const current = options.find((o) => o.value === value)?.label ?? value;
  return (
    <>
      <button
        type="button"
        className="btn picker"
        aria-haspopup="dialog"
        aria-label={`${label}: ${current}`}
        onClick={() => setOpen(true)}
      >
        <span>{current}</span>
        <Icon name="down" />
      </button>
      {open && (
        <Modal title={label} onClose={() => setOpen(false)}>
          <ul className="menu" role="listbox" aria-label={label} data-nav-group="column">
            {options.map((o) => (
              <li key={o.value}>
                <button
                  type="button"
                  role="option"
                  aria-selected={o.value === value}
                  className="menu-item"
                  data-autofocus={o.value === value ? true : undefined}
                  onClick={() => {
                    setOpen(false);
                    if (o.value !== value) onChange(o.value);
                  }}
                >
                  <span>{o.label}</span>
                  {o.value === value && <Icon name="check" className="menu-check" />}
                </button>
              </li>
            ))}
          </ul>
        </Modal>
      )}
    </>
  );
}
