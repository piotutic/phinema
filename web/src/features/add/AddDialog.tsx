import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { errorText } from "../../shared/api/client";
import { api } from "../../shared/api/library";
import { refreshLibrary } from "../../shared/api/useLibrary";
import { href, navigate } from "../../shared/nav/router";
import { toast } from "../../shared/ui/toast";
import { closeAdd } from "./addOpen";
import { Modal } from "../../shared/ui/Dialog";
import { Icon } from "../../shared/ui/Icons";

const isTorrentFile = (f: File) =>
  f.name.toLowerCase().endsWith(".torrent") || f.type === "application/x-bittorrent";

/** Adds dropped or picked .torrent files; resolves to how many, or why not. */
async function addTorrentFiles(files: File[]): Promise<{ added: number } | { error: string }> {
  const torrents = files.filter(isTorrentFile);
  if (torrents.length === 0) return { error: "Only .torrent files can be added." };
  try {
    for (const f of torrents) await api.addTorrentFile(f);
  } catch (err) {
    return { error: errorText(err) };
  }
  void refreshLibrary();
  return { added: torrents.length };
}

function added(n: number) {
  closeAdd();
  toast(n === 1 ? "Added. Fetching its details." : `Added ${n} torrents.`);
  navigate(href.activity);
}

/** Paste a magnet link or pick .torrent files. Files can also be dropped anywhere. */
export function AddDialog() {
  const [magnet, setMagnet] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const id = useId();

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const value = magnet.trim();
    if (!value) return setError("Paste a magnet link first.");
    if (!value.toLowerCase().startsWith("magnet:?")) return setError("A magnet link starts with “magnet:?”.");
    setBusy(true);
    setError(null);
    try {
      await api.addMagnet(value);
      void refreshLibrary();
      added(1);
    } catch (err) {
      setError(errorText(err));
      setBusy(false);
    }
  };

  const pick = async (files: FileList | null) => {
    const list = Array.from(files ?? []);
    if (list.length === 0) return;
    setBusy(true);
    const result = await addTorrentFiles(list);
    setBusy(false);
    if ("error" in result) setError(result.error);
    else added(result.added);
  };

  return (
    <Modal title="Add a torrent" onClose={closeAdd}>
      <form className="add-form" onSubmit={submit} noValidate>
        <label className="field-label" id={`${id}-label`} htmlFor={`${id}-magnet`}>
          Magnet link
        </label>
        <div className="add-row">
          <input
            id={`${id}-magnet`}
            className="input"
            type="text"
            inputMode="url"
            enterKeyHint="go"
            placeholder="magnet:?xt=urn:btih:…"
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            value={magnet}
            onChange={(e) => {
              setMagnet(e.target.value);
              setError(null);
            }}
            aria-labelledby={`${id}-label`}            aria-invalid={error ? true : undefined}
            aria-describedby={error ? `${id}-error` : undefined}
            data-autofocus
          />
          <button className="btn primary" type="submit" disabled={busy}>
            {busy ? "Adding…" : "Add"}
          </button>
        </div>
        <p id={`${id}-error`} className="form-error" role="alert">
          {error}
        </p>
      </form>
      <div className="add-or">
        <span>or</span>
      </div>
      <button type="button" className="btn add-file" disabled={busy} onClick={() => fileRef.current?.click()}>
        <Icon name="upload" />
        Choose .torrent files
      </button>
      <p className="hint add-hint">You can also drop .torrent files anywhere in Phinema.</p>
      <input
        ref={fileRef}
        type="file"
        accept=".torrent,application/x-bittorrent"
        multiple
        hidden
        onChange={(e) => {
          void pick(e.target.files);
          e.target.value = "";
        }}
      />
    </Modal>
  );
}

/** Drop .torrent files anywhere: a full-window target appears while dragging. */
export function DropTarget() {
  const [over, setOver] = useState(false);
  useEffect(() => {
    let depth = 0;
    const hasFiles = (e: DragEvent) => e.dataTransfer?.types.includes("Files") ?? false;
    const enter = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      depth++;
      setOver(true);
    };
    const leave = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      depth = Math.max(0, depth - 1);
      if (depth === 0) setOver(false);
    };
    const dragOver = (e: DragEvent) => {
      if (hasFiles(e)) e.preventDefault();
    };
    const drop = (e: DragEvent) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      depth = 0;
      setOver(false);
      const files = Array.from(e.dataTransfer?.files ?? []);
      void addTorrentFiles(files).then((result) => {
        if ("error" in result) toast(result.error, "error");
        else added(result.added);
      });
    };
    window.addEventListener("dragenter", enter);
    window.addEventListener("dragleave", leave);
    window.addEventListener("dragover", dragOver);
    window.addEventListener("drop", drop);
    return () => {
      window.removeEventListener("dragenter", enter);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("dragover", dragOver);
      window.removeEventListener("drop", drop);
    };
  }, []);
  if (!over) return null;
  return (
    <div className="drop-target" aria-hidden="true">
      <div>
        <Icon name="upload" />
        <p>Drop to add</p>
      </div>
    </div>
  );
}
