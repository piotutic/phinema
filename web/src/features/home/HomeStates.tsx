import { href } from "../../shared/nav/router";
import { openAdd } from "../add";
import { Icon } from "../../shared/ui/Icons";
import { plural } from "../../shared/lib/format";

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
