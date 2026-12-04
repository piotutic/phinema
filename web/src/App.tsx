import { useEffect, useLayoutEffect } from "react";
import { AddDialog, DropTarget } from "./components/AddDialog";
import { Icon } from "./components/Icons";
import { Rail } from "./components/Rail";
import { useLibrary } from "./shared/api/useLibrary";
import { restoreFocus } from "./shared/nav/focus";
import { installRemote } from "./shared/nav/keys";
import { ActivityPage } from "./pages/ActivityPage";
import { BrowsePage } from "./pages/BrowsePage";
import { HomePage } from "./pages/HomePage";
import { NotFoundPage } from "./pages/NotFoundPage";
import { PlayerPage } from "./pages/PlayerPage";
import { SearchPage } from "./pages/SearchPage";
import { SettingsPage } from "./pages/SettingsPage";
import { TitlePage } from "./pages/TitlePage";
import { entryKey, useLocation, type Route } from "./shared/nav/router";
import { useStatus } from "./shared/api/status";
import { useToasts } from "./toast";
import { useAddOpen } from "./ui";

export function App() {
  const { route, hash, depth } = useLocation();
  const adding = useAddOpen();
  const fullBleed = route.name === "play";

  useEffect(installRemote, []);

  // Each page starts at its top, then focus goes where you left it (Back) or
  // to the page's first control.
  useLayoutEffect(() => {
    document.title = titleFor(route);
    window.scrollTo(0, 0);
  }, [route]);
  useEffect(() => restoreFocus(entryKey(hash, depth)), [hash, depth]);

  return (
    <div className={fullBleed ? "shell shell-bare" : "shell"}>
      {!fullBleed && <Rail route={route} />}
      <main id="main" tabIndex={-1}>
        <Screen route={route} />
      </main>
      {!fullBleed && <Notices />}
      {adding && <AddDialog />}
      <DropTarget />
      <Toasts />
    </div>
  );
}

function Screen({ route }: { route: Route }) {
  switch (route.name) {
    case "home":
      return <HomePage />;
    case "search":
      return <SearchPage query={route.q} />;
    case "browse":
      return <BrowsePage key={route.kind} kind={route.kind} sort={route.sort} genre={route.genre} />;
    case "activity":
      return <ActivityPage />;
    case "settings":
      return <SettingsPage />;
    case "title":
      return <TitlePage key={route.id} id={route.id} />;
    case "play":
      // Keyed so switching items gives a fresh player and progress state.
      return <PlayerPage key={route.id} id={route.id} />;
    case "notFound":
      return <NotFoundPage />;
  }
}

/** The server cannot be reached, runs in offline development mode, or has a library problem. */
function Notices() {
  const { library, error } = useLibrary();
  const status = useStatus();
  return (
    <div className="notices" aria-live="polite">
      {error && library && (
        <p className="notice notice-error" role="status">
          <Icon name="alert" />
          Can’t reach Phinema. Retrying…
        </p>
      )}
      {status?.offline && (
        <p className="notice" title="DHT and trackers are off, so only a local seeder can connect.">
          <span className="notice-dot" aria-hidden="true" />
          Offline mode · local peers only
        </p>
      )}
      {status?.libraryNotice && (
        <p className="notice notice-error" role="status">
          <Icon name="alert" />
          {status.libraryNotice}
        </p>
      )}
    </div>
  );
}

function Toasts() {
  const toasts = useToasts();
  return (
    <div className="toasts" role="status" aria-live="polite">
      {toasts.map((t) => (
        <p key={t.id} className={t.kind === "error" ? "toast toast-error" : "toast"}>
          <Icon name={t.kind === "error" ? "alert" : "check"} />
          {t.text}
        </p>
      ))}
    </div>
  );
}

function titleFor(route: Route): string {
  const names: Partial<Record<Route["name"], string>> = {
    search: "Search",
    activity: "Activity",
    settings: "Settings",
    notFound: "Not found",
  };
  if (route.name === "browse") return `${route.kind === "movie" ? "Movies" : "Shows"} · Phinema`;
  const name = names[route.name];
  return name ? `${name} · Phinema` : "Phinema";
}
