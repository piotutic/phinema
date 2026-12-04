import { useState, type CSSProperties } from "react";

export type ArtSource = { url: string | null | undefined; kind: "poster" | "frame" };

type Props = {
  /** Tried in order; a source that fails to load is skipped. */
  sources: ArtSource[];
  /** Names the generated art and sets its colours. */
  name: string;
  /** Small line above the name on generated art (a year, "S1:E3"). */
  kicker?: string;
  /** Draw the name over images that do not carry one (frames, backdrops). */
  label?: boolean;
  className?: string;
};

/**
 * An image from Phinema's API, or, when there is none, art generated from
 * the title: a gradient in the title's own hue with the name set in type.
 */
export function Art({ sources, name, kicker, label = true, className = "" }: Props) {
  const [failed, setFailed] = useState<string[]>([]);
  const [loaded, setLoaded] = useState<string | null>(null);
  const source = sources.find((s): s is { url: string; kind: ArtSource["kind"] } => Boolean(s.url) && !failed.includes(s.url ?? ""));
  const style = { "--h": titleHue(name) } as CSSProperties;

  if (source) {
    // The title's gradient holds the place until the image fades in.
    return (
      <div className={`art art-image ${className}`} style={style}>
        <img
          key={source.url}
          className={loaded === source.url ? "loaded" : undefined}
          src={source.url}
          alt=""
          loading="lazy"
          decoding="async"
          onLoad={() => setLoaded(source.url)}
          onError={() => setFailed((f) => [...f, source.url])}
        />
        {label && source.kind === "frame" && <ArtLabel name={name} kicker={kicker} />}
      </div>
    );
  }
  return (
    <div className={`art art-generated ${className}`} style={style} aria-hidden="true">
      {label && <ArtLabel name={name} kicker={kicker} />}
    </div>
  );
}

function ArtLabel({ name, kicker }: { name: string; kicker?: string }) {
  return (
    <div className="art-label" aria-hidden="true">
      {kicker && <span className="art-kicker">{kicker}</span>}
      <span className="art-name">{name}</span>
    </div>
  );
}

/** A full-bleed backdrop: the image, a frame, or a large generated gradient. */
export function Backdrop({ urls, name, className = "" }: { urls: (string | null | undefined)[]; name: string; className?: string }) {
  const [failed, setFailed] = useState<string[]>([]);
  const url = urls.find((u): u is string => Boolean(u) && !failed.includes(u ?? ""));
  const style = { "--h": titleHue(name) } as CSSProperties;
  return (
    <div className={`backdrop ${className}`} style={style} aria-hidden="true">
      {url ? (
        <img key={url} src={url} alt="" decoding="async" onError={() => setFailed((f) => [...f, url])} />
      ) : (
        <div className="backdrop-generated" />
      )}
    </div>
  );
}

/** Stable hue (0-359) for a title, used to tint generated art. */
export function titleHue(title: string): number {
  // FNV-1a: tiny, deterministic, and spreads similar titles apart.
  let h = 0x811c9dc5;
  for (let i = 0; i < title.length; i++) {
    h ^= title.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return (h >>> 0) % 360;
}
