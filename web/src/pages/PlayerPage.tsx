import { useEffect, useState } from "react";
import { api, errorText, type Item } from "../api";
import { Icon } from "../components/Icons";
import { Player } from "../player/Player";
import { goBack } from "../router";

/** Full-bleed playback. */
export function PlayerPage({ id }: { id: number }) {
  // Fetched once: the player needs a fixed stream URL and the progress as it
  // was when playback started.
  const [item, setItem] = useState<Item | null>(null);
  const [error, setError] = useState<string | null>(null);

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

  if (item) return <Player item={item} />;
  return (
    <div className="player player-empty">
      <header className="player-top">
        <button type="button" className="round-btn" aria-label="Back" onClick={goBack} data-autofocus>
          <Icon name="back" />
        </button>
      </header>
      {error ? (
        <div className="player-failure" role="alert">
          <Icon name="alert" className="state-icon" />
          <h2>Can’t open this file</h2>
          <p>{error}</p>
        </div>
      ) : (
        <div className="player-loading" role="status">
          <span className="spinner" aria-hidden="true" />
          <b>Opening</b>
        </div>
      )}
    </div>
  );
}
