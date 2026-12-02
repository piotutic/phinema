import { useEffect, useState } from "react";
import { api } from "./api";
import { AddTorrent } from "./components/AddTorrent";
import { Header } from "./components/Header";
import { useLibrary } from "./library";
import { LibraryPage } from "./pages/LibraryPage";
import { NotFoundPage } from "./pages/NotFoundPage";
import { PlayerPage } from "./pages/PlayerPage";
import { SettingsPage } from "./pages/SettingsPage";
import { href, navigate, useRoute, type Route } from "./router";

export function App() {
  const route = useRoute();
  const [addOpen, setAddOpen] = useState(false);
  const { library } = useLibrary();
  const [offline, setOffline] = useState(false);
  const libraryEmpty =
    library !== null && library.items.length === 0 && library.pending.length === 0;
  const inlineAdd = route.name === "library" && libraryEmpty;

  useEffect(() => {
    document.title = titleFor(route);
    window.scrollTo(0, 0);
  }, [route]);

  useEffect(() => {
    api
      .status()
      .then((s) => setOffline(s.offline))
      .catch(() => {});
  }, []);

  const onAdded = () => {
    setAddOpen(false);
    if (route.name !== "library") navigate(href.library);
  };

  return (
    <>
      {/* A button, not an anchor: "#main" would be read as a route. */}
      <button
        type="button"
        className="skip-link"
        onClick={() => document.getElementById("main")?.focus()}
      >
        Skip to content
      </button>
      <Header
        addOpen={addOpen}
        onToggleAdd={() => setAddOpen((o) => !o)}
        showAdd={!inlineAdd}
      />
      {addOpen && !inlineAdd && (
        <section id="add-panel" className="add-panel" aria-label="Add a torrent">
          <AddTorrent autoFocus onAdded={onAdded} />
        </section>
      )}
      {offline && (
        <p className="offline-note" role="status">
          <strong>Offline development mode.</strong> DHT and trackers are switched off, so only a
          local test seeder can connect. Other torrents will stay at "Fetching metadata".
        </p>
      )}
      <main id="main" tabIndex={-1}>
        <Screen route={route} />
      </main>
    </>
  );
}

function Screen({ route }: { route: Route }) {
  switch (route.name) {
    case "library":
      return <LibraryPage />;
    case "play":
      // Keyed so switching items gives a fresh player and progress state.
      return <PlayerPage key={route.id} id={route.id} />;
    case "settings":
      return <SettingsPage />;
    case "notFound":
      return <NotFoundPage />;
  }
}

function titleFor(route: Route): string {
  switch (route.name) {
    case "settings":
      return "Settings · Phinema";
    case "notFound":
      return "Not found · Phinema";
    default:
      return "Phinema";
  }
}
