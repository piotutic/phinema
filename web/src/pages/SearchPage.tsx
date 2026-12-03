import { useEffect, useMemo, useRef, useState } from "react";
import { TitleCard } from "../components/Cards";
import { Icon } from "../components/Icons";
import { ErrorState, GridSkeleton } from "../components/States";
import { itemsByTitle, searchTitles, sortTitles } from "../derive";
import { plural } from "../format";
import { useLibrary } from "../library";
import { focusElement } from "../nav/focus";
import { href, navigate } from "../router";

/**
 * Filters the library as you type: titles, years and genres. Works with a
 * TV's on-screen keyboard; Enter (or Down) moves to the results.
 */
export function SearchPage({ query }: { query: string }) {
  const { library, error } = useLibrary();
  const [q, setQ] = useState(query);
  const gridRef = useRef<HTMLDivElement>(null);
  // The query this page last wrote to the URL. Any other URL change came
  // from outside (Back, a link, a typed address) and replaces the box.
  const written = useRef(query);

  useEffect(() => {
    if (query === written.current) return;
    written.current = query;
    setQ(query);
  }, [query]);

  // Keep the query in the URL, so Back from a result returns to it. Only a
  // real change is written, so the URL never echoes back into the box.
  useEffect(() => {
    const next = q.trim();
    if (next === written.current) return;
    const t = window.setTimeout(() => {
      written.current = next;
      navigate(href.search(next), { replace: true });
    }, 400);
    return () => window.clearTimeout(t);
  }, [q]);

  const byTitle = useMemo(() => (library ? itemsByTitle(library) : new Map()), [library]);
  const results = useMemo(() => {
    if (!library) return [];
    return q.trim() ? searchTitles(library.titles, q) : sortTitles(library.titles, "recent").slice(0, 18);
  }, [library, q]);

  if (!library && error) return <ErrorState message={error} />;

  const toResults = () => {
    written.current = q.trim();
    navigate(href.search(written.current), { replace: true });
    const first = gridRef.current?.querySelector<HTMLElement>(".card");
    if (first) focusElement(first);
  };

  return (
    <div className="page">
      <h1 className="visually-hidden">Search</h1>
      <form
        className="search-box"
        role="search"
        onSubmit={(e) => {
          e.preventDefault();
          toResults();
        }}
      >
        <Icon name="search" />
        <input
          className="search-input"
          type="search"
          enterKeyHint="search"
          placeholder="Titles, years, genres"
          aria-label="Search the library"
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          data-autofocus
          data-nav-id="search:input"
        />
        {q && (
          <button type="button" className="icon-btn" aria-label="Clear" onClick={() => setQ("")}>
            <Icon name="close" />
          </button>
        )}
      </form>
      <h2 className="section-title" aria-live="polite">
        {q.trim() ? (results.length ? plural(results.length, "result") : `Nothing matches “${q.trim()}”`) : "Recently added"}
      </h2>
      {!library ? (
        <GridSkeleton />
      ) : (
        <div className="grid" ref={gridRef}>
          {results.map((t) => (
            <TitleCard key={t.id} title={t} items={byTitle.get(t.id)} navId={`search:${t.id}`} />
          ))}
        </div>
      )}
    </div>
  );
}
