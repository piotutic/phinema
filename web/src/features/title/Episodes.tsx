import { useState } from "react";
import type { Episode, Item, Season } from "../../shared/api/library";
import { Art } from "../../shared/ui/Art";
import { Progress } from "../../shared/ui/Cards";
import { HealthSignal } from "../../shared/ui/Health";
import { signalTone } from "../../shared/lib/health";
import { Icon } from "../../shared/ui/Icons";
import { formatRemaining, formatRuntime } from "../../shared/lib/format";
import { fraction, isInProgress, isWatched } from "../../shared/lib/progress";
import { href } from "../../shared/nav/router";

type Props = {
  titleName: string;
  seasons: Season[];
  items: Map<number, Item>;
  /** The season to open first: the one Play would continue in. */
  initialSeason: number | undefined;
};

/** Season picker and the episodes of the chosen season. */
export function Episodes({ titleName, seasons, items, initialSeason }: Props) {
  const [season, setSeason] = useState(initialSeason ?? seasons[0]?.season ?? 1);
  const current = seasons.find((s) => s.season === season) ?? seasons[0];
  if (!current) return null;

  return (
    <section className="episodes" aria-label="Episodes">
      {seasons.length > 1 && (
        <div className="seasons" data-nav-group="row" role="group" aria-label="Season">
          {seasons.map((s) => (
            <button
              key={s.season}
              type="button"
              className="pill"
              aria-pressed={s.season === current.season}
              onClick={() => setSeason(s.season)}
            >
              {s.season === 0 ? "Specials" : `Season ${s.season}`}
            </button>
          ))}
        </div>
      )}
      <ol className="episode-list" data-nav-group="column">
        {current.episodes.map((ep) => (
          <li key={ep.episode}>
            <EpisodeRow titleName={titleName} season={current.season} ep={ep} items={items} />
          </li>
        ))}
      </ol>
    </section>
  );
}

function EpisodeRow({ titleName, season, ep, items }: { titleName: string; season: number; ep: Episode; items: Map<number, Item> }) {
  const files = ep.itemIds.map((id) => items.get(id)).filter((i): i is Item => Boolean(i));
  const item = files.find(isInProgress) ?? files[0];
  const name = ep.name || `Episode ${ep.episode}`;
  const runtime = ep.runtime ?? (item?.progress ? Math.round(item.progress.duration / 60) : null);
  const status = !item
    ? "Not in your library"
    : isWatched(item)
      ? "Watched"
      : isInProgress(item) && item.progress
        ? formatRemaining(item.progress)
        : null;

  const body = (
    <>
      <div className="still">
        <Art
          sources={[
            { url: ep.stillUrl, kind: "poster" },
            { url: item?.thumbUrl, kind: "poster" },
          ]}
          name={`${titleName} ${season}x${ep.episode}`}
          label={false}
        />
        {item && <Progress value={fraction(item.progress)} />}
        {item && (
          <span className="still-play" aria-hidden="true">
            <Icon name="play" />
          </span>
        )}
      </div>
      <div className="episode-text">
        <b>
          {ep.episode}. {name}
        </b>
        {status && <span className={item ? "episode-status" : "episode-status missing"}>{status}</span>}
        {ep.overview && <span className="episode-overview">{ep.overview}</span>}
      </div>
      {/* Runtime and signal share the last column; the signal's slot is always
          there, so every row's signal lines up. */}
      <span className="episode-side">
        {runtime ? <span className="episode-dur">{formatRuntime(runtime)}</span> : null}
        <span className="episode-signal">{item && !isWatched(item) && <HealthSignal tone={signalTone(item)} />}</span>
      </span>
    </>
  );

  if (!item) {
    // Known from metadata but there is no file: readable, not playable.
    return (
      <div className="episode unavailable" tabIndex={0} aria-disabled="true" data-nav-id={`ep:${season}:${ep.episode}`}>
        {body}
      </div>
    );
  }
  return (
    <a className="episode" href={href.play(item.id)} data-nav-id={`ep:${season}:${ep.episode}`}>
      {body}
    </a>
  );
}
