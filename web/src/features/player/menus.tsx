// The control row's menus: subtitles, audio, quality and speed.

import type { AudioStream, Quality, SubtitleTrack } from "../../shared/api/playback";
import { audioDetail, audioLabel, codecName, speedLabel, subtitleLabel } from "./labels";
import { Option } from "./Panel";
import { subtitleSizes, type SubtitleSize } from "./prefs";
import type { SubtitleChoice } from "./Subtitles";
import { speeds } from "./useVideo";

type SubtitleMenuProps = {
  choice: SubtitleChoice;
  size: SubtitleSize;
  setSize: (s: SubtitleSize) => void;
};

const OFFSET_STEP = 0.25;

export function SubtitleMenu({ choice, size, setSize }: SubtitleMenuProps) {
  const { tracks, selected, select, offset, setOffset } = choice;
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
            note={
              selected === t.id && choice.loading
                ? choice.queued
                  ? "Waiting for other subtitles to finish loading…"
                  : "Loading subtitles…"
                : noteFor(t)
            }
          />
        ))}
      </div>
      {selected && choice.failed && <p className="panel-note warn">These subtitles could not be loaded.</p>}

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
  if (!t.ready) return "This track can't be loaded yet";
  return undefined;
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
