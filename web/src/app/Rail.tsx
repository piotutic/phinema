import { href, type Route } from "../shared/nav/router";
import { openAdd, useAddOpen } from "../features/add";
import { Icon, type IconName } from "../shared/ui/Icons";

type Entry = { label: string; icon: IconName; to: string; active: (r: Route) => boolean };

const top: Entry[] = [
  { label: "Home", icon: "home", to: href.home, active: (r) => r.name === "home" },
  { label: "Search", icon: "search", to: href.search(), active: (r) => r.name === "search" },
  { label: "Movies", icon: "film", to: href.browse("movie"), active: (r) => r.name === "browse" && r.kind === "movie" },
  { label: "Shows", icon: "tv", to: href.browse("show"), active: (r) => r.name === "browse" && r.kind === "show" },
  { label: "Activity", icon: "pulse", to: href.activity, active: (r) => r.name === "activity" },
];

const settings: Entry = { label: "Settings", icon: "gear", to: href.settings, active: (r) => r.name === "settings" };

/** The left rail on wide screens; a bottom tab bar on phones (CSS). */
export function Rail({ route }: { route: Route }) {
  const adding = useAddOpen();
  const link = (e: Entry) => (
    <a
      key={e.label}
      href={e.to}
      className="rail-item"
      aria-current={e.active(route) ? "page" : undefined}
      data-nav-id={`rail:${e.label}`}
    >
      <Icon name={e.icon} />
      <span>{e.label}</span>
    </a>
  );
  return (
    <nav className="rail" aria-label="Main" data-nav-group="rail">
      <a className="rail-logo" href={href.home} aria-label="Phinema home" tabIndex={-1}>
        φ
      </a>
      {top.map(link)}
      <div className="rail-grow" />
      <button
        type="button"
        className="rail-item"
        aria-haspopup="dialog"
        aria-expanded={adding}
        onClick={openAdd}
      >
        <Icon name="plus" />
        <span>Add</span>
      </button>
      {link(settings)}
    </nav>
  );
}
