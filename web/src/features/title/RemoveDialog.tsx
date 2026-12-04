import { useState } from "react";
import { api, type Item, type Title } from "../../shared/api/library";
import { ConfirmDialog } from "../../shared/ui/Dialog";
import { fileName, formatSize, plural } from "../../shared/lib/format";
import { dropItem, refreshLibrary } from "../../shared/api/useLibrary";
import { href, navigate } from "../../shared/nav/router";
import { toast } from "../../shared/ui/toast";

type Props = {
  title: Title;
  items: Item[];
  /** The file Play would use; offered on its own when there are several. */
  current: Item | undefined;
  onClose: () => void;
  returnTo: () => HTMLElement | null;
};

/** Removes one file or the whole title, with its cached data and progress. */
export function RemoveDialog({ title, items, current, onClose, returnTo }: Props) {
  const several = items.length > 1 && current !== undefined;
  const [scope, setScope] = useState<"all" | "one">("all");
  const targets = scope === "one" && current ? [current] : items;
  const size = targets.reduce((n, i) => n + i.cached, 0);

  const remove = async () => {
    if (scope === "one" && current) {
      await api.removeItem(current.id);
    } else {
      await api.removeTitle(title.id);
    }
    for (const it of targets) dropItem(it.id);
    void refreshLibrary();
    onClose();
    toast(scope === "one" && current ? `Removed ${fileName(current.path)}` : `Removed ${title.title}`);
    if (targets.length === items.length) navigate(href.home, { replace: true });
  };

  return (
    <ConfirmDialog
      title={`Remove ${title.title}?`}
      confirmLabel="Remove"
      danger
      onConfirm={remove}
      onClose={onClose}
      returnTo={returnTo}
    >
      {several && current && (
        <div className="choices" role="radiogroup" aria-label="What to remove" data-nav-group="column">
          <button type="button" role="radio" aria-checked={scope === "all"} className="choice" onClick={() => setScope("all")}>
            <b>Whole {title.kind === "show" ? "show" : "title"}</b>
            <span>
              {plural(items.length, "file")} · {formatSize(items.reduce((n, i) => n + i.size, 0))}
            </span>
          </button>
          <button type="button" role="radio" aria-checked={scope === "one"} className="choice" onClick={() => setScope("one")}>
            <b>Only this file</b>
            <span>{fileName(current.path)}</span>
          </button>
        </div>
      )}
      <p className="dialog-note">
        {formatSize(size)} of cached data is deleted and watch progress is lost. The torrent can be added again later.
      </p>
    </ConfirmDialog>
  );
}
