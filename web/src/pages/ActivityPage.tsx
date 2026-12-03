import { useCallback, useEffect, useMemo, useState } from "react";
import { api, errorText, type Pending, type Transfer } from "../api";
import { Icon } from "../components/Icons";
import { ErrorState } from "../components/States";
import { formatSize, peersText, percent, plural, timeAgo } from "../format";
import { dropTorrent, refreshLibrary, useLibrary } from "../library";
import { useStatus } from "../status";
import { toast } from "../toast";
import { openAdd } from "../ui";
import { Meter, TorrentRow } from "./activity/TorrentRow";
import { torrentSections, type Section } from "./activity/torrents";

const sectionList: [Exclude<Section, "empty">, string][] = [
  ["active", "Active"],
  ["partial", "Partly on disk"],
  ["done", "On disk"],
];

/** What the server is doing: torrents fetching details, transferring, the cache. */
export function ActivityPage() {
  const { library, error } = useLibrary();
  const status = useStatus();
  const titles = useMemo(() => new Map((library?.titles ?? []).map((t) => [t.id, t])), [library]);
  const transfers = useTransfers();
  const sections = useMemo(() => torrentSections(library?.items ?? [], titles, transfers), [library, titles, transfers]);
  const [open, setOpen] = useState<ReadonlySet<string>>(() => new Set());
  const toggle = useCallback((infoHash: string) => {
    setOpen((prev) => {
      const next = new Set(prev);
      if (!next.delete(infoHash)) next.add(infoHash);
      return next;
    });
  }, []);

  if (!library) return error ? <ErrorState message={error} /> : <div className="page" aria-busy="true" />;

  const pending = [...library.pending].sort((a, b) => b.addedAt - a.addedAt);
  const idle = pending.length === 0 && sections.active.length === 0;
  const empty = sections.empty.length;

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

      {idle && <p className="empty-note">Nothing is downloading or sharing right now.</p>}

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

      {sectionList.map(([key, heading]) =>
        sections[key].length > 0 ? (
          <section key={key} className="activity-section" aria-labelledby={`act-${key}`}>
            <h2 id={`act-${key}`} className="section-title">
              {heading} <span className="section-count">{sections[key].length}</span>
            </h2>
            <ul className="activity-list" role="list">
              {sections[key].map((t) => (
                <TorrentRow key={t.infoHash} torrent={t} open={open.has(t.infoHash)} onToggle={toggle} />
              ))}
            </ul>
          </section>
        ) : null,
      )}

      {empty > 0 && <p className="activity-note">{plural(empty, "torrent")} with nothing downloaded yet</p>}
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

/** GET /api/activity every two seconds while the page is open and visible, by info hash. */
function useTransfers(): Map<string, Transfer> {
  const [byHash, setByHash] = useState(() => new Map<string, Transfer>());
  useEffect(() => {
    let timer = 0;
    let stopped = false;
    const tick = async () => {
      if (!document.hidden) {
        try {
          const { torrents } = await api.activity();
          if (!stopped) setByHash(new Map(torrents.map((t) => [t.infoHash, t])));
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
  return byHash;
}
