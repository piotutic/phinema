import { useId, useState } from "react";
import { Icon } from "./Icons";

/**
 * navigator.clipboard only exists in secure contexts, and a self-hosted
 * server is often reached over plain http on the LAN, so fall back to the
 * old execCommand path on a selected, read-only field.
 */
async function copyText(text: string, field: HTMLInputElement | null): Promise<boolean> {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Fall through to the legacy path.
    }
  }
  if (!field) return false;
  field.focus();
  field.select();
  try {
    return document.execCommand("copy");
  } catch {
    return false;
  }
}

/** The stream URL with a copy button, for VLC, mpv and other players. */
export function CopyLink({ url, autoFocus }: { url: string; autoFocus?: boolean }) {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");
  const [field, setField] = useState<HTMLInputElement | null>(null);
  const id = useId();

  const copy = async () => {
    setState((await copyText(url, field)) ? "copied" : "failed");
  };

  return (
    <div className="copy-link">
      <label className="visually-hidden" htmlFor={id}>
        Stream link
      </label>
      <div className="copy-link-row">
        <input id={id} className="input" ref={setField} type="text" readOnly value={url} onFocus={(e) => e.target.select()} />
        <button type="button" className="btn primary" onClick={copy} data-autofocus={autoFocus || undefined}>
          <Icon name={state === "copied" ? "check" : "copy"} />
          <span>{state === "copied" ? "Copied" : "Copy"}</span>
        </button>
      </div>
      <p className="hint" aria-live="polite">
        {state === "failed"
          ? "Could not copy. The link is selected; copy it with your keyboard."
          : "Open it in VLC, mpv or another player as a network stream."}
      </p>
    </div>
  );
}
