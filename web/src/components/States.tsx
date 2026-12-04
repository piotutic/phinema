import { refreshLibrary } from "../shared/api/useLibrary";
import { href } from "../shared/nav/router";
import { openAdd } from "../ui";
import { Icon } from "./Icons";
import { plural } from "../shared/lib/format";

/** First run: nothing added yet (or only torrents still fetching details). */
export function EmptyLibrary({ pending }: { pending: number }) {
  return (
    <div className="state state-hero">
      <div className="state-glow" aria-hidden="true" />
      <div className="state-mark" aria-hidden="true">
        φ
      </div>
      <h1>{pending ? "Almost there" : "Your library is empty"}</h1>
      <p>
        {pending
          ? `Fetching details for ${plural(pending, "torrent")}. Titles appear here as soon as they arrive.`
          : "Add a magnet link or a .torrent file to start watching."}
      </p>
      <div className="actions">
        <button type="button" className="btn primary" onClick={openAdd} data-autofocus>
          <Icon name="plus" />
          Add a torrent
        </button>
        {pending > 0 && (
          <a className="btn" href={href.activity}>
            <Icon name="pulse" />
            View activity
          </a>
        )}
      </div>
    </div>
  );
}

/** The API could not be reached before anything loaded. */
export function ErrorState({ message }: { message: string }) {
  return (
    <div className="state" role="alert">
      <Icon name="alert" className="state-icon" />
      <h1>Can’t reach Phinema</h1>
      <p>{message} It may be restarting; this page retries on its own.</p>
      <div className="actions">
        <button type="button" className="btn primary" onClick={() => void refreshLibrary()} data-autofocus>
          <Icon name="refresh" />
          Try again
        </button>
      </div>
    </div>
  );
}

export function HomeSkeleton() {
  return (
    <div className="home" aria-busy="true" aria-label="Loading">
      <div className="hero">
        <div className="skel skel-line" style={{ width: "6rem" }} />
        <div className="skel skel-title" />
        <div className="skel skel-line" style={{ width: "16rem" }} />
        <div className="skel skel-line" style={{ width: "28rem", marginTop: "1.4rem" }} />
        <div className="skel skel-line" style={{ width: "24rem" }} />
      </div>
      <div className="home-rows">
        {[0, 1].map((r) => (
          <div className="row" key={r}>
            <div className="skel skel-line row-skel-title" />
            <div className="strip">
              {Array.from({ length: 8 }, (_, i) => (
                <div key={i} className="card card-poster skel" />
              ))}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

export function GridSkeleton({ count = 12 }: { count?: number }) {
  return (
    <div className="grid" aria-busy="true" aria-label="Loading">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className="card card-poster skel" />
      ))}
    </div>
  );
}
