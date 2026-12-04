import { useEffect, useRef, useState } from "react";
import { ApiError, errorText } from "../../shared/api/client";
import { api, type Item } from "../../shared/api/library";
import { Icon } from "../../shared/ui/Icons";
import { focusElement } from "../../shared/nav/focus";
import { Player } from "./Player";
import { goBack, href } from "../../shared/nav/router";

type LoadError = { text: string; gone: boolean };

/** Full-bleed playback. */
export function PlayerPage({ id }: { id: number }) {
  // Fetched once: the player needs a fixed stream URL and the progress as it
  // was when playback started.
  const [item, setItem] = useState<Item | null>(null);
  const [error, setError] = useState<LoadError | null>(null);
  const [attempt, setAttempt] = useState(0);
  const home = useRef<HTMLAnchorElement>(null);
  const retry = useRef<HTMLButtonElement>(null);
  const back = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    let cancelled = false;
    setError(null);
    api
      .item(id)
      .then((i) => !cancelled && setItem(i))
      .catch((err: unknown) => {
        if (cancelled) return;
        const gone = err instanceof ApiError && (err.status === 404 || err.message === "not found");
        setError({ text: errorText(err), gone });
      });
    return () => {
      cancelled = true;
    };
  }, [id, attempt]);

  // Back had focus while it loaded; the way on takes it once it failed.
  useEffect(() => {
    const el = retry.current ?? home.current;
    if (error && el) focusElement(el);
  }, [error]);

  // The retry button goes away while it loads again; Back holds focus meanwhile.
  const tryAgain = () => {
    if (back.current) focusElement(back.current);
    setAttempt((n) => n + 1);
  };

  if (item) return <Player item={item} />;
  return (
    <div className="player player-empty">
      <header className="player-top">
        <button ref={back} type="button" className="round-btn" aria-label="Back" onClick={goBack} data-autofocus={!error || undefined}>
          <Icon name="back" />
        </button>
      </header>
      {error?.gone ? (
        <div className="player-failure" role="alert">
          <Icon name="film" className="state-icon" />
          <h2>This title is gone</h2>
          <p>It was removed from the library.</p>
          <div className="actions">
            <a ref={home} className="btn primary" href={href.home} data-autofocus>
              <Icon name="home" />
              Go home
            </a>
          </div>
        </div>
      ) : error ? (
        <div className="player-failure" role="alert">
          <Icon name="alert" className="state-icon" />
          <h2>Can’t open this file</h2>
          <p>{error.text}</p>
          <div className="actions">
            <button ref={retry} type="button" className="btn primary" onClick={tryAgain} data-autofocus>
              <Icon name="refresh" />
              Try again
            </button>
            <a className="btn" href={href.home}>
              <Icon name="home" />
              Go home
            </a>
          </div>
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
