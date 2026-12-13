import { memo } from "react";
import type { Item, Title } from "../api/library";
import { episodeCode } from "../lib/titles";
import { formatRemaining } from "../lib/format";
import { fraction, isInProgress } from "../lib/progress";
import { signalWords, titleHealth } from "../lib/health";
import { href } from "../nav/router";
import { Art } from "./Art";
import { HealthSignal } from "./Health";
import { Icon } from "./Icons";

type TitleCardProps = {
  title: Title;
  /** The title's files, for a frame when there is no poster, and progress. */
  items: Item[] | undefined;
  navId: string;
  /** Where focus starts on the page. */
  autoFocus?: boolean;
};

/** A poster that opens the title. Enter on a TV does the same. */
export const TitleCard = memo(function TitleCard({ title, items, navId, autoFocus }: TitleCardProps) {
  const frame = items?.find((i) => i.thumbUrl)?.thumbUrl;
  const resume = items?.filter(isInProgress).sort((a, b) => (b.progress?.updatedAt ?? 0) - (a.progress?.updatedAt ?? 0))[0];
  const done = resume ? fraction(resume.progress) : 0;
  const health = titleHealth(title, items ?? []);
  // The card's label replaces its contents for a screen reader, so the signal's words go here too.
  const label = [title.title, title.year, title.kind === "show" ? "series" : null, health && signalWords[health]]
    .filter(Boolean)
    .join(", ");
  return (
    <a
      className="card card-poster"
      href={href.title(title.id)}
      data-nav-id={navId}
      data-hero={`t${title.id}`}
      data-autofocus={autoFocus || undefined}
      aria-label={label}
    >
      <Art
        sources={[
          { url: title.posterUrl, kind: "poster" },
          { url: frame, kind: "frame" },
        ]}
        name={title.title}
        kicker={title.year ? String(title.year) : undefined}
      />
      <HealthSignal tone={health} className="card-signal" />
      {title.kind === "show" && <span className="card-badge">Series</span>}
      {done > 0 && <Progress value={done} />}
    </a>
  );
});

type ResumeCardProps = { item: Item; title: Title | undefined; navId: string; autoFocus?: boolean };

/** A landscape card that resumes playback straight away. */
export const ResumeCard = memo(function ResumeCard({ item, title, navId, autoFocus }: ResumeCardProps) {
  const name = title?.title ?? item.title;
  const code = episodeCode(item);
  const left = item.progress ? formatRemaining(item.progress) : "";
  return (
    <a
      className="card card-wide"
      href={href.play(item.id)}
      data-nav-id={navId}
      data-hero={`i${item.id}`}
      data-autofocus={autoFocus || undefined}
      aria-label={[`Resume ${name}`, code, left].filter(Boolean).join(", ")}
    >
      <Art
        sources={[
          { url: title?.backdropUrl, kind: "frame" },
          { url: item.thumbUrl, kind: "frame" },
        ]}
        name={name}
        kicker={code || undefined}
      />
      <span className="card-left">{left}</span>
      <span className="card-play" aria-hidden="true">
        <Icon name="play" />
      </span>
      <Progress value={fraction(item.progress)} />
    </a>
  );
});

export function SeeAllCard({ to, count, wide, navId }: { to: string; count: number; wide?: boolean; navId: string }) {
  return (
    <a className={wide ? "card card-wide card-more" : "card card-poster card-more"} href={to} data-nav-id={navId}>
      <span className="card-more-inner">
        <Icon name="chevron" />
        <span>See all</span>
        <small>{count} titles</small>
      </span>
    </a>
  );
}

export function Progress({ value }: { value: number }) {
  return (
    <span className="bar" aria-hidden="true">
      <i style={{ width: `${Math.round(value * 100)}%` }} />
    </span>
  );
}
