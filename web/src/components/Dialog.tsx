import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { focusables, focusElement, focusStart, isNavigable } from "../shared/nav/focus";
import { Icon, type IconName } from "./Icons";

type ModalProps = {
  title: string;
  children: ReactNode;
  onClose: () => void;
  /** Footer buttons. */
  actions?: ReactNode;
  wide?: boolean;
  /** Where focus goes on close if the opener is gone (a menu item, say). */
  returnTo?: () => HTMLElement | null;
};

let openModals = 0;

/**
 * Makes the app behind the dialogs inert until the last one closes. Dialogs
 * render outside #root, so they stay usable; the attribute also hides the
 * page from assistive technology that ignores the modal state.
 */
function holdInert(): () => void {
  if (openModals++ === 0) document.getElementById("root")?.setAttribute("inert", "");
  return () => {
    if (--openModals === 0) document.getElementById("root")?.removeAttribute("inert");
  };
}

/**
 * A modal on <dialog>, outside the app root, which is inert while it is
 * open; spatial navigation keeps arrows inside; Escape and the remote's Back
 * close it.
 */
export function Modal({ title, children, onClose, actions, wide, returnTo }: ModalProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const returnRef = useRef(returnTo);
  returnRef.current = returnTo;

  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    const opener = document.activeElement;
    const release = holdInert();
    dialog.showModal();
    const body = dialog.querySelector(".modal-body") ?? dialog;
    const start =
      [...dialog.querySelectorAll<HTMLElement>("[data-autofocus]")].find(isNavigable) ??
      focusables(body)[0] ??
      focusables(dialog)[0];
    if (start) focusElement(start);
    const onCancel = (e: Event) => {
      e.preventDefault();
      closeRef.current();
    };
    dialog.addEventListener("cancel", onCancel);
    return () => {
      dialog.removeEventListener("cancel", onCancel);
      dialog.close();
      release();
      const back = opener instanceof HTMLElement && opener.isConnected ? opener : returnRef.current?.();
      if (back && isNavigable(back)) focusElement(back);
      else focusStart();
    };
  }, []);

  return createPortal(
    <dialog
      ref={ref}
      className={wide ? "modal modal-wide" : "modal"}
      aria-labelledby={titleId}
      onClick={(e) => {
        // A click on the backdrop (the dialog box itself, outside its panel).
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="modal-panel">
        <header className="modal-head">
          <h2 id={titleId}>{title}</h2>
          <button type="button" className="icon-btn" aria-label="Close" onClick={onClose}>
            <Icon name="close" />
          </button>
        </header>
        <div className="modal-body">{children}</div>
        {actions && <footer className="modal-actions">{actions}</footer>}
      </div>
    </dialog>,
    document.body,
  );
}

type ConfirmProps = {
  title: string;
  children: ReactNode;
  confirmLabel: string;
  danger?: boolean;
  onConfirm: () => Promise<void>;
  onClose: () => void;
  returnTo?: () => HTMLElement | null;
};

/** A question with Cancel and one action; shows the action's error inline. */
export function ConfirmDialog({ title, children, confirmLabel, danger, onConfirm, onClose, returnTo }: ConfirmProps) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const run = async () => {
    setBusy(true);
    setError(null);
    try {
      await onConfirm();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  };
  return (
    <Modal
      title={title}
      onClose={onClose}
      returnTo={returnTo}
      actions={
        <>
          <button type="button" className="btn" onClick={onClose} data-autofocus>
            Cancel
          </button>
          <button type="button" className={danger ? "btn danger" : "btn primary"} disabled={busy} onClick={run}>
            {busy ? "Working…" : confirmLabel}
          </button>
        </>
      }
    >
      {children}
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
    </Modal>
  );
}

export type MenuItem = { label: string; icon: IconName; onSelect: () => void; danger?: boolean };

/** A short list of actions, as a sheet that works with a remote. */
export function MenuDialog({ title, items, onClose }: { title: string; items: MenuItem[]; onClose: () => void }) {
  return (
    <Modal title={title} onClose={onClose}>
      <ul className="menu" role="list" data-nav-group="column">
        {items.map((it) => (
          <li key={it.label}>
            <button type="button" className={it.danger ? "menu-item danger" : "menu-item"} onClick={it.onSelect}>
              <Icon name={it.icon} />
              <span>{it.label}</span>
            </button>
          </li>
        ))}
      </ul>
    </Modal>
  );
}
