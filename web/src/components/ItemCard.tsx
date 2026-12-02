import { memo, useState } from "react";
import { api, errorText, type Item } from "../api";
import { formatRemaining, formatSize, fraction, isWatched, subtitle } from "../format";
import { dropItem, refreshLibrary, replaceItem } from "../library";
import { href } from "../router";
import { CardMenu } from "./CardMenu";
import { Dialog } from "./Dialog";
import { CheckIcon, PinIcon, PlayIcon } from "./Icons";
import { Thumbnail } from "./Thumbnail";

type Props = {
  item: Item;
  /** "resume" cards show time left instead of the year line. */
  variant?: "grid" | "resume";
  onError: (message: string) => void;
};

type Modal = "rename" | "remove" | null;

// Every poll returns fresh objects; compare by value so unchanged cards skip rendering.
function sameItem(a: Item, b: Item): boolean {
  for (const key of Object.keys(a) as (keyof Item)[]) {
    if (key === "progress") continue;
    if (a[key] !== b[key]) return false;
  }
  const p = a.progress;
  const q = b.progress;
  if (p === null || q === null) return p === q;
  return p.position === q.position && p.duration === q.duration && p.updatedAt === q.updatedAt;
}

function sameProps(a: Props, b: Props): boolean {
  return a.variant === b.variant && a.onError === b.onError && sameItem(a.item, b.item);
}

export const ItemCard = memo(function ItemCard({ item, variant = "grid", onError }: Props) {
  const [modal, setModal] = useState<Modal>(null);
  const watched = isWatched(item);
  const done = fraction(item.progress);
  const sub = subtitle(item);

  const toggleKeep = async () => {
    try {
      replaceItem(await api.updateItem(item.id, { pinned: !item.pinned }));
    } catch (err) {
      onError(errorText(err));
    }
  };

  const meta =
    variant === "resume" && item.progress ? [sub, formatRemaining(item.progress)] : [sub];

  return (
    <article className={`card card-${variant}`}>
      <a className="card-link" href={href.play(item.id)}>
        <div className="card-frame">
          <Thumbnail item={item} />
          <span className="card-play" aria-hidden="true">
            <PlayIcon size={22} />
          </span>
          {watched && (
            <span className="badge badge-watched" title="Watched">
              <CheckIcon size={14} />
              <span className="visually-hidden">Watched</span>
            </span>
          )}
          {done > 0 && !watched && (
            <span className="card-progress" aria-hidden="true">
              <span style={{ width: `${done * 100}%` }} />
            </span>
          )}
        </div>
        <div className="card-body">
          <h3 className="card-title">{item.title}</h3>
          <p className="card-meta">
            {meta.filter(Boolean).join(" · ")}
            {item.pinned && (
              <span className="kept" title="Kept: never removed from the cache">
                <PinIcon size={12} /> Kept
              </span>
            )}
          </p>
        </div>
      </a>

      <CardMenu
        label={`Actions for ${item.title}`}
        actions={[
          { label: item.pinned ? "Stop keeping" : "Keep", onSelect: toggleKeep },
          { label: "Rename", onSelect: () => setModal("rename") },
          { label: "Remove", danger: true, onSelect: () => setModal("remove") },
        ]}
      />

      {modal === "rename" && <RenameDialog item={item} onClose={() => setModal(null)} />}
      {modal === "remove" && <RemoveDialog item={item} onClose={() => setModal(null)} />}
    </article>
  );
}, sameProps);

function RenameDialog({ item, onClose }: { item: Item; onClose: () => void }) {
  const [title, setTitle] = useState(item.title);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const save = async () => {
    const next = title.trim();
    if (!next) {
      setError("The title cannot be empty.");
      return;
    }
    if (next === item.title) {
      onClose();
      return;
    }
    setBusy(true);
    try {
      replaceItem(await api.updateItem(item.id, { title: next }));
      onClose();
    } catch (err) {
      setError(errorText(err));
      setBusy(false);
    }
  };

  return (
    <Dialog
      title="Rename"
      confirmLabel="Save"
      busy={busy}
      error={error}
      onConfirm={save}
      onClose={onClose}
    >
      <label className="field">
        <span>Title</span>
        <input
          type="text"
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          autoFocus
          onFocus={(e) => e.target.select()}
          spellCheck={false}
        />
      </label>
      <p className="hint">File: {item.path}</p>
    </Dialog>
  );
}

function RemoveDialog({ item, onClose }: { item: Item; onClose: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const remove = async () => {
    setBusy(true);
    try {
      await api.removeItem(item.id);
      onClose();
      dropItem(item.id);
      void refreshLibrary();
      // The card (and its menu button) is gone; keep focus in the page.
      requestAnimationFrame(() => document.getElementById("main")?.focus());
    } catch (err) {
      setError(errorText(err));
      setBusy(false);
    }
  };

  return (
    <Dialog
      title={`Remove “${item.title}”?`}
      confirmLabel="Remove"
      danger
      busy={busy}
      error={error}
      onConfirm={remove}
      onClose={onClose}
    >
      <p>
        It leaves your library, and its cached data ({formatSize(item.cached)} on disk) is deleted
        too. Your watch progress is lost.
      </p>
    </Dialog>
  );
}
