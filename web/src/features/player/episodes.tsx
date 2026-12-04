// A show's episodes inside the player: the list panel, the up-next card, and
// what Previous and Next lead to.

import { useState } from "react";
import type { Item, Season, TitleDetail } from "../../shared/api/library";
import { Art } from "../../shared/ui/Art";
import { Icon } from "../../shared/ui/Icons";
import { episodeCode } from "../../shared/lib/titles";
import { fraction, isWatched } from "../../shared/lib/progress";

export type EpisodeRef = { item: Item; name: string };

/** The episode's name from metadata, else its code. */
export function episodeName(detail: TitleDetail | null, item: Item): string {
  const ep = detail?.seasons?.find((s) => s.season === item.season)?.episodes.find((e) => e.episode === item.episode);
  return ep?.name || (item.episode != null ? `Episode ${item.episode}` : item.title);
}

/** Every episode with a file, in order. */
function playable(detail: TitleDetail): Item[] {
  const byId = new Map(detail.items.map((i) => [i.id, i]));
  // A file of several episodes is listed under each of them; play it once.
  const seen = new Set<number>();
  return (detail.seasons ?? []).flatMap((s) =>
    s.episodes.flatMap((e) => {
      const first = e.itemIds.map((id) => byId.get(id)).find(Boolean);
      if (!first || seen.has(first.id)) return [];
      seen.add(first.id);
      return [first];
    }),
  );
}

/** The episodes around the one playing. */
export function neighbours(detail: TitleDetail | null, item: Item): { previous: EpisodeRef | null; next: EpisodeRef | null } {
  if (!detail || detail.kind !== "show") return { previous: null, next: null };
  const list = playable(detail);
  // By id, so a file of several episodes is found once; another file of the
  // same episode by its numbers.
  let at = list.findIndex((i) => i.id === item.id);
  if (at < 0) at = list.findIndex((i) => i.season === item.season && i.episode === item.episode);
  const prev = at > 0 ? list[at - 1] : undefined;
  const next = (item.nextId != null ? detail.items.find((i) => i.id === item.nextId) : undefined) ?? (at >= 0 ? list[at + 1] : undefined);
  return {
    previous: prev ? { item: prev, name: episodeName(detail, prev) } : null,
    next: next ? { item: next, name: episodeName(detail, next) } : null,
  };
}

type PanelProps = {
  detail: TitleDetail;
  current: Item;
  /** Position now, for the playing episode's progress. */
  playedFraction: number;
  onPlay: (item: Item) => void;
};

/** The list of a season's episodes, starting at the one playing. */
export function EpisodeList({ detail, current, playedFraction, onPlay }: PanelProps) {
  const seasons = detail.seasons ?? [];
  const [season, setSeason] = useState(current.season ?? seasons[0]?.season ?? 1);
  const shown: Season | undefined = seasons.find((s) => s.season === season) ?? seasons[0];
  const items = new Map(detail.items.map((i) => [i.id, i]));
  if (!shown) return null;
  return (
    <>
      {seasons.length > 1 && (
        <div className="panel-pills" role="group" aria-label="Season" data-nav-group="row">
          {seasons.map((s) => (
            <button key={s.season} type="button" className="pill" aria-pressed={s.season === shown.season} onClick={() => setSeason(s.season)}>
              {s.season === 0 ? "Specials" : `Season ${s.season}`}
            </button>
          ))}
        </div>
      )}
      <ol className="panel-episodes" data-nav-group="column">
        {shown.episodes.map((ep) => {
          const item = ep.itemIds.map((id) => items.get(id)).find(Boolean);
          const playing = item?.id === current.id;
          const name = ep.name || `Episode ${ep.episode}`;
          const done = playing ? playedFraction : item ? fraction(item.progress) : 0;
          const status = !item ? "Not in your library" : playing ? "Playing" : isWatched(item) ? "Watched" : null;
          return (
            <li key={ep.episode}>
              <button
                type="button"
                className="panel-episode"
                aria-current={playing || undefined}
                aria-disabled={!item || undefined}
                onClick={() => item && !playing && onPlay(item)}
              >
                <span className="panel-still">
                  <Art sources={[{ url: ep.stillUrl, kind: "poster" }, { url: item?.thumbUrl, kind: "poster" }]} name={`${detail.title} ${ep.episode}`} label={false} />
                  {done > 0 && (
                    <span className="panel-progress" aria-hidden="true">
                      <span style={{ width: `${Math.round(done * 100)}%` }} />
                    </span>
                  )}
                </span>
                <span className="panel-option-text">
                  <b>
                    {ep.episode}. {name}
                  </b>
                  {status && <small className={playing ? "accent" : undefined}>{status}</small>}
                </span>
              </button>
            </li>
          );
        })}
      </ol>
    </>
  );
}

type NextProps = {
  next: EpisodeRef;
  /** Seconds until it starts, or null when it waits for the viewer. */
  countdown: number | null;
  onPlay: () => void;
  onCancel: () => void;
};

/** "Up next", near the end and after it. */
export function NextCard({ next, countdown, onPlay, onCancel }: NextProps) {
  return (
    <div className="next-card" role="region" aria-label="Next episode" data-nav-group="row">
      <button type="button" className="next-main" onClick={onPlay} data-next-play>
        <span className="next-still">
          <Art sources={[{ url: next.item.thumbUrl, kind: "poster" }]} name={next.name} label={false} />
          <Icon name="play" />
        </span>
        <span className="next-text">
          <small aria-live="polite">{countdown !== null ? `Next in ${countdown} s` : "Up next"}</small>
          <b>
            {episodeCode(next.item).replace(":", " · ")} · {next.name}
          </b>
        </span>
      </button>
      <button type="button" className="icon-btn small" aria-label="Cancel next episode" onClick={onCancel}>
        <Icon name="close" />
      </button>
    </div>
  );
}
