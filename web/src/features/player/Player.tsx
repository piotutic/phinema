import { useCallback, useEffect, useRef, useState, type MouseEvent, type WheelEvent } from "react";
import type { Item } from "../../shared/api/library";
import { previewUrl, type Quality } from "../../shared/api/playback";
import { CopyLink } from "../../shared/ui/CopyLink";
import { Icon } from "../../shared/ui/Icons";
import { episodeCode } from "../../shared/lib/titles";
import { formatClock, formatRate } from "../../shared/lib/format";
import { useLibraryTitle } from "../../shared/api/useLibrary";
import { focusElement } from "../../shared/nav/focus";
import { useBackHandler } from "../../shared/nav/keys";
import { goBack, href, navigate } from "../../shared/nav/router";
import { useStatus } from "../../shared/api/status";
import { useAudioTracks } from "./audioTracks";
import { MenuButton, RoundButton, StatsChip, TimeButton, Volume } from "./controls";
import { downloadedAt, useMediaInfo, useStats, useTitleDetail } from "./data";
import { defaultAudio, qualityChoices } from "./direct";
import { EpisodeList, NextCard, episodeName, neighbours } from "./episodes";
import { useAutoHide, usePlayerKeys, useSurface } from "./input";
import { compatibility, describeError, languageName, modeLabel, sameLanguage, speedLabel } from "./labels";
import { AudioMenu, QualityMenu, SpeedMenu, SubtitleMenu } from "./menus";
import { Panel } from "./Panel";
import { useProgressReports } from "./playback";
import { arrowsSetVolume, canFullscreen, canPip, canSetVolume, coarsePointer, fullscreenElement, inPip, toggleFullscreen, togglePip, type WebkitVideo } from "./platform";
import { useDevicePref, usePlaybackSettings } from "./prefs";
import { SeekBar } from "./SeekBar";
import { useCast, useMediaSession, useWakeLock } from "./session";
import { Shortcuts } from "./Shortcuts";
import { Subtitles, useSubtitleChoice } from "./Subtitles";
import { newTimeline } from "./timeline";
import { useSource } from "./useSource";
import { bufferedAhead, speeds, useVideo } from "./useVideo";

type PanelName = "subtitles" | "audio" | "quality" | "speed" | "episodes" | "keys" | "link";

/** Near the end, the next episode is offered; after it ends it starts this much later. */
const NEAR_END_S = 20;
const NEXT_GRACE_S = 6;

/** The whole player: the video, its controls, menus and everything they need. */
export function Player({ item }: { item: Item }) {
  const root = useRef<HTMLDivElement>(null);
  const videoRef = useRef<HTMLVideoElement>(null);
  const playButton = useRef<HTMLButtonElement>(null);

  const status = useStatus();
  const title = useLibraryTitle(item.titleId);
  const detail = useTitleDetail(item.kind === "episode" ? item.titleId : null);
  const [settings, setSubtitleSize] = usePlaybackSettings();
  const { media, settled: mediaSettled } = useMediaInfo(item.id);
  const stats = useStats(item.id);
  const [timeline] = useState(newTimeline);
  const [v, act] = useVideo(videoRef, timeline, media?.duration ?? 0);
  // Before the source: leaving reports the position before the source lets go of it.
  useProgressReports(videoRef, timeline, item.id);

  // The audio track and quality chosen here, else from the settings.
  const [audioPick, setAudioPick] = useState<number | null>(null);
  const [qualityPick, setQualityPick] = useState<Quality | null>(null);
  useEffect(() => {
    setAudioPick(null);
    setQualityPick(null);
  }, [item.id]);
  const audio = audioPick ?? media?.audio.find((a) => sameLanguage(a.language, settings.audioLanguage))?.index ?? null;
  const quality = qualityPick ?? settings.quality;
  const source = useSource(videoRef, timeline, item, {
    media, mediaSettled, status, settingsReady: settings.ready, audio, quality,
  });
  const { resumedAt, startOver } = source;
  const converting = source.state.target?.kind === "session";
  const conversionOn = status?.conversion === true;

  const subs = useSubtitleChoice(media, settings.subtitleLanguage, videoRef, timeline);
  const nativeAudio = useAudioTracks(videoRef, media?.audio ?? [], settings.audioLanguage);
  const cast = useCast(videoRef);

  const [panel, setPanel] = useState<PanelName | null>(null);
  const [scrub, setScrub] = useState<number | null>(null);
  const [hovering, setHovering] = useState(false);
  const [showRemaining, setShowRemaining] = useDevicePref<boolean>("remaining", false);
  const [showStats, setShowStats] = useDevicePref<boolean>("stats", true);
  const [tryAnyway, setTryAnyway] = useState(false);
  const [silentClosed, setSilentClosed] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const [pip, setPip] = useState(false);

  // What will not play here, from media info and from the element. With
  // conversion on, the source turns all of that into a conversion; only a
  // conversion that fails is left to show.
  const compat = compatibility(media);
  const blocked = !conversionOn && compat.kind === "blocked" && !tryAnyway && v.videoWidth === 0 && !v.error;
  const undecodable = v.error?.code === MediaError.MEDIA_ERR_DECODE || v.error?.code === MediaError.MEDIA_ERR_SRC_NOT_SUPPORTED;
  const recovering = converting || (conversionOn && undecodable);
  const failure = source.state.error
    ? { title: "This video can't be converted", detail: source.state.error }
    : v.error && !recovering
      ? describeError(v.error, media)
      : blocked
        ? { title: "This browser can't play this file", detail: compat.reason }
        : null;
  useEffect(() => {
    if (blocked) videoRef.current?.pause();
  }, [blocked]);

  const keepOpen = v.paused || panel !== null || scrub !== null || hovering || failure !== null;
  const { visible, wake, hide } = useAutoHide(root, keepOpen);

  // Pausing (from anywhere: the lock screen, a headset) brings the controls back.
  useEffect(() => {
    if (v.paused) wake();
  }, [v.paused, wake]);

  // Show the controls and put focus on Play (Enter, or Up/Down on a remote).
  const [focusPlay, setFocusPlay] = useState(0);
  const show = useCallback(
    (focus: boolean) => {
      wake();
      if (focus) setFocusPlay((n) => n + 1);
    },
    [wake],
  );
  useEffect(() => {
    if (focusPlay && visible && playButton.current) focusElement(playButton.current);
  }, [focusPlay, visible]);

  // Short-lived "+30 s" while seeking from the keys or by double tap.
  const [flash, setFlash] = useState<{ text: string; n: number } | null>(null);
  const flashTotal = useRef({ sum: 0, at: 0 });
  const seekBy = useCallback(
    (delta: number) => {
      act.seekBy(delta);
      const now = performance.now();
      const f = flashTotal.current;
      f.sum = now - f.at < 900 ? f.sum + delta : delta;
      f.at = now;
      setFlash({ text: `${f.sum > 0 ? "+" : "−"}${Math.abs(f.sum)} s`, n: now });
    },
    [act],
  );
  useEffect(() => {
    if (!flash) return;
    const t = window.setTimeout(() => setFlash(null), 900);
    return () => window.clearTimeout(t);
  }, [flash]);

  // Episodes.
  const { previous, next } = neighbours(detail, item);
  const goTo = useCallback((target: Item) => navigate(href.play(target.id), { replace: true }), []);
  const playNext = next ? () => goTo(next.item) : null;
  const playPrevious = previous ? () => goTo(previous.item) : null;

  const remaining = v.duration - v.time;
  const [nextDismissed, setNextDismissed] = useState(false);
  const nearEnd = v.duration > 60 && remaining <= NEAR_END_S;
  useEffect(() => {
    if (!nearEnd && !v.ended) setNextDismissed(false);
  }, [nearEnd, v.ended]);
  const offerNext = next !== null && !nextDismissed && (nearEnd || v.ended) && !failure;
  const [endedAt, setEndedAt] = useState<number | null>(null);
  const [clock, setClock] = useState(0);
  useEffect(() => {
    if (!v.ended) {
      setEndedAt(null);
      return;
    }
    setEndedAt(performance.now());
    const t = window.setInterval(() => setClock(performance.now()), 250);
    return () => window.clearInterval(t);
  }, [v.ended]);
  const countdown = !offerNext || !settings.autoplayNext
    ? null
    : endedAt !== null
      ? Math.max(0, NEXT_GRACE_S - Math.floor((Math.max(clock, endedAt) - endedAt) / 1000))
      : Math.ceil(remaining / (v.rate || 1)) + NEXT_GRACE_S;
  useEffect(() => {
    if (countdown === 0 && v.ended && next) goTo(next.item);
  }, [countdown, v.ended, next, goTo]);
  // When it has ended, the card is what Enter should press.
  useEffect(() => {
    if (!v.ended || !offerNext) return;
    const active = document.activeElement;
    if (active === root.current || active === document.body) {
      const btn = root.current?.querySelector<HTMLElement>("[data-next-play]");
      if (btn) focusElement(btn);
    }
  }, [v.ended, offerNext]);

  // Fullscreen and picture-in-picture state.
  useEffect(() => {
    const onFs = () => setFullscreen(Boolean(fullscreenElement()));
    const vid = videoRef.current;
    const onPip = () => vid && setPip(inPip(vid));
    document.addEventListener("fullscreenchange", onFs);
    document.addEventListener("webkitfullscreenchange", onFs);
    vid?.addEventListener("enterpictureinpicture", onPip);
    vid?.addEventListener("leavepictureinpicture", onPip);
    vid?.addEventListener("webkitpresentationmodechanged", onPip);
    return () => {
      document.removeEventListener("fullscreenchange", onFs);
      document.removeEventListener("webkitfullscreenchange", onFs);
      vid?.removeEventListener("enterpictureinpicture", onPip);
      vid?.removeEventListener("leavepictureinpicture", onPip);
      vid?.removeEventListener("webkitpresentationmodechanged", onPip);
    };
  }, []);
  const doFullscreen = useCallback(() => {
    if (root.current && videoRef.current) toggleFullscreen(root.current, videoRef.current as WebkitVideo);
  }, []);

  const togglePanel = (name: PanelName) => setPanel((p) => (p === name ? null : name));
  const closePanel = useCallback(() => setPanel(null), []);
  const surfaceFocus = useCallback(() => root.current, []);

  const skip = settings.skipSeconds;
  const volumeSlider = canSetVolume() && !coarsePointer();
  const leave = useCallback(() => goBack(), []);

  usePlayerKeys({
    visible,
    skip,
    duration: v.duration,
    arrowsSetVolume: arrowsSetVolume(),
    actions: {
      toggle: act.toggle,
      play: act.play,
      pause: act.pause,
      stop: leave,
      seekBy,
      seekTo: act.seekTo,
      volumeBy: (d) => act.setVolume((v.muted ? 0 : v.volume) + d),
      toggleMute: () => act.setMuted(!v.muted),
      toggleFullscreen: doFullscreen,
      toggleSubtitles: subs.toggle,
      speedStep: (dir) => {
        const i = speeds.indexOf(v.rate);
        const nextRate = speeds[Math.max(0, Math.min(speeds.length - 1, (i < 0 ? speeds.indexOf(1) : i) + dir))];
        if (nextRate !== undefined) act.setRate(nextRate);
      },
      next: playNext,
      previous: playPrevious,
      toggleShortcuts: () => togglePanel("keys"),
      show,
    },
  });

  // Back: a menu closes first (it is a dialog), then a scrub is dropped, then
  // the controls hide; only then does Back leave the player.
  useBackHandler(() => {
    if (scrub !== null) {
      setScrub(null);
      return true;
    }
    if (visible && !failure) {
      hide();
      root.current?.focus({ preventScroll: true });
      return true;
    }
    return false;
  });

  const surface = useSurface({
    visible,
    wake,
    hide,
    toggle: act.toggle,
    skip: (dir) => seekBy(dir * skip),
    fullscreen: doFullscreen,
  });

  const showName = title?.title ?? item.title;
  const heading = showName;
  const sub = item.kind === "episode" ? [episodeCode(item).replace(":", " · "), detail ? episodeName(detail, item) : ""].filter(Boolean).join(" · ") : item.year ? String(item.year) : "";
  useEffect(() => {
    document.title = `${heading} · Phinema`;
  }, [heading]);

  useMediaSession(
    videoRef,
    timeline,
    {
      title: item.kind === "episode" && detail ? episodeName(detail, item) : heading,
      subtitle: item.kind === "episode" ? `${showName} · ${episodeCode(item)}` : sub,
      artwork: title?.posterUrl ?? item.thumbUrl,
    },
    { play: act.play, pause: act.pause, seekBy, seekTo: act.seekTo, stop: leave, next: playNext, previous: playPrevious },
    skip,
  );
  useWakeLock(!v.paused && !v.ended);

  // Seek bar previews exist only where the file is downloaded.
  const duration = v.duration;
  const previewInterval = media?.previewInterval ?? 0;
  const preview = (t: number): string | null => {
    if (!status?.media || !previewInterval || duration <= 0) return null;
    return downloadedAt(stats, t / duration) ? previewUrl(item.id, t, previewInterval) : null;
  };

  const loadingShown = useDelayed(v.stalled && !failure && (!v.paused || v.seeking || !v.hasMetadata), 450);
  const waitingForPeers = stats !== null && stats.loaded && stats.peers === 0 && !downloadedAt(stats, duration > 0 ? v.time / duration : 0);
  const session = converting ? source.state.session : null;
  const slowConversion = session?.slow === "conversion";
  const choices = qualityChoices(media);
  const playingAudio = !converting && nativeAudio
    ? media?.audio[nativeAudio.findIndex((t) => t.enabled)]?.index ?? null
    : source.state.target?.kind === "session"
      ? source.state.target.audio ?? defaultAudio(media)?.index ?? null
      : defaultAudio(media)?.index ?? null;
  const selectAudio = !converting && nativeAudio
    ? (index: number) => {
        nativeAudio[media?.audio.findIndex((a) => a.index === index) ?? -1]?.enable();
        setAudioPick(index);
      }
    : conversionOn
      ? setAudioPick
      : null;

  const streamUrl = new URL(item.streamUrl, window.location.href).href;
  const ahead = bufferedAhead(v.buffered, v.time);
  const selectedTrack = subs.tracks.find((t) => t.id === subs.selected);
  const subtitleLabel = selectedTrack ? languageName(selectedTrack.language) || "On" : "Off";
  const isShow = Boolean(detail?.seasons?.length);
  const pipAvailable = videoRef.current ? canPip(videoRef.current as WebkitVideo) : false;
  const fsAvailable = videoRef.current ? canFullscreen(videoRef.current as WebkitVideo) : true;

  // Buttons never take focus from a click, so the keys keep working on the
  // video afterwards; keyboard and remote focus them as usual.
  const keepFocus = (e: MouseEvent) => {
    if (e.target instanceof Element && e.target.closest("button, [role='slider']")) e.preventDefault();
  };
  // Where the menus scroll sideways (phones), a mouse wheel scrolls them too.
  const wheelTools = (e: WheelEvent<HTMLDivElement>) => {
    const el = e.currentTarget;
    if (el.scrollWidth > el.clientWidth && Math.abs(e.deltaY) > Math.abs(e.deltaX)) el.scrollLeft += e.deltaY;
  };

  return (
    <div
      ref={root}
      className={`player${visible ? "" : " idle"}`}
      tabIndex={-1}
      data-autofocus
      onMouseDown={keepFocus}
    >
      <video
        ref={videoRef}
        playsInline
        preload="metadata"
        x-webkit-airplay="allow"
        className={failure ? "failed" : undefined}
      />
      <div className="player-surface" onPointerUp={surface.onPointerUp} onDoubleClick={surface.onDoubleClick} aria-hidden="true" />

      {loadingShown && (
        <div className="player-loading" role="status">
          <span className="spinner" aria-hidden="true" />
          <b>{waitingForPeers ? "Waiting for peers" : slowConversion ? "Converting slower than playback" : source.state.starting ? "Starting conversion" : "Loading"}</b>
          {stats && (
            <small>
              {waitingForPeers
                ? "Nothing to download from yet. It starts as soon as a peer connects."
                : slowConversion
                  ? choices.length > 1 && quality !== choices[choices.length - 1]?.value
                    ? "This computer can't convert it in real time. A lower quality may help."
                    : "This computer can't convert it in real time."
                  : stats.downloadRate > 0
                    ? `${formatRate(stats.downloadRate)} from ${stats.peers} ${stats.peers === 1 ? "peer" : "peers"}`
                    : null}
            </small>
          )}
        </div>
      )}
      {flash && !loadingShown && (
        <div className="player-flash" key={flash.n} aria-hidden="true">
          {flash.text}
        </div>
      )}

      <div className="player-chrome" inert={!visible}>
        <div className="player-shade" aria-hidden="true" />
        <header className="player-top" onPointerEnter={(e) => e.pointerType === "mouse" && setHovering(true)} onPointerLeave={() => setHovering(false)}>
          <RoundButton icon="back" label="Back" onClick={leave} navId="player:back" />
          <div className="player-heading">
            <h1>{heading}</h1>
            {sub && <small>{sub}</small>}
          </div>
          {showStats && <StatsChip stats={stats} ahead={ahead} mode={modeLabel(source.state.target, session)} />}
          <RoundButton icon="pulse" label={showStats ? "Hide stats" : "Show stats"} pressed={showStats} onClick={() => setShowStats(!showStats)} navId="player:stats" />
        </header>

        {!failure && (
          <div className="player-center">
            <RoundButton icon="rewind" label={`Back ${skip} seconds`} onClick={() => seekBy(-skip)} navId="player:rewind" />
            <RoundButton
              big
              icon={v.paused || v.ended ? "play" : "pause"}
              label={v.paused || v.ended ? "Play" : "Pause"}
              onClick={act.toggle}
              navId="player:play"
              buttonRef={playButton}
            />
            <RoundButton icon="forward" label={`Forward ${skip} seconds`} onClick={() => seekBy(skip)} navId="player:forward" />
          </div>
        )}

        <div className="player-bottom" onPointerEnter={(e) => e.pointerType === "mouse" && setHovering(true)} onPointerLeave={() => setHovering(false)}>
          {!failure && (
            <SeekBar
              time={v.time}
              duration={duration}
              buffered={v.buffered}
              downloaded={stats?.ranges ?? []}
              scrub={scrub}
              onScrub={setScrub}
              onCommit={(t) => {
                setScrub(null);
                act.seekTo(t);
              }}
              onActivate={act.toggle}
              step={skip}
              preview={preview}
              hoverPreview={!coarsePointer()}
            />
          )}
          <div className="player-row" data-nav-group="row">
            {!failure && (
              <>
                <RoundButton icon={v.paused || v.ended ? "play" : "pause"} label={v.paused || v.ended ? "Play" : "Pause"} onClick={act.toggle} navId="player:play-small" />
                {playPrevious && <RoundButton icon="previous" label="Previous episode" onClick={playPrevious} navId="player:previous" />}
                {playNext && <RoundButton icon="next" label="Next episode" onClick={playNext} navId="player:next" />}
                <Volume volume={v.volume} muted={v.muted} setVolume={act.setVolume} setMuted={act.setMuted} slider={volumeSlider} />
                <TimeButton time={scrub ?? v.time} duration={duration} remaining={showRemaining} onToggle={() => setShowRemaining(!showRemaining)} />
              </>
            )}
            <span className="player-row-gap" />
            {/* Scrolls sideways where the row is too narrow for all of it; Fullscreen stays outside. */}
            <div className="player-tools" onWheel={wheelTools}>
              {isShow && <MenuButton icon="list" label="Episodes" panel="episodes" expanded={panel === "episodes"} onClick={() => togglePanel("episodes")} />}
              {subs.tracks.length > 0 && !failure && (
                <MenuButton icon="captions" label={`Subtitles, ${subtitleLabel}`} panel="subtitles" expanded={panel === "subtitles"} onClick={() => togglePanel("subtitles")}>
                  {subtitleLabel}
                </MenuButton>
              )}
              {media && media.audio.length > 1 && !failure && (
                <MenuButton icon="audio" label="Audio" panel="audio" expanded={panel === "audio"} onClick={() => togglePanel("audio")} />
              )}
              {conversionOn && choices.length > 1 && !failure && (
                <MenuButton label={`Quality, ${choices.find((o) => o.value === quality)?.label ?? "Original"}`} panel="quality" expanded={panel === "quality"} onClick={() => togglePanel("quality")}>
                  {quality === "original" ? "Original" : quality}
                </MenuButton>
              )}
              {!failure && (
                <MenuButton label={`Speed, ${speedLabel(v.rate)}`} panel="speed" expanded={panel === "speed"} onClick={() => togglePanel("speed")}>
                  {v.rate}×
                </MenuButton>
              )}
              {pipAvailable && !failure && <RoundButton icon="pip" label={pip ? "Exit picture in picture" : "Picture in picture"} pressed={pip} onClick={() => videoRef.current && togglePip(videoRef.current as WebkitVideo)} navId="player:pip" />}
              {cast.available && !failure && <RoundButton icon="cast" label="Play on another screen" onClick={cast.prompt} navId="player:cast" />}
            </div>
            {fsAvailable && <RoundButton icon={fullscreen ? "fullscreenExit" : "fullscreen"} label={fullscreen ? "Exit fullscreen" : "Fullscreen"} onClick={doFullscreen} navId="player:fullscreen" />}
          </div>
        </div>
      </div>

      {offerNext && next && (
        <NextCard
          next={next}
          countdown={countdown}
          onPlay={() => goTo(next.item)}
          onCancel={() => {
            setNextDismissed(true);
            root.current?.focus({ preventScroll: true });
          }}
        />
      )}

      {/* Notes and subtitles stack, so a note never covers a line. */}
      <div className={`player-lower${visible ? " raised" : ""}`}>
      <div className="player-notes" aria-live="polite">
        {resumedAt !== null && !failure && (
          <p className="player-note resume-note">
            Resumed at {formatClock(resumedAt)}
            <span aria-hidden="true"> · </span>
            <button type="button" className="link-button" onClick={startOver}>
              Start over
            </button>
          </p>
        )}
        {compat.kind === "silent" && !conversionOn && !silentClosed && !failure && (
          <p className="player-note warn-note" role="alert">
            <Icon name="alert" />
            <span title={`No sound in this browser. ${compat.reason}`}>
              <b>No sound in this browser.</b> {compat.reason}
            </span>
            <button type="button" className="link-button" onClick={() => setPanel("link")} data-panel-toggle="link">
              Open in another player
            </button>
            <button type="button" className="icon-btn small" aria-label="Dismiss" onClick={() => setSilentClosed(true)}>
              <Icon name="close" />
            </button>
          </p>
        )}
      </div>
      <Subtitles video={videoRef} timeline={timeline} cues={subs.cues} offset={subs.offset} size={settings.subtitleSize} />
      </div>

      {failure && (
        <div className="player-failure" role="alert">
          <Icon name="alert" className="state-icon" />
          <h2>{failure.title}</h2>
          <p>{failure.detail}</p>
          {source.state.error ? (
            <button type="button" className="btn" onClick={source.retry} data-autofocus>
              Try again
            </button>
          ) : (
            <CopyLink url={streamUrl} autoFocus />
          )}
          {compat.kind === "blocked" && !v.error && !source.state.error && (
            <button type="button" className="link-button" onClick={() => { setTryAnyway(true); act.play(); }}>
              Try playing it here anyway
            </button>
          )}
        </div>
      )}

      {panel === "subtitles" && (
        <Panel name="subtitles" title="Subtitles" onClose={closePanel} fallbackFocus={surfaceFocus}>
          <SubtitleMenu
            choice={subs}
            size={settings.subtitleSize}
            setSize={setSubtitleSize}
          />
        </Panel>
      )}
      {panel === "audio" && media && (
        <Panel name="audio" title="Audio" onClose={closePanel} fallbackFocus={surfaceFocus}>
          <AudioMenu audio={media.audio} playing={playingAudio} select={selectAudio} converts={conversionOn} />
        </Panel>
      )}
      {panel === "quality" && (
        <Panel name="quality" title="Quality" onClose={closePanel} fallbackFocus={surfaceFocus}>
          <QualityMenu choices={choices} quality={quality} select={setQualityPick} />
        </Panel>
      )}
      {panel === "speed" && (
        <Panel name="speed" title="Speed" onClose={closePanel} fallbackFocus={surfaceFocus}>
          <SpeedMenu rate={v.rate} setRate={act.setRate} />
        </Panel>
      )}
      {panel === "episodes" && detail && (
        <Panel name="episodes" title={showName} onClose={closePanel} placement="side" fallbackFocus={surfaceFocus}>
          <EpisodeList detail={detail} current={item} playedFraction={duration > 0 ? v.time / duration : 0} onPlay={goTo} />
        </Panel>
      )}
      {panel === "keys" && (
        <Panel name="keys" title="Keyboard shortcuts" onClose={closePanel} placement="center" fallbackFocus={surfaceFocus}>
          <Shortcuts skip={skip} />
        </Panel>
      )}
      {panel === "link" && (
        <Panel name="link" title="Open in another player" onClose={closePanel} placement="center" fallbackFocus={surfaceFocus}>
          <CopyLink url={streamUrl} autoFocus />
        </Panel>
      )}
    </div>
  );
}

/** True once `on` has held for `ms`; a quick blip never shows. */
function useDelayed(on: boolean, ms: number): boolean {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    if (!on) {
      setShown(false);
      return;
    }
    const t = window.setTimeout(() => setShown(true), ms);
    return () => window.clearTimeout(t);
  }, [on, ms]);
  return shown;
}
