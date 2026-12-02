import { useCallback, useMemo, useState } from "react";
import { api, errorText, type Item, type Pending } from "../api";
import { AddTorrent } from "../components/AddTorrent";
import { ItemCard } from "../components/ItemCard";
import { CloseIcon } from "../components/Icons";
import { isInProgress, peersText } from "../format";
import { dropTorrent, refreshLibrary, useLibrary } from "../library";

export function LibraryPage() {
  const { library, error: pollError } = useLibrary();
  const [actionError, setActionError] = useState<string | null>(null);
  const onError = useCallback((message: string) => setActionError(message), []);

  const items = library?.items;
  const continueWatching = useMemo(
    () =>
      (items ?? [])
        .filter(isInProgress)
        .sort((a, b) => (b.progress?.updatedAt ?? 0) - (a.progress?.updatedAt ?? 0)),
    [items],
  );
  const all = useMemo(() => [...(items ?? [])].sort((a, b) => b.addedAt - a.addedAt), [items]);

  const errorBanner = (
    <div className="banner-slot" aria-live="polite">
      {(actionError ?? pollError) && (
        <div className="banner error" role="alert">
          <span>{actionError ?? pollError}</span>
          {actionError && (
            <button
              type="button"
              className="icon-button small"
              aria-label="Dismiss"
              onClick={() => setActionError(null)}
            >
              <CloseIcon size={16} />
            </button>
          )}
        </div>
      )}
    </div>
  );

  if (!library) {
    return (
      <div className="page">
        {errorBanner}
        {!pollError && <p className="muted loading">Loading library…</p>}
      </div>
    );
  }

  if (library.items.length === 0 && library.pending.length === 0) {
    return (
      <div className="page">
        {errorBanner}
        <div className="empty">
          <h1 className="empty-title">Your library is empty.</h1>
          <p className="muted">Add a magnet link or a .torrent file to start watching.</p>
          <AddTorrent autoFocus />
        </div>
      </div>
    );
  }

  return (
    <div className="page">
      <h1 className="visually-hidden">Library</h1>
      {errorBanner}

      {continueWatching.length > 0 && (
        <section className="shelf" aria-labelledby="continue-heading">
          <h2 id="continue-heading" className="section-title">
            Continue watching
          </h2>
          <ul className="row" role="list">
            {continueWatching.map((item) => (
              <li key={item.id}>
                <ItemCard item={item} variant="resume" onError={onError} />
              </li>
            ))}
          </ul>
        </section>
      )}

      <section className="shelf" aria-labelledby="library-heading">
        <h2 id="library-heading" className="section-title">
          Library <span className="count">{all.length}</span>
        </h2>
        {library.pending.length > 0 && (
          <PendingStrip pending={library.pending} onError={onError} />
        )}
        {all.length > 0 ? (
          <Grid items={all} onError={onError} />
        ) : (
          <p className="muted">Files appear here as soon as their metadata arrives.</p>
        )}
      </section>
    </div>
  );
}

function Grid({ items, onError }: { items: Item[]; onError: (m: string) => void }) {
  return (
    <ul className="grid" role="list">
      {items.map((item) => (
        <li key={item.id}>
          <ItemCard item={item} onError={onError} />
        </li>
      ))}
    </ul>
  );
}

function PendingStrip({ pending, onError }: { pending: Pending[]; onError: (m: string) => void }) {
  const sorted = [...pending].sort((a, b) => b.addedAt - a.addedAt);
  return (
    <ul className="pending" role="list" aria-label="Waiting for metadata">
      {sorted.map((p) => (
        <PendingRow key={p.infoHash} pending={p} onError={onError} />
      ))}
    </ul>
  );
}

function PendingRow({ pending, onError }: { pending: Pending; onError: (m: string) => void }) {
  const [busy, setBusy] = useState(false);
  const name = pending.name || `Torrent ${pending.infoHash.slice(0, 8)}`;

  const cancel = async () => {
    setBusy(true);
    try {
      await api.removeTorrent(pending.infoHash);
      dropTorrent(pending.infoHash);
      void refreshLibrary();
    } catch (err) {
      onError(errorText(err));
      setBusy(false);
    }
  };

  return (
    <li className="pending-row">
      <span className="spinner" aria-hidden="true" />
      <span className="pending-name" title={name}>
        {name}
      </span>
      <span className="pending-status">Fetching metadata… {peersText(pending.peers)}</span>
      <button
        type="button"
        className="button small"
        onClick={cancel}
        disabled={busy}
        aria-label={`Cancel ${name}`}
      >
        Cancel
      </button>
    </li>
  );
}
