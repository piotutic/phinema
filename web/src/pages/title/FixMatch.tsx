import { useCallback, useEffect, useId, useState, type FormEvent } from "react";
import { api, errorText, type MatchCandidate, type TitleDetail } from "../../api";
import { Art } from "../../components/Art";
import { Segmented } from "../../components/Controls";
import { Modal } from "../../components/Dialog";
import { Icon } from "../../components/Icons";
import { refreshLibrary } from "../../library";
import { useStatus } from "../../status";
import { toast } from "../../toast";

type Props = {
  detail: TitleDetail;
  onChange: (d: TitleDetail) => void;
  onClose: () => void;
  returnTo: () => HTMLElement | null;
};

/** Pick the right TMDB entry, undo a match, or correct the parsed name. */
export function FixMatchDialog({ detail, onChange, onClose, returnTo }: Props) {
  const status = useStatus();
  const enabled = status?.metadataEnabled ?? true;
  const [picked, setMode] = useState<"find" | "edit">("find");
  // Without a TMDB key there is nothing to search: only the name can change.
  const mode = enabled ? picked : "edit";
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

  return (
    <Modal
      title={enabled ? "Fix match" : "Edit name"}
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
      {enabled && (
        <Segmented
          label="Fix by"
          value={mode}
          onChange={(v) => setMode(v as "find" | "edit")}
          options={[
            { value: "find", label: "Find the match" },
            { value: "edit", label: "Edit name" },
          ]}
        />
      )}
      {mode === "find" ? (
        <FindMatch detail={detail} onPick={(c) => void run(() => api.applyMatch(detail.id, c.providerId), `Matched to ${c.title}`)} />
      ) : (
        <EditName detail={detail} onSave={(title, year) => run(() => api.updateTitle(detail.id, { title, year }), "Saved")} />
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
