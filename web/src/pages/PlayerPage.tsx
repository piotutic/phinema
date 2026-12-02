import { useEffect, useState } from "react";
import { api, errorText, type Item } from "../api";
import { BackIcon, PinIcon } from "../components/Icons";
import { VideoPlayer } from "../components/VideoPlayer";
import { formatSize, peersText, percent, subtitle } from "../format";
import { useLibraryItem } from "../library";
import { href } from "../router";

export function PlayerPage({ id }: { id: number }) {
  // Fetched once: the player needs a fixed stream URL and the progress as it
  // was when playback started. Live fields come from the library poll below.
  const [item, setItem] = useState<Item | null>(null);
  const [error, setError] = useState<string | null>(null);
  const live = useLibraryItem(id);

  useEffect(() => {
    let cancelled = false;
    api
      .item(id)
      .then((i) => !cancelled && setItem(i))
      .catch((err: unknown) => !cancelled && setError(errorText(err)));
    return () => {
      cancelled = true;
    };
  }, [id]);

  const current = live ?? item;

  return (
    <div className="page player-page">
      <a className="back-link" href={href.library}>
        <BackIcon size={16} />
        <span>Library</span>
      </a>

      {error && !item && (
        <div className="banner error" role="alert">
          {error}
        </div>
      )}

      {item && current && (
        <>
          <VideoPlayer
            id={item.id}
            streamUrl={item.streamUrl}
            initialProgress={item.progress}
            path={item.path}
          />
          <div className="player-info">
            <div className="player-heading">
              <h1 className="player-title">{current.title}</h1>
              {subtitle(current) && <p className="player-sub">{subtitle(current)}</p>}
            </div>
            <DownloadState item={current} />
          </div>
        </>
      )}

      {!item && !error && <div className="player-frame skeleton" aria-label="Loading" />}
    </div>
  );
}

function DownloadState({ item }: { item: Item }) {
  const pct = percent(item.cached, item.size);
  const complete = item.size > 0 && item.cached >= item.size;
  return (
    <div className="download-state">
      <div
        className="meter"
        role="progressbar"
        aria-label="Downloaded"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct}
      >
        <span style={{ width: `${pct}%` }} />
      </div>
      <p className="muted small">
        {complete ? "Fully downloaded" : `${pct}% downloaded`}
        {" · "}
        {formatSize(item.size)}
        {" · "}
        {peersText(item.peers)}
        {item.pinned && (
          <>
            {" · "}
            <span className="kept">
              <PinIcon size={12} /> Kept
            </span>
          </>
        )}
      </p>
      <p className="muted small path" title={item.path}>
        {item.path}
      </p>
    </div>
  );
}
