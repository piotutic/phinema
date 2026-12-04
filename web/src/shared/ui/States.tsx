import { refreshLibrary } from "../api/useLibrary";
import { Icon } from "./Icons";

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

export function GridSkeleton({ count = 12 }: { count?: number }) {
  return (
    <div className="grid" aria-busy="true" aria-label="Loading">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className="card card-poster skel" />
      ))}
    </div>
  );
}
