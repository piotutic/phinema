// The control row's menus: subtitles, audio, quality and speed.

import { useState } from "react";
import { errorText, type AudioStream, type Extraction, type Quality, type SubtitleTrack } from "../api";
import { Icon } from "../components/Icons";
import { formatSize } from "../format";
import { audioDetail, audioLabel, codecName, speedLabel, subtitleLabel } from "./labels";
import { Option } from "./Panel";
import { subtitleSizes, type SubtitleSize } from "./prefs";
import type { SubtitleChoice } from "./Subtitles";
import { speeds } from "./useVideo";

type SubtitleMenuProps = {
  choice: SubtitleChoice;
  extraction: Extraction | null;
  prepare: () => Promise<void>;
  fileSize: number;
  size: SubtitleSize;
  setSize: (s: SubtitleSize) => void;
};

const OFFSET_STEP = 0.25;

export function SubtitleMenu({ choice, extraction, prepare, fileSize, size, setSize }: SubtitleMenuProps) {
  const { tracks, selected, select, offset, setOffset } = choice;
  const waiting = tracks.filter((t) => t.source === "embedded" && t.kind === "text" && !t.ready);
  return (
    <>
      <div role="radiogroup" aria-label="Subtitle track" className="panel-list" data-nav-group="column">
        <Option checked={selected === null} onSelect={() => select(null)} label="Off" />
        {tracks.map((t) => (
          <Option
            key={t.id}
            checked={selected === t.id}
            onSelect={() => select(t.id)}
            label={<TrackName track={t} all={tracks} />}
            detail={t.source === "file" ? "Subtitle file" : `Embedded · ${codecName(t.codec)}`}
            disabled={!t.ready || !t.supported}
            note={noteFor(t)}
          />
        ))}
      </div>
      {selected && choice.loading && <p className="panel-note">Loading subtitles…</p>}
      {selected && choice.failed && <p className="panel-note warn">These subtitles could not be loaded.</p>}

      {waiting.length > 0 && <Prepare extraction={extraction} prepare={prepare} fileSize={fileSize} />}

      <div className="panel-section">
        <h3>Size</h3>
        <div className="panel-pills" role="radiogroup" aria-label="Subtitle size" data-nav-group="row" data-nav-wall>
          {subtitleSizes.map((o) => (
            <button key={o.value} type="button" role="radio" aria-checked={size === o.value} className="pill" onClick={() => setSize(o.value)}>
              {o.label}
            </button>
          ))}
        </div>
      </div>
      <div className="panel-section">
        <h3 id="sub-sync">Sync</h3>
        <div className="panel-pills" role="group" aria-labelledby="sub-sync" data-nav-group="row" data-nav-wall>
          <button type="button" className="pill" onClick={() => setOffset(round(offset - OFFSET_STEP))} aria-label="Show subtitles earlier">
            Earlier
          </button>
          <output className="panel-value" aria-live="polite">
            {offset === 0 ? "In sync" : `${offset > 0 ? "+" : "−"}${Math.abs(offset).toFixed(2)} s`}
          </output>
          <button type="button" className="pill" onClick={() => setOffset(round(offset + OFFSET_STEP))} aria-label="Show subtitles later">
            Later
          </button>
          {offset !== 0 && (
            <button type="button" className="pill" onClick={() => setOffset(0)}>
              Reset
            </button>
          )}
        </div>
      </div>
    </>
  );
}

const round = (n: number) => Math.round(n * 100) / 100;

function TrackName({ track, all }: { track: SubtitleTrack; all: SubtitleTrack[] }) {
  return (
    <>
      {subtitleLabel(track, all)}
      {track.forced && <span className="tag">Forced</span>}
      {track.hearingImpaired && (
        <span className="tag" title="For the deaf and hard of hearing">
          SDH
        </span>
      )}
    </>
  );
}

function noteFor(t: SubtitleTrack): string | undefined {
  if (t.kind === "image") return `Picture subtitles (${codecName(t.codec)}) can't be shown here`;
  if (!t.supported) return "This subtitle format can't be shown here";
  if (!t.ready) return "Prepare subtitles to use this track";
  return undefined;
}

/** Embedded text subtitles have to be read out of the whole file first. */
function Prepare({ extraction, prepare, fileSize }: { extraction: Extraction | null; prepare: () => Promise<void>; fileSize: number }) {
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const state = extraction?.state ?? "none";
  if (state === "running") {
    const pct = Math.round((extraction?.progress ?? 0) * 100);
    return (
      <div className="panel-section">
        <p className="panel-note">Preparing subtitles. Downloading the file: {pct}%</p>
        <div className="meter" role="progressbar" aria-label="Preparing subtitles" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct}>
          <span style={{ width: `${pct}%` }} />
        </div>
      </div>
    );
  }
  const start = async () => {
    setBusy(true);
    setError(null);
    try {
      await prepare();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="panel-section">
      <button type="button" className="btn small" onClick={start} disabled={busy}>
        <Icon name="file" />
        {state === "failed" ? "Try preparing again" : "Prepare subtitles"}
      </button>
      <p className="panel-note">
        Embedded subtitles are read from the whole file, so this downloads all of it ({formatSize(fileSize)}).
      </p>
      {(error ?? extraction?.error) && <p className="panel-note warn">{error ?? extraction?.error}</p>}
    </div>
  );
}

type AudioMenuProps = {
  audio: AudioStream[];
  /** The stream index playing. */
  playing: number | null;
  /** Switches tracks; null when this browser cannot. */
  select: ((index: number) => void) | null;
  /** Without conversion, tracks the browser cannot play are marked. */
  converts: boolean;
};

export function AudioMenu({ audio, playing, select, converts }: AudioMenuProps) {
  return (
    <>
      <div role="radiogroup" aria-label="Audio track" className="panel-list" data-nav-group="column">
        {audio.map((a, i) => (
          <Option
            key={a.index}
            checked={a.index === playing}
            onSelect={() => select?.(a.index)}
            label={
              <>
                {audioLabel(a, i + 1)}
                {!converts && a.direct.verdict === "no" && <span className="tag tag-warn">No sound here</span>}
              </>
            }
            detail={audioDetail(a)}
            disabled={!select}
          />
        ))}
      </div>
      {!select && audio.length > 1 && <p className="panel-note">This browser plays the file's default track.</p>}
    </>
  );
}

type QualityMenuProps = {
  choices: { value: Quality; label: string }[];
  quality: Quality;
  select: (q: Quality) => void;
};

export function QualityMenu({ choices, quality, select }: QualityMenuProps) {
  return (
    <>
      <div role="radiogroup" aria-label="Quality" className="panel-list" data-nav-group="column">
        {choices.map((o) => (
          <Option
            key={o.value}
            checked={quality === o.value}
            onSelect={() => select(o.value)}
            label={o.label}
            detail={o.value === "original" ? "As the file is" : "Converted, for slower networks"}
          />
        ))}
      </div>
    </>
  );
}

export function SpeedMenu({ rate, setRate }: { rate: number; setRate: (r: number) => void }) {
  return (
    <div role="radiogroup" aria-label="Playback speed" className="panel-list" data-nav-group="column">
      {speeds.map((s) => (
        <Option key={s} checked={rate === s} onSelect={() => setRate(s)} label={speedLabel(s)} />
      ))}
    </div>
  );
}
