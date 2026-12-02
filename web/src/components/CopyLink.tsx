import { useState } from "react";
import { CopyIcon } from "./Icons";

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

export function CopyLink({ url }: { url: string }) {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");
  const [field, setField] = useState<HTMLInputElement | null>(null);

  const copy = async () => {
    setState((await copyText(url, field)) ? "copied" : "failed");
  };

  return (
    <div className="copy-link">
      <div className="copy-link-row">
        <label className="visually-hidden" htmlFor="stream-url">
          Stream link
        </label>
        <input
          id="stream-url"
          ref={setField}
          type="text"
          readOnly
          value={url}
          onFocus={(e) => e.target.select()}
        />
        <button type="button" className="button primary" onClick={copy}>
          <CopyIcon size={16} />
          <span>{state === "copied" ? "Copied" : "Copy stream link"}</span>
        </button>
      </div>
      <p className="hint" aria-live="polite">
        {state === "failed"
          ? "Could not copy automatically. The link is selected; copy it with your keyboard."
          : "Open it in VLC, mpv or a similar player (“Open network stream”)."}
      </p>
    </div>
  );
}
