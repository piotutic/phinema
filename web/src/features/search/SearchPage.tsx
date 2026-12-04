import { useEffect, useMemo, useRef, useState } from "react";
import { TitleCard } from "../../shared/ui/Cards";
import { Icon } from "../../shared/ui/Icons";
import { ErrorState, GridSkeleton } from "../../shared/ui/States";
import { itemsByTitle, sortTitles } from "../../shared/lib/titles";
import { searchIndex, searchLibrary, type SearchResults } from "./searchLibrary";
import { plural } from "../../shared/lib/format";
import { useLibrary } from "../../shared/api/useLibrary";
import { focusElement } from "../../shared/nav/focus";
import { href, navigate } from "../../shared/nav/router";

/**
 * Filters the library as you type: titles, years and genres, then file names
 * for anything the titles missed. Works with a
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
  const writeQuery = (next: string) => {
    if (next === written.current) return;
    written.current = next;
    navigate(href.search(next), { replace: true });
  };
  useEffect(() => {
    const next = q.trim();
    if (next === written.current) return;
    const t = window.setTimeout(() => writeQuery(next), 400);
    return () => window.clearTimeout(t);
  }, [q]);

  const byTitle = useMemo(() => (library ? itemsByTitle(library) : new Map()), [library]);
  const index = useMemo(() => (library ? searchIndex(library) : []), [library]);
  const results = useMemo<SearchResults>(() => {
    if (!library) return { titles: [], files: [] };
    if (q.trim()) return searchLibrary(index, q);
    return { titles: sortTitles(library.titles, "recent").slice(0, 18), files: [] };
  }, [library, index, q]);
  const count = results.titles.length + results.files.length;

  if (!library && error) return <ErrorState message={error} />;

  const toResults = () => {
    writeQuery(q.trim());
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
          placeholder="Titles, years, genres, files"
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
        {q.trim() ? (count ? plural(count, "result") : `Nothing matches “${q.trim()}”`) : "Recently added"}
      </h2>
      {!library ? (
        <GridSkeleton />
      ) : (
        // A result followed before the debounce ran still leaves the query
        // in the URL for Back. (Not on pointerdown: the URL change scrolls
        // the page to the top under the pointer.)
        <div ref={gridRef} onClickCapture={() => writeQuery(q.trim())}>
          {results.titles.length > 0 && (
            <div className="grid">
              {results.titles.map((t) => (
                <TitleCard key={t.id} title={t} items={byTitle.get(t.id)} navId={`search:${t.id}`} />
              ))}
            </div>
          )}
          {results.files.length > 0 && (
            <>
              <h2 className="section-title">Matching files</h2>
              <div className="grid">
                {results.files.map((t) => (
                  <TitleCard key={t.id} title={t} items={byTitle.get(t.id)} navId={`search:${t.id}`} />
                ))}
              </div>
            </>
          )}
        </div>
      )}
    </div>
  );
}
