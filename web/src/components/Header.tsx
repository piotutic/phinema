import { href } from "../router";
import { GearIcon, PlusIcon } from "./Icons";

type Props = {
  addOpen: boolean;
  onToggleAdd: () => void;
  /** The empty library shows the add form inline, so the header hides its toggle. */
  showAdd: boolean;
};

export function Header({ addOpen, onToggleAdd, showAdd }: Props) {
  return (
    <header className="site-header">
      <a className="wordmark" href={href.library} aria-label="Phinema, library">
        <span className="wordmark-phi">Phi</span>nema
      </a>
      <nav className="header-actions" aria-label="Main">
        {showAdd && (
          <button
            type="button"
            className={addOpen ? "button primary active" : "button primary"}
            aria-expanded={addOpen}
            aria-controls="add-panel"
            onClick={onToggleAdd}
          >
            <PlusIcon size={16} />
            <span>Add</span>
          </button>
        )}
        <a className="icon-button" href={href.settings} aria-label="Settings" title="Settings">
          <GearIcon />
        </a>
      </nav>
    </header>
  );
}
