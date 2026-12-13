import type { CastMember, Item, TitleDetail } from "../../shared/api/library";
import { Art } from "../../shared/ui/Art";
import { Progress } from "../../shared/ui/Cards";
import { HealthSignal } from "../../shared/ui/Health";
import { Icon } from "../../shared/ui/Icons";
import { fileName, formatRemaining, formatSize, percent, plural, resolutionOf } from "../../shared/lib/format";
import { healthBadge, signalTone } from "../../shared/lib/health";
import { fraction, isInProgress, isWatched } from "../../shared/lib/progress";
import { playTarget } from "../../shared/lib/titles";
import { href } from "../../shared/nav/router";

/** A movie's files when there is more than one: pick which to play. */
export function Versions({ items }: { items: Item[] }) {
  return (
    <section className="detail-section" aria-labelledby="versions-heading">
      <h2 id="versions-heading">Versions</h2>
      <ul className="versions" role="list" data-nav-group="column">
        {items.map((it) => {
          const res = resolutionOf(it.path);
          const state = isWatched(it) ? "Watched" : isInProgress(it) && it.progress ? formatRemaining(it.progress) : null;
          return (
            <li key={it.id}>
              <a className="version" href={href.play(it.id)} data-nav-id={`version:${it.id}`}>
                <span className="tag">{res === "2160p" ? "4K" : (res ?? "File")}</span>
                <span className="version-name">{fileName(it.path)}</span>
                <span className="version-meta">
                  {formatSize(it.size)} · {percent(it.cached, it.size)}% on disk
                  {state && ` · ${state}`}
                </span>
                <span className="version-signal">
                  <HealthSignal tone={signalTone(it)} />
                </span>
                <Icon name="play" />
                {it.progress && <Progress value={fraction(it.progress)} />}
              </a>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

export function Cast({ cast, titleName }: { cast: CastMember[]; titleName: string }) {
  return (
    <section className="detail-section" aria-labelledby="cast-heading">
      <h2 id="cast-heading">Cast</h2>
      <ul className="strip cast" role="list" data-nav-group="row" data-nav-wall>
        {cast.map((c, i) => (
          <li key={`${c.name}-${i}`} className="person" tabIndex={0} data-nav-id={`cast:${i}`}>
            <div className="person-photo">
              {c.photoUrl ? (
                <Art sources={[{ url: c.photoUrl, kind: "poster" }]} name={`${titleName} ${c.name}`} label={false} />
              ) : (
                <span className="person-initials" aria-hidden="true">
                  {initials(c.name)}
                </span>
              )}
            </div>
            <b>{c.name}</b>
            {c.character && <span>{c.character}</span>}
          </li>
        ))}
      </ul>
    </section>
  );
}

const initials = (name: string) =>
  name
    .split(/\s+/)
    .map((w) => w[0] ?? "")
    .slice(0, 2)
    .join("")
    .toUpperCase();

const matchText: Record<TitleDetail["match"], string> = {
  pending: "Looking up details",
  matched: "From TMDB",
  manual: "From TMDB, matched by hand",
  none: "No match found",
  failed: "Lookup failed",
  unmatched: "Unmatched; showing the file name",
};

/** Plain facts about the files behind a title. */
export function Facts({ detail, items, metadataOff }: { detail: TitleDetail; items: Item[]; metadataOff: boolean }) {
  const size = items.reduce((n, i) => n + i.size, 0);
  const cached = items.reduce((n, i) => n + i.cached, 0);
  const kept = items.length > 0 && items.every((i) => i.pinned);
  const only = items.length === 1 ? items[0] : undefined;
  const target = playTarget(detail, items);
  const sharing = target ? healthBadge(target.item, Date.now() / 1000) : null;
  return (
    <section className="detail-section" aria-labelledby="facts-heading">
      <h2 id="facts-heading">Files</h2>
      <dl className="facts">
        <dt>Size</dt>
        <dd>
          {plural(items.length, "file")} · {formatSize(size)}
        </dd>
        <dt>On disk</dt>
        <dd>
          {formatSize(cached)} cached ({percent(cached, size)}%)
        </dd>
        {sharing && (
          <>
            <dt>Sharing</dt>
            <dd>{sharing.detail ? `${sharing.text} · ${sharing.detail}` : sharing.text}</dd>
          </>
        )}
        <dt>Kept</dt>
        <dd>{kept ? "Yes, never cleared from the cache" : "No, may be cleared when the cache is full"}</dd>
        <dt>Details</dt>
        <dd>{metadataOff ? "Off: no TMDB key" : matchText[detail.match]}</dd>
        {only && (
          <>
            <dt>File</dt>
            <dd className="facts-path">{only.path}</dd>
          </>
        )}
      </dl>
    </section>
  );
}
