import { useState, type CSSProperties } from "react";
import type { Item } from "../api";
import { episodeLabel, titleHue } from "../format";

/** 16:9 frame grab, or a typeset title card when there is none (yet). */
export function Thumbnail({ item }: { item: Item }) {
  // Remember which URL failed so a later ?v= bump gets a fresh attempt.
  const [failedUrl, setFailedUrl] = useState<string | null>(null);
  const url = item.thumbUrl && item.thumbUrl !== failedUrl ? item.thumbUrl : null;

  if (url) {
    return (
      <img
        className="thumb"
        src={url}
        alt=""
        loading="lazy"
        decoding="async"
        onError={() => setFailedUrl(url)}
      />
    );
  }
  return <TitleCard item={item} />;
}

function TitleCard({ item }: { item: Item }) {
  const style = { "--hue": titleHue(item.title) } as CSSProperties;
  const label = episodeLabel(item);
  return (
    <div className="thumb title-card" style={style} aria-hidden="true">
      {label && <span className="title-card-label">{label}</span>}
      <span className="title-card-title">{item.title}</span>
    </div>
  );
}
