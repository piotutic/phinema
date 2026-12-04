import { Icon } from "./Icons";
import { useToasts } from "./toast";

export function Toasts() {
  const toasts = useToasts();
  return (
    <div className="toasts" role="status" aria-live="polite">
      {toasts.map((t) => (
        <p key={t.id} className={t.kind === "error" ? "toast toast-error" : "toast"}>
          <Icon name={t.kind === "error" ? "alert" : "check"} />
          {t.text}
        </p>
      ))}
    </div>
  );
}
