// Generated stand-ins for posters, backdrops, stills, cast photos and frame
// thumbnails. Pure SVG gradients and shapes: no artwork, no photographs.

function hash(text: string): number {
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return h >>> 0;
}

function esc(text: string): string {
  return text.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c] ?? c);
}

/** Splits a title into lines of roughly `width` characters. */
function wrap(text: string, width: number): string[] {
  const lines: string[] = [];
  let line = "";
  for (const word of text.split(/\s+/)) {
    if (line && (line + " " + word).length > width) {
      lines.push(line);
      line = word;
    } else {
      line = line ? `${line} ${word}` : word;
    }
  }
  if (line) lines.push(line);
  return lines.slice(0, 4);
}

function palette(seed: string) {
  const h = hash(seed);
  const a = h % 360;
  return { a, b: (a + 40 + ((h >> 9) % 60)) % 360, c: (a + 200) % 360, n: h };
}

function svg(w: number, h: number, body: string): string {
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${w} ${h}" width="${w}" height="${h}">${body}</svg>`;
}

function scenery(w: number, h: number, seed: string): string {
  const p = palette(seed);
  const sunX = (w * (0.25 + ((p.n >> 3) % 50) / 100)).toFixed(0);
  const sunY = (h * (0.2 + ((p.n >> 7) % 25) / 100)).toFixed(0);
  const ridge = (offset: number, amp: number) => {
    let d = `M0 ${h}`;
    for (let x = 0; x <= w; x += w / 8) {
      const y = h * offset - Math.abs(Math.sin((x / w) * 6 + (p.n % 7) + offset * 9)) * h * amp;
      d += ` L${x.toFixed(0)} ${y.toFixed(0)}`;
    }
    return `${d} L${w} ${h} Z`;
  };
  return `
    <defs>
      <radialGradient id="g1" cx="25%" cy="10%" r="90%"><stop offset="0" stop-color="hsl(${p.a} 72% 52%)"/><stop offset=".6" stop-color="hsl(${p.a} 60% 24%)" stop-opacity=".6"/><stop offset="1" stop-color="hsl(${p.a} 60% 10%)" stop-opacity="0"/></radialGradient>
      <radialGradient id="g2" cx="95%" cy="100%" r="80%"><stop offset="0" stop-color="hsl(${p.b} 64% 34%)"/><stop offset="1" stop-color="hsl(${p.b} 60% 12%)" stop-opacity="0"/></radialGradient>
      <radialGradient id="sun"><stop offset="0" stop-color="hsl(${(p.a + 30) % 360} 95% 80%)"/><stop offset=".35" stop-color="hsl(${(p.a + 30) % 360} 90% 65%)" stop-opacity=".5"/><stop offset="1" stop-color="hsl(${p.a} 90% 60%)" stop-opacity="0"/></radialGradient>
    </defs>
    <rect width="${w}" height="${h}" fill="hsl(${(p.a + 20) % 360} 40% 9%)"/>
    <rect width="${w}" height="${h}" fill="url(#g1)"/>
    <rect width="${w}" height="${h}" fill="url(#g2)"/>
    <circle cx="${sunX}" cy="${sunY}" r="${(Math.min(w, h) * 0.35).toFixed(0)}" fill="url(#sun)"/>
    <path d="${ridge(0.72, 0.12)}" fill="hsl(${p.c} 30% 14%)" opacity=".7"/>
    <path d="${ridge(0.86, 0.1)}" fill="hsl(${p.c} 34% 8%)"/>`;
}

export function poster(title: string, year: number | null): string {
  const lines = wrap(title.toUpperCase(), 11);
  const longest = Math.max(...lines.map((l) => l.length));
  // Bold capitals run about 0.66 em wide; keep the longest line inside 330 px.
  const size = Math.min(lines.length > 2 ? 46 : 58, Math.floor(330 / (longest * 0.66)));
  const top = 600 - 60 - lines.length * size * 1.02;
  const text = lines
    .map((l, i) => `<text x="34" y="${(top + (i + 1) * size).toFixed(0)}" font-size="${size}">${esc(l)}</text>`)
    .join("");
  // The year sits just above the title, not in a top corner: the app draws a
  // health signal at top left and a "Series" badge at top right of a poster.
  return svg(
    400,
    600,
    `${scenery(400, 600, title)}
    <rect y="330" width="400" height="270" fill="url(#fade)"/>
    <defs><linearGradient id="fade" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-opacity="0"/><stop offset="1" stop-opacity=".75"/></linearGradient></defs>
    <g font-family="system-ui, sans-serif" font-weight="800" fill="#fff" letter-spacing="-1">${text}</g>
    ${year ? `<text x="36" y="${(top - 6).toFixed(0)}" font-family="system-ui, sans-serif" font-weight="700" font-size="20" fill="#fff" opacity=".75" letter-spacing="3">${year}</text>` : ""}`,
  );
}

export function backdrop(seed: string): string {
  return svg(1280, 720, scenery(1280, 720, seed + "/backdrop"));
}

export function still(seed: string): string {
  return svg(640, 360, scenery(640, 360, seed));
}

export function photo(seed: string): string {
  const p = palette(seed);
  return svg(
    300,
    450,
    `<defs><linearGradient id="bg" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="hsl(${p.a} 45% 42%)"/><stop offset="1" stop-color="hsl(${p.b} 40% 16%)"/></linearGradient></defs>
    <rect width="300" height="450" fill="url(#bg)"/>
    <circle cx="150" cy="180" r="70" fill="hsl(${p.c} 25% 78%)" opacity=".35"/>
    <path d="M40 450 C50 320 250 320 260 450 Z" fill="hsl(${p.c} 25% 78%)" opacity=".3"/>`,
  );
}
