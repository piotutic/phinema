import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { Item, Title } from "../../shared/api/library";
import { TitleCard } from "../../shared/ui/Cards";
import { Picker, Segmented } from "../../shared/ui/Controls";
import { ErrorState, GridSkeleton } from "../../shared/ui/States";
import { genreCounts, itemsByTitle, sortTitles } from "../../shared/lib/titles";
import { plural } from "../../shared/lib/format";
import { useLibrary } from "../../shared/api/useLibrary";
import { entryKey, href, navigate, useLocation, type BrowseKind, type SortKey } from "../../shared/nav/router";

const sortOptions: { value: SortKey; label: string }[] = [
  { value: "recent", label: "Recently added" },
  { value: "az", label: "A–Z" },
  { value: "year", label: "Year" },
  { value: "rating", label: "Rating" },
];

type Props = { kind: BrowseKind; sort: SortKey; genre: string };

/** Every movie or every show, sorted and filtered by genre. */
export function BrowsePage({ kind, sort, genre }: Props) {
  const { library, error } = useLibrary();
  const heading = kind === "movie" ? "Movies" : "Shows";

  const all = useMemo(() => library?.titles.filter((t) => t.kind === kind) ?? [], [library, kind]);
  const genres = useMemo(() => genreCounts(all).map(([g]) => g), [all]);
  const shown = useMemo(
    () => sortTitles(genre ? all.filter((t) => t.genres.includes(genre)) : all, sort),
    [all, genre, sort],
  );
  const byTitle = useMemo(() => (library ? itemsByTitle(library) : new Map<number, Item[]>()), [library]);

  const go = (next: Partial<Props>) =>
    navigate(href.browse(kind, { sort: next.sort ?? sort, genre: next.genre ?? genre }), { replace: true });

  if (!library && error) return <ErrorState message={error} />;

  return (
    <div className="page">
      <header className="page-head">
        <h1>{heading}</h1>
        {library && <p className="page-count">{plural(shown.length, kind === "movie" ? "movie" : "show")}</p>}
      </header>
      <div className="toolbar">
        <Segmented
          label="Sort by"
          options={sortOptions}
          value={sort}
          onChange={(v) => go({ sort: v as SortKey })}
        />
        {genres.length > 0 && (
          <Picker
            label="Genre"
            options={[{ value: "", label: "All genres" }, ...genres.map((g) => ({ value: g, label: g }))]}
            value={genre}
            onChange={(v) => go({ genre: v })}
          />
        )}
      </div>
      {!library ? (
        <GridSkeleton />
      ) : shown.length === 0 ? (
        <p className="empty-note">
          {all.length === 0 ? `No ${heading.toLowerCase()} yet.` : `No ${heading.toLowerCase()} in ${genre}.`}
        </p>
      ) : (
        <PagedGrid titles={shown} byTitle={byTitle} />
      )}
    </div>
  );
}

const PAGE = 60;

/** How many cards each history entry showed, so Back can focus a late one. */
const shownCounts = new Map<string, number>();

/**
 * The grid in pages of 60: more cards are added as the end comes near,
 * whether by scrolling or by moving focus with the arrows.
 */
function PagedGrid({ titles, byTitle }: { titles: Title[]; byTitle: Map<number, Item[]> }) {
  const { hash, depth } = useLocation();
  const key = entryKey(hash, depth);
  const [count, setCount] = useState(() => shownCounts.get(key) ?? PAGE);
  const [at, setAt] = useState({ key, depth });
  if (at.key !== key) {
    setAt({ key, depth });
    // A new sort or genre replaces the entry and starts from the first page;
    // moving to another entry (Back) shows what it showed before.
    setCount(at.depth === depth ? PAGE : (shownCounts.get(key) ?? PAGE));
  }
  const sentinel = useRef<HTMLDivElement>(null);
  const more = count < titles.length;
  const grow = useCallback(() => setCount((c) => (c < titles.length ? c + PAGE : c)), [titles.length]);

  useEffect(() => {
    shownCounts.set(key, count);
  }, [key, count]);

  // Observed afresh after each page, so a sentinel still in range adds the
  // next one too.
  useEffect(() => {
    const el = sentinel.current;
    if (!el || !more) return;
    const io = new IntersectionObserver((entries) => entries.some((e) => e.isIntersecting) && grow(), {
      rootMargin: "0px 0px 1200px 0px",
    });
    io.observe(el);
    return () => io.disconnect();
  }, [count, more, grow]);

  return (
    <>
      <div
        className="grid"
        onFocus={(e) => {
          // Focus in the last page's final rows: add the next page before
          // the arrows run out of cards.
          const card = (e.target as HTMLElement).closest(".card");
          const cards = e.currentTarget.children;
          if (more && card && Array.prototype.indexOf.call(cards, card) >= cards.length - 18) grow();
        }}
      >
        {titles.slice(0, count).map((t, i) => (
          <TitleCard key={t.id} title={t} items={byTitle.get(t.id)} navId={`grid:${t.id}`} autoFocus={i === 0} />
        ))}
      </div>
      {more && <div ref={sentinel} className="grid-sentinel" aria-hidden="true" />}
    </>
  );
}
