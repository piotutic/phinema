import { useId, useRef, useState, type DragEvent, type FormEvent } from "react";
import { api, errorText } from "../api";
import { refreshLibrary } from "../library";
import { FileIcon } from "./Icons";

type Props = {
  /** Called after a torrent was accepted by the server. */
  onAdded?: () => void;
  autoFocus?: boolean;
};

function isTorrentFile(f: File) {
  return f.name.toLowerCase().endsWith(".torrent") || f.type === "application/x-bittorrent";
}

/** Paste a magnet link, or pick / drop .torrent files. */
export function AddTorrent({ onAdded, autoFocus }: Props) {
  const [magnet, setMagnet] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [dragging, setDragging] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  const id = useId();
  const inputId = `${id}-magnet`;
  const errorId = `${id}-error`;
  const hintId = `${id}-hint`;

  const run = async (task: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await task();
      void refreshLibrary();
      onAdded?.();
      return true;
    } catch (err) {
      setError(errorText(err));
      return false;
    } finally {
      setBusy(false);
    }
  };

  const submitMagnet = async (e: FormEvent) => {
    e.preventDefault();
    const value = magnet.trim();
    if (!value) {
      setError("Paste a magnet link first.");
      return;
    }
    if (!value.toLowerCase().startsWith("magnet:?")) {
      setError("That does not look like a magnet link (it should start with “magnet:?”).");
      return;
    }
    if (await run(() => api.addMagnet(value))) setMagnet("");
  };

  const addFiles = (files: FileList | null) => {
    const list = Array.from(files ?? []);
    if (list.length === 0) return;
    const torrents = list.filter(isTorrentFile);
    if (torrents.length === 0) {
      setError("Only .torrent files can be added.");
      return;
    }
    void run(async () => {
      for (const f of torrents) await api.addTorrentFile(f);
    });
  };

  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    setDragging(false);
    addFiles(e.dataTransfer.files);
  };

  return (
    <div
      className={dragging ? "add dragging" : "add"}
      onDragOver={(e) => {
        if (!e.dataTransfer.types.includes("Files")) return;
        e.preventDefault();
        setDragging(true);
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false);
      }}
      onDrop={onDrop}
    >
      <form className="add-form" onSubmit={submitMagnet}>
        <label className="visually-hidden" htmlFor={inputId}>
          Magnet link
        </label>
        <input
          id={inputId}
          type="text"
          inputMode="url"
          placeholder="Paste a magnet link"
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          value={magnet}
          onChange={(e) => setMagnet(e.target.value)}
          autoFocus={autoFocus}
          aria-describedby={`${errorId} ${hintId}`}
          aria-invalid={error ? true : undefined}
        />
        <button className="button primary" type="submit" disabled={busy}>
          {busy ? "Adding…" : "Add"}
        </button>
        <button
          className="button"
          type="button"
          disabled={busy}
          onClick={() => fileRef.current?.click()}
        >
          <FileIcon size={16} />
          <span>.torrent file</span>
        </button>
        <input
          ref={fileRef}
          type="file"
          accept=".torrent,application/x-bittorrent"
          multiple
          hidden
          onChange={(e) => {
            addFiles(e.target.files);
            e.target.value = "";
          }}
        />
      </form>
      <p id={hintId} className="hint">
        {dragging ? "Drop to add." : "You can also drop .torrent files here."}
      </p>
      <p id={errorId} className="form-error" role="alert" aria-live="assertive">
        {error}
      </p>
    </div>
  );
}
