import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";

// Phinema: near-black with a warm amber accent, system fonts only.
//
// All CSS loads here, in this order, which is the cascade's: rules of equal
// specificity rely on it (a feature's rules come after the shared ones they
// refine). A feature's styles come in through its index.css.
import "./base.css";
import "../shared/ui/controls.css";
import "./shell.css";
import "../shared/ui/toasts.css";
import "../shared/ui/states.css";
import "../shared/ui/cards.css";
import "../features/home/index.css";
import "./pages.css";
import "../features/browse/index.css";
import "../features/search/index.css";
import "../features/activity/index.css";
import "../features/title/index.css";
import "../features/settings/index.css";
import "../shared/ui/dialogs.css";
import "../features/add/index.css";
import "../features/player/index.css";

const root = document.getElementById("root");
if (!root) throw new Error("missing #root");

createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
