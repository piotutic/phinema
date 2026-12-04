import { memo, useState, type CSSProperties } from "react";
import type { TransferState } from "../../shared/api/activity";
import type { Item } from "../../shared/api/library";
import { Icon } from "../../shared/ui/Icons";
import { episodeCode } from "../../shared/lib/titles";
import { fileName, formatRate, formatSize, peersText, percent, plural } from "../../shared/lib/format";
import { titleHue } from "../../shared/ui/Art";
import { href } from "../../shared/nav/router";
import { isActive, type Torrent } from "./torrents";

/** A span, so it can sit inside a button. */
export function Meter({ value, label, over }: { value: number; label: string; over?: boolean }) {
  return (
    <span
      className={over ? "meter over" : "meter"}
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={value}
    >
      <span style={{ width: `${value}%` }} />
    </span>
  );
}

const stateLabels: Record<TransferState, string> = {
  metadata: "Fetching details",
  downloading: "Downloading",
  seeding: "Sharing",
  idle: "Idle",
};

function bytesText(cached: number, size: number): string {
  return cached >= size ? formatSize(size) : `${percent(cached, size)}% · ${formatSize(cached)} of ${formatSize(size)}`;
}

/**
 * The art of components/Art (same classes, no label) built of spans, since
 * it sits inside a button, where only phrasing content belongs.
 */
function Thumb({ urls, name }: { urls: (string | null | undefined)[]; name: string }) {
  const [failed, setFailed] = useState<string[]>([]);
  const url = urls.find((u): u is string => Boolean(u) && !failed.includes(u ?? ""));
  const style = { "--h": titleHue(name) } as CSSProperties;
  if (!url) return <span className="art art-generated" style={style} aria-hidden="true" />;
  return (
    <span className="art" style={style}>
      <img key={url} src={url} alt="" loading="lazy" decoding="async" onError={() => setFailed((f) => [...f, url])} />
    </span>
  );
}

type RowProps = { torrent: Torrent; open: boolean; onToggle: (infoHash: string) => void };

/** Everything a row shows, so a poll that changed nothing on it skips it. */
function sameRow(a: RowProps, b: RowProps): boolean {
  if (a.open !== b.open || a.onToggle !== b.onToggle) return false;
  const [x, y] = [a.torrent, b.torrent];
  if (x === y) return true;
  const [s, t] = [x.transfer, y.transfer];
  return (
    x.name === y.name &&
    x.size === y.size &&
    x.cached === y.cached &&
    x.peers === y.peers &&
    x.pinned === y.pinned &&
    x.title === y.title &&
    x.items.length === y.items.length &&
    x.items.every((it, i) => it === y.items[i]) &&
    (s === t ||
      (s !== undefined &&
        t !== undefined &&
        s.state === t.state &&
        s.streaming === t.streaming &&
        s.downloadRate === t.downloadRate &&
        s.uploadRate === t.uploadRate))
  );
}

/** One torrent; its files are listed (and rendered) only while it is open. */
export const TorrentRow = memo(function TorrentRow({ torrent, open, onToggle }: RowProps) {
  const { infoHash, name, items, title, size, cached, transfer, peers } = torrent;
  const first = items[0];
  const done = size > 0 && cached >= size;
  const id = `activity-${infoHash}`;
  const filesId = `${id}-files`;
  const state = transfer?.streaming ? "Streaming" : stateLabels[transfer?.state ?? "idle"];
  // A complete torrent that is not loaded has nothing to report: its section says it all.
  const quiet = done && !transfer;
  return (
    <li className="torrent">
      <button
        type="button"
        className="activity-row torrent-row"
        aria-expanded={open}
        aria-controls={open ? filesId : undefined}
        aria-label={name}
        aria-describedby={quiet ? `${id}-meta` : `${id}-meta ${id}-stats`}
        onClick={() => onToggle(infoHash)}
        data-nav-id={`activity:${infoHash}`}
      >
        <span className="activity-thumb">
          <Thumb urls={[first?.thumbUrl, title?.backdropUrl]} name={name} />
        </span>
        <span className="activity-text">
          <b>{name}</b>
          {!done && <Meter value={percent(cached, size)} label={`${name} on disk`} />}
          <span className="activity-meta" id={`${id}-meta`}>
            {plural(items.length, "file")} · {bytesText(cached, size)}
            {torrent.pinned && " · Kept"}
          </span>
        </span>
        {!quiet && (
          <span className="activity-stats" id={`${id}-stats`}>
            <span className={isActive(transfer) ? undefined : "muted"}>{state}</span>
            {transfer && transfer.downloadRate > 0 && (
              <span aria-label={`Download ${formatRate(transfer.downloadRate)}`}>↓ {formatRate(transfer.downloadRate)}</span>
            )}
            {transfer && transfer.uploadRate > 0 && (
              <span aria-label={`Upload ${formatRate(transfer.uploadRate)}`}>↑ {formatRate(transfer.uploadRate)}</span>
            )}
            {(transfer || peers > 0) && (
              <span>
                <i className={peers > 0 ? "dot" : "dot off"} aria-hidden="true" />
                {peersText(peers)}
              </span>
            )}
          </span>
        )}
        <Icon name="down" className="torrent-chevron" />
      </button>
      {open && (
        <ul id={filesId} className="torrent-files" role="list" aria-label={`Files of ${name}`}>
          {items.map((i) => (
            <FileRow key={i.id} item={i} mixed={!title} />
          ))}
        </ul>
      )}
    </li>
  );
}, sameRow);

/** A file of an open torrent, linking where the title or player is. */
function FileRow({ item, mixed }: { item: Item; mixed: boolean }) {
  const code = episodeCode(item);
  const file = fileName(item.path);
  // Within one title the episode code (or file name) is what tells files apart.
  const label = mixed ? (code ? `${item.title} · ${code}` : item.title) : code || file;
  const done = item.cached >= item.size;
  return (
    <li>
      <a
        className="file-row"
        href={item.titleId == null ? href.play(item.id) : href.title(item.titleId)}
        data-nav-id={`activity:${item.id}`}
      >
        <span className="file-text">
          <b>{label}</b>
          {label !== file && <span className="file-name">{file}</span>}
        </span>
        <span className="file-progress">
          {!done && <Meter value={percent(item.cached, item.size)} label={`${label} on disk`} />}
          <span className="activity-meta">
            {bytesText(item.cached, item.size)}
            {item.pinned && " · Kept"}
          </span>
        </span>
      </a>
    </li>
  );
}
