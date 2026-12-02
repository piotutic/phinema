import { useMemo } from "react";
import { TitleCard } from "../components/Cards";
import { Picker, Segmented } from "../components/Controls";
import { ErrorState, GridSkeleton } from "../components/States";
import { genreCounts, itemsByTitle, sortTitles } from "../derive";
import { plural } from "../format";
import { useLibrary } from "../library";
import { href, navigate, type BrowseKind, type SortKey } from "../router";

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
  const byTitle = useMemo(() => (library ? itemsByTitle(library) : new Map()), [library]);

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
        <div className="grid">
          {shown.map((t, i) => (
            <TitleCard key={t.id} title={t} items={byTitle.get(t.id)} navId={`grid:${t.id}`} autoFocus={i === 0} />
          ))}
        </div>
      )}
    </div>
  );
}
