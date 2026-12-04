import { useCallback, useEffect, useId, useState, type FormEvent } from "react";
import { errorText } from "../../shared/api/client";
import { api, type MatchCandidate, type Title, type TitleDetail } from "../../shared/api/library";
import { Art } from "../../shared/ui/Art";
import { Picker, Segmented } from "../../shared/ui/Controls";
import { Modal } from "../../shared/ui/Dialog";
import { Icon } from "../../shared/ui/Icons";
import { fileName } from "../../shared/lib/format";
import { refreshLibrary, useLibrary } from "../../shared/api/useLibrary";
import { href, navigate } from "../../shared/nav/router";
import { useStatus } from "../../shared/api/status";
import { toast } from "../../shared/ui/toast";

type Mode = "find" | "edit" | "episode";

type Props = {
  detail: TitleDetail;
  onChange: (d: TitleDetail) => void;
  onClose: () => void;
  returnTo: () => HTMLElement | null;
};

/** Pick the right TMDB entry, undo a match, correct the parsed name, or make a file an episode of a show. */
export function FixMatchDialog({ detail, onChange, onClose, returnTo }: Props) {
  const status = useStatus();
  const enabled = status?.metadataEnabled ?? true;
  const [picked, setMode] = useState<Mode>("find");
  // Without a TMDB key there is nothing to search.
  const mode = enabled || picked !== "find" ? picked : "edit";
  const matched = detail.match === "matched" || detail.match === "manual";

  const run = async (task: () => Promise<TitleDetail>, done: string) => {
    try {
      onChange(await task());
      void refreshLibrary();
      toast(done);
      onClose();
    } catch (err) {
      toast(errorText(err), "error");
    }
  };

  // The file joins the show, so the show's page is where it now is. The
  // title is gone when that was its only file.
  const moveToShow = async (itemId: number, show: Title, season: number, episode: number) => {
    try {
      await api.updateItem(itemId, { episodeOf: { titleId: show.id, season, episode } });
      void refreshLibrary();
      if (show.id === detail.id) {
        // Renumbered in place: this page shows it.
        onChange(await api.title(detail.id));
        toast(`Moved to S${season}:E${episode}`);
        onClose();
        return;
      }
      toast(`Added to ${show.title}`);
      onClose();
      navigate(href.title(show.id), { replace: detail.items.length <= 1 });
    } catch (err) {
      toast(errorText(err), "error");
    }
  };

  return (
    <Modal
      title={enabled ? "Fix match" : "Fix title"}
      wide
      onClose={onClose}
      returnTo={returnTo}
      actions={
        enabled && (
          <>
            {matched && (
              <button type="button" className="btn" onClick={() => void run(() => api.unmatch(detail.id), "Unmatched")}>
                <Icon name="close" />
                Unmatch
              </button>
            )}
            <button
              type="button"
              className="btn"
              onClick={() => void run(() => api.refreshTitle(detail.id), "Looking up details again")}
            >
              <Icon name="refresh" />
              Refresh details
            </button>
          </>
        )
      }
    >
      <Segmented
        label="Fix by"
        value={mode}
        onChange={(v) => setMode(v as Mode)}
        options={[
          ...(enabled ? [{ value: "find", label: "Find the match" }] : []),
          { value: "edit", label: "Edit name" },
          { value: "episode", label: "Episode of a show" },
        ]}
      />
      {mode === "find" ? (
        <FindMatch detail={detail} onPick={(c) => void run(() => api.applyMatch(detail.id, c.providerId), `Matched to ${c.title}`)} />
      ) : mode === "edit" ? (
        <EditName detail={detail} onSave={(title, year) => run(() => api.updateTitle(detail.id, { title, year }), "Saved")} />
      ) : (
        <EpisodeOf detail={detail} onSave={moveToShow} />
      )}
    </Modal>
  );
}

function FindMatch({ detail, onPick }: { detail: TitleDetail; onPick: (c: MatchCandidate) => void }) {
  const [query, setQuery] = useState(detail.localTitle);
  const [year, setYear] = useState(detail.localYear ? String(detail.localYear) : "");
  const [results, setResults] = useState<MatchCandidate[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const id = useId();

  const search = useCallback(
    async (q: string, y: string) => {
      setBusy(true);
      setError(null);
      try {
        const n = Number(y);
        const res = await api.matches(detail.id, q.trim() || undefined, y.trim() && Number.isInteger(n) ? n : undefined);
        setResults(res.candidates);
      } catch (err) {
        setError(errorText(err));
      } finally {
        setBusy(false);
      }
    },
    [detail.id],
  );

  // Search for the parsed name straight away.
  useEffect(() => {
    void search(detail.localTitle, detail.localYear ? String(detail.localYear) : "");
  }, [search, detail.localTitle, detail.localYear]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    void search(query, year);
  };

  return (
    <>
      <form className="match-search" onSubmit={submit}>
        <label className="visually-hidden" htmlFor={`${id}-q`}>
          Title
        </label>
        <input
          id={`${id}-q`}
          className="input"
          type="search"
          enterKeyHint="search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          spellCheck={false}
          autoComplete="off"
        />
        <label className="visually-hidden" htmlFor={`${id}-y`}>
          Year
        </label>
        <input
          id={`${id}-y`}
          className="input input-year"
          type="text"
          inputMode="numeric"
          placeholder="Year"
          value={year}
          onChange={(e) => setYear(e.target.value.replace(/\D/g, "").slice(0, 4))}
        />
        <button type="submit" className="btn primary" disabled={busy}>
          <Icon name="search" />
          Search
        </button>
      </form>
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
      <div className="candidates" aria-busy={busy}>
        {results === null ? (
          <p className="dialog-note">Searching…</p>
        ) : results.length === 0 ? (
          <p className="dialog-note">No matches. Try a shorter title or leave out the year.</p>
        ) : (
          <ul role="list" data-nav-group="column">
            {results.map((c, i) => {
              const current = c.providerId === detail.providerId;
              return (
                <li key={c.providerId}>
                  <button type="button" className="candidate" onClick={() => onPick(c)} data-autofocus={i === 0 || undefined}>
                    <span className="candidate-poster">
                      <Art sources={[{ url: c.posterUrl, kind: "poster" }]} name={c.title} kicker={c.year ? String(c.year) : undefined} />
                    </span>
                    <span className="candidate-text">
                      <b>
                        {c.title} {c.year && <span className="muted">({c.year})</span>}
                        {current && <span className="tag">Current</span>}
                      </b>
                      {c.originalTitle && c.originalTitle !== c.title && <span className="muted">{c.originalTitle}</span>}
                      <span className="candidate-overview">{c.overview || "No description."}</span>
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </>
  );
}

function EditName({ detail, onSave }: { detail: TitleDetail; onSave: (title: string, year: number | null) => Promise<void> }) {
  const [title, setTitle] = useState(detail.localTitle);
  const [year, setYear] = useState(detail.localYear ? String(detail.localYear) : "");
  const [error, setError] = useState<string | null>(null);
  const id = useId();

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!title.trim()) return setError("Enter a title.");
    const y = year.trim() ? Number(year) : null;
    if (y !== null && (!Number.isInteger(y) || y < 1870 || y > 2100)) return setError("Enter a year such as 1999, or leave it empty.");
    void onSave(title.trim(), y);
  };

  return (
    <form className="edit-name" onSubmit={submit} noValidate>
      <p className="dialog-note">The name and year Phinema shows and searches for.</p>
      <div className="field-row">
        <label className="field">
          <span className="field-label">Title</span>
          <input className="input" id={`${id}-t`} value={title} onChange={(e) => setTitle(e.target.value)} spellCheck={false} data-autofocus />
        </label>
        <label className="field field-year">
          <span className="field-label">Year</span>
          <input
            className="input"
            inputMode="numeric"
            value={year}
            onChange={(e) => setYear(e.target.value.replace(/\D/g, "").slice(0, 4))}
          />
        </label>
      </div>
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
      <button type="submit" className="btn primary">
        <Icon name="check" />
        Save
      </button>
    </form>
  );
}

// The highest season and episode the server accepts.
const maxSeason = 999;
const maxEpisode = 9999;

function EpisodeOf({
  detail,
  onSave,
}: {
  detail: TitleDetail;
  onSave: (itemId: number, show: Title, season: number, episode: number) => Promise<void>;
}) {
  const { library } = useLibrary();
  // The show itself is listed too, to fix a misnumbered episode in place.
  const shows = (library?.titles ?? []).filter((t) => t.kind === "show").sort((a, b) => a.title.localeCompare(b.title));
  // A show whose name starts the parsed one is the likely home of the file.
  const name = detail.localTitle.toLowerCase();
  const guess =
    shows.find((s) => s.id === detail.id) ??
    shows.find((s) => name.startsWith(s.localTitle.toLowerCase()) || name.startsWith(s.title.toLowerCase())) ??
    shows[0];
  const first = detail.items[0];
  const [itemId, setItemId] = useState(first ? String(first.id) : "");
  const [showId, setShowId] = useState<string | null>(null);
  const [season, setSeason] = useState(first?.season != null ? String(first.season) : "1");
  const [episode, setEpisode] = useState(first?.episode != null ? String(first.episode) : "");
  const [error, setError] = useState<string | null>(null);
  const show = shows.find((s) => String(s.id) === (showId ?? String(guess?.id)));

  if (!show || !first) return <p className="dialog-note">There is no show in the library to add this file to.</p>;

  // Another file that already is this episode is listed next to it; say so.
  const s = Number(season);
  const ep = Number(episode);
  const taken =
    season.trim() !== "" &&
    episode.trim() !== "" &&
    (library?.items ?? []).some(
      (i) => i.titleId === show.id && String(i.id) !== itemId && i.season === s && i.episode != null && i.episode <= ep && ep <= (i.episodeEnd ?? i.episode),
    );

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!season.trim() || !Number.isInteger(s) || s < 0 || s > maxSeason) return setError(`Enter a season from 0 (specials) to ${maxSeason}.`);
    if (!episode.trim() || !Number.isInteger(ep) || ep < 1 || ep > maxEpisode) return setError(`Enter an episode from 1 to ${maxEpisode}.`);
    void onSave(Number(itemId), show, s, ep);
  };
  // A file that already is an episode starts from its numbers.
  const pickFile = (id: string) => {
    const it = detail.items.find((i) => String(i.id) === id);
    setItemId(id);
    if (it?.season != null) setSeason(String(it.season));
    if (it?.episode != null) setEpisode(String(it.episode));
  };
  const digits = (set: (v: string) => void, max: number) => (e: { target: HTMLInputElement }) =>
    set(e.target.value.replace(/\D/g, "").slice(0, String(max).length));

  return (
    <form className="episode-of" onSubmit={submit} noValidate>
      <p className="dialog-note">Add a file to a show in the library as one of its episodes.</p>
      {detail.items.length > 1 && (
        <div className="field">
          <span className="field-label">File</span>
          <Picker label="File" value={itemId} onChange={pickFile} options={detail.items.map((it) => ({ value: String(it.id), label: fileName(it.path) }))} />
        </div>
      )}
      <div className="field">
        <span className="field-label">Show</span>
        <Picker
          label="Show"
          value={String(show.id)}
          onChange={setShowId}
          options={shows.map((s) => ({ value: String(s.id), label: s.year ? `${s.title} (${s.year})` : s.title }))}
        />
      </div>
      {/* One above the other, so Down goes show, season, episode, save. */}
      <label className="field episode-of-number">
        <span className="field-label">Season</span>
        <input className="input" inputMode="numeric" value={season} onChange={digits(setSeason, maxSeason)} />
      </label>
      <label className="field episode-of-number">
        <span className="field-label">Episode</span>
        <input className="input" inputMode="numeric" value={episode} onChange={digits(setEpisode, maxEpisode)} />
      </label>
      {taken && (
        <p className="dialog-note" role="status">
          Another file already is this episode. Both will be listed under it.
        </p>
      )}
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
      <button type="submit" className="btn primary">
        <Icon name="check" />
        Add to show
      </button>
    </form>
  );
}
