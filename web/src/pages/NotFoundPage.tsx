import { href } from "../router";

export function NotFoundPage() {
  return (
    <div className="page narrow">
      <h1 className="page-title">Nothing here</h1>
      <p className="muted">
        That address does not match any screen. <a href={href.library}>Back to the library</a>.
      </p>
    </div>
  );
}
