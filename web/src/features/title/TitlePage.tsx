import { useEffect, useMemo, useRef, useState } from "react";
import { ApiError, errorText } from "../../shared/api/client";
import { api, type Item, type TitleDetail } from "../../shared/api/library";
import { Backdrop } from "../../shared/ui/Art";
import { CopyLink } from "../../shared/ui/CopyLink";
import { MenuDialog, Modal, type MenuItem } from "../../shared/ui/Dialog";
import { HealthSignal } from "../../shared/ui/Health";
import { signalTone } from "../../shared/lib/health";
import { Icon } from "../../shared/ui/Icons";
import { ErrorState } from "../../shared/ui/States";
import { episodeCode, playTarget } from "../../shared/lib/titles";
import { formatRuntime, plural, resolutionOf } from "../../shared/lib/format";
import { refreshLibrary, replaceItem, useLibrary } from "../../shared/api/useLibrary";
import { href } from "../../shared/nav/router";
import { useStatus } from "../../shared/api/status";
import { toast } from "../../shared/ui/toast";
import { Episodes } from "./Episodes";
import { Cast, Facts, Versions } from "./Extras";
import { FixMatchDialog } from "./FixMatch";
import { RemoveDialog } from "./RemoveDialog";

type DialogName = "menu" | "fix" | "remove" | "link" | null;

/** A movie or show: what it is, what to play, and what you can do with it. */
export function TitlePage({ id }: { id: number }) {
  const { library } = useLibrary();
  const summary = library?.titles.find((t) => t.id === id);
  const [detail, setDetail] = useState<TitleDetail | null>(null);
  const [error, setError] = useState<{ text: string; gone: boolean } | null>(null);

  // Fetch again whenever the library says the title itself changed.
  const version = summary
    ? [summary.match, summary.title, summary.year, summary.posterUrl, summary.itemCount, summary.availableEpisodeCount].join("|")
    : "";
  useEffect(() => {
    let cancelled = false;
    api
      .title(id)
      .then((d) => {
        if (cancelled) return;
        setDetail(d);
        setError(null);
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        setError({ text: errorText(err), gone: err instanceof ApiError && err.message === "not found" });
      });
    return () => {
      cancelled = true;
    };
  }, [id, version]);

  useEffect(() => {
    if (detail) document.title = `${detail.title} · Phinema`;
  }, [detail]);

  if (!detail) {
    if (error?.gone) return <Gone />;
    if (error) return <ErrorState message={error.text} />;
    return <DetailSkeleton />;
  }
  // Live data (progress, cache, kept) comes from the library poll.
  const live = library?.items.filter((i) => i.titleId === id);
  const items = live && live.length > 0 ? live : detail.items;
  return <Detail detail={detail} items={items} onChange={setDetail} />;
}

function Detail({ detail, items, onChange }: { detail: TitleDetail; items: Item[]; onChange: (d: TitleDetail) => void }) {
  const [dialog, setDialog] = useState<DialogName>(null);
  const status = useStatus();
  // Without a TMDB key nothing is ever looked up; say so instead of "looking up".
  const metadataOff = status !== null && !status.metadataEnabled;
  const moreRef = useRef<HTMLButtonElement>(null);
  const target = playTarget(detail, items);
  const byId = useMemo(() => new Map(items.map((i) => [i.id, i])), [items]);
  const kept = items.length > 0 && items.every((i) => i.pinned);
  const show = detail.kind === "show";
  const res = target ? resolutionOf(target.item.path) : null;
  const close = () => setDialog(null);
  const returnTo = () => moreRef.current;

  const toggleKeep = async () => {
    try {
      for (const it of items) if (it.pinned === kept) replaceItem(await api.updateItem(it.id, { pinned: !kept }));
      toast(kept ? "No longer kept" : "Kept: stays in the cache");
    } catch (err) {
      toast(errorText(err), "error");
    }
  };

  const refresh = () => {
    close();
    api
      .refreshTitle(detail.id)
      .then((d) => {
        onChange(d);
        void refreshLibrary();
        toast("Looking up details again");
      })
      .catch((err: unknown) => toast(errorText(err), "error"));
  };
  const menu: MenuItem[] = [
    { label: metadataOff ? "Edit name" : "Fix match", icon: "edit", onSelect: () => setDialog("fix") },
  ];
  if (!metadataOff) menu.push({ label: "Refresh details", icon: "refresh", onSelect: refresh });
  if (target) menu.push({ label: "Copy stream link", icon: "link", onSelect: () => setDialog("link") });
  menu.push({ label: "Remove", icon: "trash", danger: true, onSelect: () => setDialog("remove") });

  const meta: string[] = [];
  if (detail.year) meta.push(String(detail.year));
  if (show && detail.seasonCount) meta.push(plural(detail.seasonCount, "season"));
  if (show && detail.episodeCount) {
    const have = detail.availableEpisodeCount ?? 0;
    meta.push(have < detail.episodeCount ? `${have} of ${detail.episodeCount} episodes` : plural(detail.episodeCount, "episode"));
  }
  if (!show && detail.runtime) meta.push(formatRuntime(detail.runtime));
  if (detail.genres.length) meta.push(detail.genres.slice(0, 3).join(" · "));

  return (
    <div className="detail">
      <Backdrop
        // A video frame blown up to full screen looks blurry: without a real
        // backdrop the title's generated art fills the page instead.
        urls={[detail.backdropUrl]}
        name={detail.title}
        className="detail-backdrop"
      />
      <div className={show ? "detail-top with-episodes" : "detail-top"}>
        <div className="detail-info">
          <div className="eyebrow">{show ? "Series" : "Film"}</div>
          <h1 className="detail-title">{detail.title}</h1>
          <div className="meta">
            {meta.map((m) => (
              <span key={m}>{m}</span>
            ))}
            {detail.rating != null && (
              <span>
                <span className="star" aria-hidden="true">
                  ★
                </span>{" "}
                <span className="visually-hidden">Rated </span>
                {detail.rating.toFixed(1)}
              </span>
            )}
            {res && <span className="tag">{res === "2160p" ? "4K" : "HD"}</span>}
            <HealthSignal tone={target ? signalTone(target.item) : null} />
          </div>
          {detail.overview ? (
            <p className="synopsis">{detail.overview}</p>
          ) : (
            <MatchNote detail={detail} metadataOff={metadataOff} onFix={() => setDialog("fix")} />
          )}
          <div className="actions">
            {target && (
              <a className="btn primary" href={href.play(target.item.id)} data-autofocus data-nav-id="detail:play">
                <Icon name="play" />
                {target.label}
              </a>
            )}
            <button type="button" className="btn" aria-pressed={kept} onClick={() => void toggleKeep()} data-nav-id="detail:keep">
              <Icon name={kept ? "pinned" : "pin"} />
              {kept ? "Kept" : "Keep"}
            </button>
            <button
              ref={moreRef}
              type="button"
              className="btn icon"
              aria-label="More actions"
              aria-haspopup="dialog"
              onClick={() => setDialog("menu")}
              data-nav-id="detail:more"
            >
              <Icon name="dots" />
            </button>
          </div>
        </div>
        {show && detail.seasons && detail.seasons.length > 0 && (
          <Episodes
            key={detail.id}
            titleName={detail.title}
            seasons={detail.seasons}
            items={byId}
            initialSeason={target?.item.season ?? undefined}
          />
        )}
      </div>

      {!show && items.length > 1 && <Versions items={items} />}
      {detail.cast.length > 0 && <Cast cast={detail.cast} titleName={detail.title} />}
      <Facts detail={detail} items={items} metadataOff={metadataOff} />

      {dialog === "menu" && <MenuDialog title={detail.title} onClose={close} items={menu} />}
      {dialog === "fix" && <FixMatchDialog detail={detail} onChange={onChange} onClose={close} returnTo={returnTo} />}
      {dialog === "remove" && (
        <RemoveDialog title={detail} items={items} current={target?.item} onClose={close} returnTo={returnTo} />
      )}
      {dialog === "link" && target && (
        <Modal title="Stream link" onClose={close} returnTo={returnTo}>
          <p className="dialog-note">
            {show && episodeCode(target.item) ? `${episodeCode(target.item)} · ` : ""}
            {target.item.path}
          </p>
          <CopyLink url={new URL(target.item.streamUrl, window.location.href).href} autoFocus />
        </Modal>
      )}
    </div>
  );
}

/** Shown in place of a synopsis when metadata has none. */
function MatchNote({ detail, metadataOff, onFix }: { detail: TitleDetail; metadataOff: boolean; onFix: () => void }) {
  if (metadataOff) {
    return (
      <p className="synopsis muted">
        No description yet. <a className="link-btn" href={href.settings}>Add a TMDB key</a> for posters and descriptions.
      </p>
    );
  }
  const text: Partial<Record<TitleDetail["match"], string>> = {
    pending: "Looking up details…",
    none: "No details found for this title.",
    failed: "Looking up details failed.",
    unmatched: "Unmatched. Showing the name from the file.",
  };
  const line = text[detail.match];
  if (!line) return null;
  return (
    <p className="synopsis muted">
      {line}{" "}
      {detail.match !== "pending" && (
        <button type="button" className="link-btn" onClick={onFix}>
          Fix match
        </button>
      )}
    </p>
  );
}

function DetailSkeleton() {
  return (
    <div className="detail" aria-busy="true" aria-label="Loading">
      <div className="detail-top">
        <div className="detail-info">
          <div className="skel skel-line" style={{ width: "5rem" }} />
          <div className="skel skel-title" />
          <div className="skel skel-line" style={{ width: "18rem" }} />
          <div className="skel skel-line" style={{ width: "30rem", marginTop: "1.4rem" }} />
          <div className="skel skel-line" style={{ width: "26rem" }} />
        </div>
      </div>
    </div>
  );
}

function Gone() {
  return (
    <div className="state">
      <Icon name="film" className="state-icon" />
      <h1>This title is gone</h1>
      <p>It was removed from the library.</p>
      <div className="actions">
        <a className="btn primary" href={href.home} data-autofocus>
          <Icon name="home" />
          Go home
        </a>
      </div>
    </div>
  );
}
