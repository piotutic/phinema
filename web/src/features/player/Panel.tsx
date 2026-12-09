import { useEffect, useId, useRef, type ReactNode } from "react";
import { Icon } from "../../shared/ui/Icons";
import { focusables, focusElement, isNavigable } from "../../shared/nav/focus";

type Props = {
  /** Names the toggle button (data-panel-toggle) that opened it. */
  name: string;
  title: string;
  onClose: () => void;
  children: ReactNode;
  /** "menu" sits above the control row; "side" is the episodes list; "center" the shortcut sheet. */
  placement?: "menu" | "side" | "center";
  /** Where focus goes when the opener is gone or never had focus. */
  fallbackFocus: () => HTMLElement | null;
};

/**
 * The pointer whose press closed a panel, until it is lifted. That press was
 * spent on closing the panel, so what lies under it must not act on it too.
 */
let dismissing: number | null = null;
const lifted = (e: PointerEvent) => {
  // After the handlers of this very event, which are the ones that ask.
  if (e.pointerId === dismissing) window.setTimeout(() => (dismissing = null), 0);
};
window.addEventListener("pointerup", lifted, true);
window.addEventListener("pointercancel", lifted, true);

/** Whether this pointer's press closed a panel: the click that follows is not for the video. */
export function closedPanel(pointerId: number): boolean {
  return dismissing === pointerId;
}

/**
 * A player menu or panel on a non-modal <dialog>: spatial navigation keeps
 * the arrows inside it while it is open, the remote's Back and Escape close
 * it (they send it "cancel"), and so does a click outside.
 */
export function Panel({ name, title, onClose, children, placement = "menu", fallbackFocus }: Props) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const close = useRef(onClose);
  close.current = onClose;
  const fallback = useRef(fallbackFocus);
  fallback.current = fallbackFocus;

  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    const opener = document.activeElement;
    const start =
      [...dialog.querySelectorAll<HTMLElement>("[aria-checked='true'], [aria-current='true'], [data-autofocus]")].find(isNavigable) ??
      focusables(dialog.querySelector(".panel-body") ?? dialog)[0];
    if (start) focusElement(start);

    const onCancel = (e: Event) => {
      e.preventDefault();
      close.current();
    };
    const onPointer = (e: PointerEvent) => {
      const t = e.target;
      if (!(t instanceof Element) || dialog.contains(t) || t.closest(`[data-panel-toggle="${name}"]`)) return;
      dismissing = e.pointerId;
      close.current();
    };
    dialog.addEventListener("cancel", onCancel);
    document.addEventListener("pointerdown", onPointer, true);
    return () => {
      dialog.removeEventListener("cancel", onCancel);
      document.removeEventListener("pointerdown", onPointer, true);
      // Back to the button that opened it, when it had focus.
      if (!dialog.contains(document.activeElement) && document.activeElement !== document.body) return;
      const back = opener instanceof HTMLElement && opener.isConnected && isNavigable(opener) ? opener : fallback.current();
      if (back) focusElement(back);
    };
  }, [name]);

  return (
    <dialog ref={ref} open className={`player-panel panel-${placement}`} aria-labelledby={titleId}>
      <header className="panel-head">
        <h2 id={titleId}>{title}</h2>
        <button type="button" className="icon-btn small" aria-label="Close" onClick={onClose}>
          <Icon name="close" />
        </button>
      </header>
      <div className="panel-body">{children}</div>
    </dialog>
  );
}

type OptionProps = {
  checked: boolean;
  onSelect: () => void;
  label: ReactNode;
  detail?: ReactNode;
  disabled?: boolean;
  /** Says why a disabled option cannot be picked. */
  note?: string;
};

/** One choice in a menu: a radio item with a check mark. */
export function Option({ checked, onSelect, label, detail, disabled, note }: OptionProps) {
  return (
    <button
      type="button"
      role="radio"
      aria-checked={checked}
      aria-disabled={disabled || undefined}
      className="panel-option"
      onClick={() => !disabled && onSelect()}
    >
      <span className="panel-check" aria-hidden="true">
        {checked && <Icon name="check" />}
      </span>
      <span className="panel-option-text">
        <b>{label}</b>
        {(detail || note) && <small>{note ?? detail}</small>}
      </span>
    </button>
  );
}
