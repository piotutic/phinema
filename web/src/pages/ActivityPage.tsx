import { memo, useEffect, useMemo, useState } from "react";
import { api, errorText, type Item, type Pending, type Title, type Transfer, type TransferState } from "../api";
import { Art } from "../components/Art";
import { Icon } from "../components/Icons";
import { ErrorState } from "../components/States";
import { episodeCode } from "../derive";
import { formatRate, formatSize, peersText, percent, plural, timeAgo } from "../format";
import { dropTorrent, refreshLibrary, useLibrary } from "../library";
import { href } from "../router";
import { useStatus } from "../status";
import { toast } from "../toast";
import { openAdd } from "../ui";

/** What the server is doing: torrents fetching details, files loading, the cache. */
export function ActivityPage() {
  const { library, error } = useLibrary();
  const status = useStatus();
  const titles = useMemo(() => new Map((library?.titles ?? []).map((t) => [t.id, t])), [library]);
  const transfers = useTransfers();

  if (!library) return error ? <ErrorState message={error} /> : <div className="page" aria-busy="true" />;

  const loading = library.items
    .filter((i) => i.cached < i.size)
    .sort((a, b) => b.peers - a.peers || b.cached / b.size - a.cached / a.size);
  const cached = library.items.filter((i) => i.size > 0 && i.cached >= i.size).sort((a, b) => b.addedAt - a.addedAt);
  const pending = [...library.pending].sort((a, b) => b.addedAt - a.addedAt);
  const idle = pending.length === 0 && loading.length === 0;

  return (
    <div className="page page-narrow">
      <header className="page-head">
        <h1>Activity</h1>
        <button type="button" className="btn small" onClick={openAdd}>
          <Icon name="plus" />
          Add
        </button>
      </header>

      {status && (
        <div className="summary">
          <div className="summary-cache">
            <div className="summary-label">
              <span>Cache</span>
              <span>
                {formatSize(status.cacheUsed)} of {formatSize(status.cacheLimit)}
              </span>
            </div>
            <Meter value={percent(status.cacheUsed, status.cacheLimit)} label="Cache used" over={status.cacheUsed > status.cacheLimit} />
          </div>
          {status.metadataEnabled && status.metadataPending > 0 && (
            <p className="summary-note">
              <span className="spinner" aria-hidden="true" />
              {plural(status.metadataPending, "title")} waiting for details
            </p>
          )}
        </div>
      )}

      {idle && <p className="empty-note">Nothing is downloading. Everything you have is listed below.</p>}

      {pending.length > 0 && (
        <section className="activity-section" aria-labelledby="act-pending">
          <h2 id="act-pending" className="section-title">
            Fetching details
          </h2>
          <ul className="activity-list" role="list">
            {pending.map((p) => (
              <PendingRow key={p.infoHash} pending={p} />
            ))}
          </ul>
        </section>
      )}

      {loading.length > 0 && (
        <section className="activity-section" aria-labelledby="act-loading">
          <h2 id="act-loading" className="section-title">
            Loading
          </h2>
          <ul className="activity-list" role="list">
            {loading.map((i) => (
              <ItemRow key={i.id} item={i} title={i.titleId == null ? undefined : titles.get(i.titleId)} transfer={transfers.get(i.id)} />
            ))}
          </ul>
        </section>
      )}

      {cached.length > 0 && (
        <section className="activity-section" aria-labelledby="act-cached">
          <h2 id="act-cached" className="section-title">
            On disk
          </h2>
          <ul className="activity-list" role="list">
            {cached.map((i) => (
              <ItemRow key={i.id} item={i} title={i.titleId == null ? undefined : titles.get(i.titleId)} transfer={transfers.get(i.id)} />
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}

function Meter({ value, label, over }: { value: number; label: string; over?: boolean }) {
  return (
    <div
      className={over ? "meter over" : "meter"}
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={value}
    >
      <span style={{ width: `${value}%` }} />
    </div>
  );
}

function PendingRow({ pending }: { pending: Pending }) {
  const [busy, setBusy] = useState(false);
  const name = pending.name || `Torrent ${pending.infoHash.slice(0, 8)}`;
  const cancel = async () => {
    setBusy(true);
    try {
      await api.removeTorrent(pending.infoHash);
      dropTorrent(pending.infoHash);
      void refreshLibrary();
    } catch (err) {
      toast(errorText(err), "error");
      setBusy(false);
    }
  };
  return (
    <li className="activity-row">
      <span className="activity-thumb pending-thumb" aria-hidden="true">
        <span className="spinner" />
      </span>
      <div className="activity-text">
        <b>{name}</b>
        <span className="activity-meta">
          Fetching metadata · {peersText(pending.peers)} · added {timeAgo(pending.addedAt)}
        </span>
      </div>
      <button type="button" className="btn small" onClick={cancel} disabled={busy} aria-label={`Cancel ${name}`}>
        Cancel
      </button>
    </li>
  );
}

const ACTIVITY_MS = 2000;

/** GET /api/activity every two seconds while the page is open, by item id. */
function useTransfers(): Map<number, Transfer> {
  const [byItem, setByItem] = useState(() => new Map<number, Transfer>());
  useEffect(() => {
    let timer = 0;
    let stopped = false;
    const tick = async () => {
      if (!document.hidden) {
        try {
          const { torrents } = await api.activity();
          if (!stopped) setByItem(new Map(torrents.flatMap((t) => t.itemIds.map((id) => [id, t] as const))));
        } catch {
          // The library poll already says when the server cannot be reached.
        }
      }
      if (!stopped) timer = window.setTimeout(() => void tick(), ACTIVITY_MS);
    };
    void tick();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, []);
  return byItem;
}

const stateLabels: Record<TransferState, string> = {
  metadata: "Fetching details",
  downloading: "Downloading",
  seeding: "Sharing",
  idle: "Idle",
};

/** One file, with its torrent's live state when the torrent is loaded. */
const ItemRow = memo(function ItemRow({ item, title, transfer }: { item: Item; title: Title | undefined; transfer: Transfer | undefined }) {
  const pct = percent(item.cached, item.size);
  const done = item.cached >= item.size;
  const name = title?.title ?? item.title;
  const code = episodeCode(item);
  return (
    <li>
      <a
        className="activity-row"
        href={item.titleId == null ? href.play(item.id) : href.title(item.titleId)}
        data-nav-id={`activity:${item.id}`}
      >
        <span className="activity-thumb">
          <Art
            sources={[
              { url: item.thumbUrl, kind: "poster" },
              { url: title?.backdropUrl, kind: "poster" },
            ]}
            name={name}
            label={false}
          />
        </span>
        <div className="activity-text">
          <b>
            {name}
            {code && <span className="muted"> · {code}</span>}
          </b>
          {!done && <Meter value={pct} label={`${name} loaded`} />}
          <span className="activity-meta">
            {done ? formatSize(item.size) : `${pct}% · ${formatSize(item.cached)} of ${formatSize(item.size)}`}
            {item.pinned && " · Kept"}
          </span>
        </div>
        <span className="activity-stats">
          {transfer && (
            <span className={transfer.state === "idle" ? "muted" : undefined}>
              {transfer.streaming ? "Streaming" : stateLabels[transfer.state]}
            </span>
          )}
          {transfer && transfer.downloadRate > 0 && <span aria-label={`Download ${formatRate(transfer.downloadRate)}`}>↓ {formatRate(transfer.downloadRate)}</span>}
          {transfer && transfer.uploadRate > 0 && <span aria-label={`Upload ${formatRate(transfer.uploadRate)}`}>↑ {formatRate(transfer.uploadRate)}</span>}
          {(transfer?.peers ?? item.peers) > 0 && (
            <span>
              <i className="dot" aria-hidden="true" />
              {peersText(transfer?.peers ?? item.peers)}
            </span>
          )}
        </span>
      </a>
    </li>
  );
});
