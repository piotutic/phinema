import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type FocusEvent } from "react";
import { api, errorText, type Pending, type Transfer } from "../api";
import { Icon } from "../components/Icons";
import { ErrorState } from "../components/States";
import { formatSize, peersText, percent, plural, timeAgo } from "../format";
import { dropTorrent, refreshLibrary, useLibrary } from "../library";
import { focusElement } from "../nav/focus";
import { useStatus } from "../status";
import { toast } from "../toast";
import { openAdd } from "../ui";
import { Meter, TorrentRow } from "./activity/TorrentRow";
import { holdActive, torrentSections, type Section } from "./activity/torrents";

const sectionList: [Exclude<Section, "empty">, string][] = [
  ["active", "Active"],
  ["partial", "Partly on disk"],
  ["done", "On disk"],
];

// The open torrents outlive the page, so Back from a file finds its torrent
// still open and focus can return to the file's row.
let openTorrents: ReadonlySet<string> = new Set();

/** What the server is doing: torrents fetching details, transferring, the cache. */
export function ActivityPage() {
  const { library, error } = useLibrary();
  const status = useStatus();
  const titles = useMemo(() => new Map((library?.titles ?? []).map((t) => [t.id, t])), [library]);
  const activity = useActivity();
  // Not sorted before the first reply: loaded torrents would start out of Active.
  const sections = useMemo(
    () => (activity ? torrentSections(library?.items ?? [], titles, activity.transfers, activity.active) : null),
    [library, titles, activity],
  );
  const follow = useFollowFocus();
  const [open, setOpen] = useState(openTorrents);
  const toggle = useCallback((infoHash: string) => {
    const next = new Set(openTorrents);
    if (!next.delete(infoHash)) next.add(infoHash);
    openTorrents = next;
    setOpen(next);
  }, []);
  // Forget torrents that were removed.
  useEffect(() => {
    if (!library) return;
    const hashes = new Set(library.items.map((i) => i.infoHash));
    if ([...openTorrents].every((h) => hashes.has(h))) return;
    openTorrents = new Set([...openTorrents].filter((h) => hashes.has(h)));
    setOpen(openTorrents);
  }, [library]);

  if (!library) return error ? <ErrorState message={error} /> : <div className="page" aria-busy="true" />;

  const pending = [...library.pending].sort((a, b) => b.addedAt - a.addedAt);
  const idle = sections !== null && pending.length === 0 && sections.active.length === 0;
  const empty = sections?.empty.length ?? 0;

  return (
    <div className="page page-narrow" {...follow}>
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

      {sections === null && <div className="activity-section" aria-busy="true" />}

      {sectionList.map(([key, heading]) =>
        sections && sections[key].length > 0 ? (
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

type Activity = { transfers: Map<string, Transfer>; active: ReadonlySet<string> };

// When each torrent was last seen active, across visits to the page.
const lastActive = new Map<string, number>();
// The last reply, so a return to the page (Back from a file) can list the
// torrents at once; the first poll replaces it straight away.
let lastActivity: Activity | null = null;

/**
 * GET /api/activity every two seconds while the page is open and visible:
 * loaded torrents by info hash, and which of them count as active. Null
 * until the first reply (or failure).
 */
function useActivity(): Activity | null {
  const [activity, setActivity] = useState(lastActivity);
  useEffect(() => {
    let timer = 0;
    let stopped = false;
    const tick = async () => {
      if (!document.hidden) {
        try {
          const { torrents } = await api.activity();
          const active = holdActive(torrents, lastActive, Date.now());
          lastActivity = { transfers: new Map(torrents.map((t) => [t.infoHash, t])), active };
        } catch {
          // The library poll already says when the server cannot be reached;
          // list the torrents without live state rather than not at all.
          lastActivity ??= { transfers: new Map(), active: new Set() };
        }
        if (!stopped) setActivity(lastActivity);
      }
      if (!stopped) timer = window.setTimeout(() => void tick(), ACTIVITY_MS);
    };
    void tick();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, []);
  return activity;
}

/**
 * Keeps focus on a row when it moves to another section: React then mounts
 * it anew, and the old element takes focus with it to <body>.
 */
function useFollowFocus() {
  const ref = useRef<HTMLDivElement>(null);
  const focused = useRef<string | null>(null);
  useLayoutEffect(() => {
    const id = focused.current;
    if (!id || (document.activeElement && document.activeElement !== document.body)) return;
    const el = ref.current?.querySelector<HTMLElement>(`[data-nav-id="${CSS.escape(id)}"]`);
    if (el) focusElement(el);
  });
  const onFocus = (e: FocusEvent) => {
    focused.current = e.target instanceof HTMLElement ? (e.target.closest<HTMLElement>("[data-nav-id]")?.dataset.navId ?? null) : null;
  };
  const onBlur = (e: FocusEvent) => {
    // Focus moved elsewhere on purpose; a removed element has no successor.
    if (e.relatedTarget && !ref.current?.contains(e.relatedTarget as Node)) focused.current = null;
  };
  // A click on the page's background leaves focus on <body> on purpose.
  const onPointerDown = () => {
    focused.current = null;
  };
  return { ref, onFocus, onBlur, onPointerDown };
}
