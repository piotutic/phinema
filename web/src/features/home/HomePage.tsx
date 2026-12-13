import { useCallback, useEffect, useMemo, useRef, useState, type FocusEvent, type WheelEvent } from "react";
import type { Item, Library, Title } from "../../shared/api/library";
import { Backdrop } from "../../shared/ui/Art";
import { ResumeCard, SeeAllCard, TitleCard } from "../../shared/ui/Cards";
import { EmptyLibrary, HomeSkeleton } from "./HomeStates";
import { ErrorState } from "../../shared/ui/States";
import { Icon } from "../../shared/ui/Icons";
import { episodeCode, genreCounts, itemsByTitle, playTarget, sortTitles } from "../../shared/lib/titles";
import { continueWatching, type ResumeEntry } from "./continueWatching";
import { formatRuntime, plural, resolutionOf } from "../../shared/lib/format";
import { useLibrary } from "../../shared/api/useLibrary";
import { focusElement, scrollBehavior } from "../../shared/nav/focus";
import { useBackHandler } from "../../shared/nav/keys";
import { href } from "../../shared/nav/router";
import { useStatus } from "../../shared/api/status";

const ROW_CAP = 12;
const GENRE_MIN = 3;
const GENRE_ROWS = 4;

type Card = { key: string; title?: Title; resume?: ResumeEntry };
type Row = { id: string; label: string; wide?: boolean; cards: Card[]; more?: { to: string; count: number } };

export function HomePage() {
  const { library, error } = useLibrary();
  if (!library) return error ? <ErrorState message={error} /> : <HomeSkeleton />;
  if (library.items.length === 0) return <EmptyLibrary pending={library.pending.length} />;
  return <Home library={library} />;
}

function buildRows(lib: Library): Row[] {
  const rows: Row[] = [];
  const titleCard = (t: Title): Card => ({ key: `t${t.id}`, title: t });
  const capped = (id: string, label: string, list: Title[], more?: string): Row => ({
    id,
    label,
    cards: list.slice(0, ROW_CAP).map(titleCard),
    more: more && list.length > ROW_CAP ? { to: more, count: list.length } : undefined,
  });

  const resume = continueWatching(lib);
  if (resume.length) {
    rows.push({ id: "continue", label: "Continue watching", wide: true, cards: resume.slice(0, ROW_CAP).map((r) => ({ key: `i${r.item.id}`, resume: r })) });
  }
  rows.push(capped("recent", "Recently added", sortTitles(lib.titles, "recent")));
  const movies = lib.titles.filter((t) => t.kind === "movie");
  const shows = lib.titles.filter((t) => t.kind === "show");
  if (movies.length) rows.push(capped("movies", "Movies", sortTitles(movies, "az"), href.browse("movie", { sort: "az" })));
  if (shows.length) rows.push(capped("shows", "Shows", sortTitles(shows, "az"), href.browse("show", { sort: "az" })));
  for (const [genre] of genreCounts(lib.titles).filter(([, n]) => n >= GENRE_MIN).slice(0, GENRE_ROWS)) {
    const list = sortTitles(lib.titles.filter((t) => t.genres.includes(genre)), "rating");
    const kind = list.filter((t) => t.kind === "show").length > list.length / 2 ? "show" : "movie";
    rows.push(capped(`g-${genre}`, genre, list, href.browse(kind, { genre, sort: "rating" })));
  }
  return rows.filter((r) => r.cards.length > 0);
}

function Home({ library }: { library: Library }) {
  const rows = useMemo(() => buildRows(library), [library]);
  const byTitle = useMemo(() => itemsByTitle(library), [library]);
  const [heroKey, setHeroKey] = useState<string | null>(null);
  const [compact, setCompact] = useState(false);
  const rowsRef = useRef<HTMLDivElement>(null);
  const heroTimer = useRef<number | undefined>(undefined);

  const firstKey = rows[0]?.cards[0]?.key ?? null;
  const hero = resolveHero(library, heroKey) ?? resolveHero(library, firstKey);

  // The hero follows focus (and taps), a beat behind so fast hops do not flash.
  const onFocus = useCallback((e: FocusEvent) => {
    const target = e.target as HTMLElement;
    const card = target.closest<HTMLElement>("[data-hero]");
    if (card?.dataset.hero) {
      const key = card.dataset.hero;
      window.clearTimeout(heroTimer.current);
      heroTimer.current = window.setTimeout(() => setHeroKey(key), 90);
    }
    reveal(target, rowsRef.current);
  }, []);
  useEffect(() => () => window.clearTimeout(heroTimer.current), []);

  // Scrolled rows shrink the hero to a strip; it returns at the top.
  useEffect(() => {
    const el = rowsRef.current;
    if (!el) return;
    const onScroll = () => {
      if (el.scrollTop > 30) setCompact(true);
      else if (el.scrollTop <= 2) setCompact(false);
    };
    el.addEventListener("scroll", onScroll, { passive: true });
    return () => el.removeEventListener("scroll", onScroll);
  }, []);

  // Home is a fixed screen and only the rows scroll, so a wheel over the hero
  // or backdrop would do nothing: pass it on to the rows. Over the rows the
  // browser scrolls them itself.
  const onWheel = useCallback((e: WheelEvent) => {
    const el = rowsRef.current;
    // Ctrl+wheel and a trackpad pinch are the browser's zoom, not a scroll.
    if (!el || e.ctrlKey || el.contains(e.target as Node) || e.deltaY === 0) return;
    const unit = e.deltaMode === 1 ? 40 : e.deltaMode === 2 ? el.clientHeight : 1;
    el.scrollBy({ top: e.deltaY * unit });
  }, []);

  useBackHandler(() => {
    const el = rowsRef.current;
    const active = document.activeElement;
    const inFirstRow = active instanceof HTMLElement && active.closest(".row") === el?.querySelector(".row");
    if (el && (el.scrollTop > 2 || (el.contains(active) && !inFirstRow))) {
      el.scrollTo({ top: 0, behavior: scrollBehavior() });
      const first = el.querySelector<HTMLElement>(".row .card");
      if (first) focusElement(first);
      return true;
    }
    const rail = document.querySelector<HTMLElement>(".rail [aria-current='page']");
    if (rail && active !== rail) {
      focusElement(rail);
      return true;
    }
    return false;
  });

  return (
    <div className={compact ? "home compact" : "home"} onFocus={onFocus} onWheel={onWheel}>
      {hero && <Backdrop key={hero.key} urls={hero.backdrops} name={hero.name} />}
      {hero && <Hero hero={hero} />}
      <div className="home-rows" ref={rowsRef} data-nav-reveal="manual">
        <HomeNotes pending={library.pending.length} />
        {rows.map((row, r) => (
          <section key={row.id} className="row" aria-labelledby={`row-${row.id}`}>
            <h2 id={`row-${row.id}`}>{row.label}</h2>
            <div className="strip" data-nav-group="row" data-nav-wall>
              {row.cards.map((c, i) => {
                const first = r === 0 && i === 0;
                const navId = `${row.id}:${c.key}`;
                if (c.resume) {
                  return <ResumeCard key={c.key} item={c.resume.item} title={c.resume.title} navId={navId} autoFocus={first} />;
                }
                if (c.title) {
                  return <TitleCard key={c.key} title={c.title} items={byTitle.get(c.title.id)} navId={navId} autoFocus={first} />;
                }
                return null;
              })}
              {row.more && <SeeAllCard to={row.more.to} count={row.more.count} navId={`${row.id}:more`} />}
            </div>
          </section>
        ))}
      </div>
    </div>
  );
}

/**
 * Home scrolls itself: the first row sits under the full hero, any other
 * row moves to the top of the list (which collapses the hero), and a row
 * scrolls sideways just enough to show the focused card.
 */
function reveal(target: HTMLElement, rowsEl: HTMLElement | null) {
  if (!rowsEl) return;
  const behavior = scrollBehavior();
  if (!rowsEl.contains(target)) {
    if (target.closest(".hero")) rowsEl.scrollTo({ top: 0, behavior });
    return;
  }
  const row = target.closest<HTMLElement>(".row");
  if (row) {
    const first = rowsEl.querySelector(".row") === row;
    rowsEl.scrollTo({ top: first ? 0 : row.offsetTop - rowsEl.clientHeight * 0.04, behavior });
  } else {
    // The hints above the first row.
    rowsEl.scrollTo({ top: 0, behavior });
  }
  const strip = target.closest<HTMLElement>(".strip");
  if (strip && strip !== target) {
    const pad = parseFloat(getComputedStyle(strip).paddingLeft) || 0;
    const left = target.offsetLeft - strip.offsetLeft;
    const right = left + target.offsetWidth;
    if (left - pad < strip.scrollLeft) strip.scrollTo({ left: left - pad, behavior });
    else if (right + pad > strip.scrollLeft + strip.clientWidth) {
      strip.scrollTo({ left: right + pad - strip.clientWidth, behavior });
    }
  }
}

type HeroData = {
  key: string;
  eyebrow: string;
  name: string;
  meta: string[];
  tag: string | null;
  rating: number | null;
  overview: string;
  play: { to: string; label: string } | null;
  details: string | null;
  backdrops: (string | null | undefined)[];
};

function resolveHero(lib: Library, key: string | null): HeroData | null {
  if (!key) return null;
  const id = Number(key.slice(1));
  let title: Title | undefined;
  let item: Item | undefined;
  if (key.startsWith("i")) {
    item = lib.items.find((i) => i.id === id);
    if (!item) return null;
    title = lib.titles.find((t) => t.id === item?.titleId);
  } else {
    title = lib.titles.find((t) => t.id === id);
    if (!title) return null;
  }
  const items = lib.items.filter((i) => i.titleId === title?.id);
  // The episode goes on the button, as on the title page; the card below
  // already shows the time left, so the hero's meta leaves both out.
  const code = item ? episodeCode(item) : "";
  const target = item ? { item, label: code ? `Resume ${code}` : "Resume" } : title ? playTarget(title, items) : null;
  const file = target?.item ?? items[0];
  const res = file ? resolutionOf(file.path) : null;

  const meta: string[] = [];
  const year = title?.year ?? item?.year;
  if (year) meta.push(String(year));
  if (title?.kind === "show" && title.seasonCount) meta.push(plural(title.seasonCount, "season"));
  else if (title?.runtime && !item) meta.push(formatRuntime(title.runtime));
  if (title?.genres.length) meta.push(title.genres.slice(0, 2).join(" · "));

  return {
    key,
    eyebrow: item ? "Continue watching" : title?.kind === "show" ? "Series" : "Film",
    name: title?.title ?? item?.title ?? "",
    meta,
    tag: res === "2160p" ? "4K" : res ? "HD" : null,
    rating: title?.rating ?? null,
    overview: title?.overview ?? "",
    play: target ? { to: href.play(target.item.id), label: target.label } : null,
    details: title ? href.title(title.id) : null,
    backdrops: [title?.backdropUrl, item?.thumbUrl, ...items.map((i) => i.thumbUrl)],
  };
}

function Hero({ hero }: { hero: HeroData }) {
  return (
    <div className="hero">
      <div className="eyebrow">{hero.eyebrow}</div>
      <h1 className="hero-title">{hero.name}</h1>
      <div className="meta">
        {hero.meta.map((m) => (
          <span key={m}>{m}</span>
        ))}
        {hero.rating != null && (
          <span>
            <span className="star" aria-hidden="true">
              ★
            </span>{" "}
            <span className="visually-hidden">Rated </span>
            {hero.rating.toFixed(1)}
          </span>
        )}
        {hero.tag && <span className="tag">{hero.tag}</span>}
      </div>
      {/* Folds away while compact: the rows have the screen then. */}
      <div className="hero-more">
        {hero.overview && <p className="synopsis">{hero.overview}</p>}
        <div className="actions">
          {hero.play && (
            <a className="btn primary" href={hero.play.to} data-nav-id="hero:play">
              <Icon name="play" />
              {hero.play.label}
            </a>
          )}
          {hero.details && (
            <a className="btn" href={hero.details} data-nav-id="hero:details">
              <Icon name="info" />
              Details
            </a>
          )}
        </div>
      </div>
    </div>
  );
}

const HINT_KEY = "phinema.hint.tmdb";

function readDismissed(): boolean {
  try {
    return localStorage.getItem(HINT_KEY) === "1";
  } catch {
    return false;
  }
}

/** One-time hints above the rows: a missing TMDB key, torrents still arriving. */
function HomeNotes({ pending }: { pending: number }) {
  const status = useStatus();
  const [dismissed, setDismissed] = useState(readDismissed);
  const showKey = status !== null && !status.metadataEnabled && !dismissed;
  if (!showKey && pending === 0) return null;

  const dismiss = () => {
    setDismissed(true);
    try {
      localStorage.setItem(HINT_KEY, "1");
    } catch {
      // Private mode: it stays dismissed for this visit.
    }
    const first = document.querySelector<HTMLElement>(".home-rows .card");
    if (first) focusElement(first);
  };

  return (
    <div className="home-notes" data-nav-group="row">
      {showKey && (
        <div className="note-card">
          <Icon name="sparkle" />
          <p>
            <strong>Add posters and descriptions.</strong> A free TMDB key in Settings fills in the details.
          </p>
          <a className="btn small" href={href.settings}>
            Open settings
          </a>
          <button type="button" className="icon-btn" aria-label="Dismiss" onClick={dismiss}>
            <Icon name="close" />
          </button>
        </div>
      )}
      {pending > 0 && (
        <a className="note-card note-link" href={href.activity}>
          <span className="spinner" aria-hidden="true" />
          <p>Fetching details for {plural(pending, "torrent")}</p>
          <Icon name="chevron" />
        </a>
      )}
    </div>
  );
}
