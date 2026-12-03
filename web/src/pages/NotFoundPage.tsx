import { Icon } from "../components/Icons";
import { href } from "../shared/nav/router";

export function NotFoundPage() {
  return (
    <div className="state">
      <Icon name="search" className="state-icon" />
      <h1>Nothing here</h1>
      <p>This page does not exist.</p>
      <div className="actions">
        <a className="btn primary" href={href.home} data-autofocus>
          <Icon name="home" />
          Go home
        </a>
      </div>
    </div>
  );
}
