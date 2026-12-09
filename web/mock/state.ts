// In-memory library behind the mock API. Shapes come from src/shared/api, so
// the mock cannot drift from the types the UI is written against.

import type {
  CastMember,
  Item,
  Library,
  MatchCandidate,
  MatchState,
  Pending,
  Season,
  Title,
  TitleDetail,
} from "../src/shared/api/library";
import { catalog, type CatalogEntry } from "./catalog.ts";
import type { MediaSource } from "./media.ts";

export type Scenario = "full" | "empty" | "nometa" | "offline";

type MockTitle = {
  id: number;
  kind: "movie" | "show";
  localTitle: string;
  localYear: number | null;
  match: MatchState;
  /** The catalog entry it is matched to, if any. */
  entry: CatalogEntry | null;
  version: number;
};

type MockItem = Omit<Item, "streamUrl" | "thumbUrl" | "title" | "year" | "nextId"> & {
  localTitle: string;
  hasThumb: boolean;
};

const GB = 1024 ** 3;
const MB = 1024 ** 2;
const now = () => Math.floor(Date.now() / 1000);
const hex = (n: number) => n.toString(16).padStart(8, "0").repeat(5);

export class MockState {
  scenario: Scenario;
  titles: MockTitle[] = [];
  items: MockItem[] = [];
  pending: Pending[] = [];
  private nextItem = 1;
  private nextTitle = 1;

  constructor(scenario: Scenario) {
    this.scenario = scenario;
    if (scenario !== "empty") this.seed();
  }

  private addTitle(entryTitle: string, overrides: Partial<MockTitle> = {}): MockTitle {
    const entry = catalog.find((c) => c.title === entryTitle) ?? null;
    const t: MockTitle = {
      id: this.nextTitle++,
      kind: entry?.kind ?? "movie",
      localTitle: entry?.title ?? entryTitle,
      localYear: entry?.year ?? null,
      match: "matched",
      entry,
      version: 1,
      ...overrides,
    };
    this.titles.push(t);
    return t;
  }

  private addItem(t: MockTitle, path: string, size: number, opts: Partial<MockItem> & { ago: number }): MockItem {
    const id = this.nextItem++;
    const { ago, ...rest } = opts;
    const it: MockItem = {
      id,
      infoHash: hex(0x5eed0000 + id),
      fileIndex: 0,
      localTitle: t.localTitle,
      kind: t.kind === "show" ? "episode" : "movie",
      season: null,
      episode: null,
      path,
      size,
      cached: size,
      pinned: false,
      hasThumb: true,
      addedAt: now() - ago,
      progress: null,
      peers: 0,
      titleId: t.id,
      health: "good",
      seeders: null,
      swarmCheckedAt: now() - 120,
      speed: 0,
      ...rest,
    };
    // Unless set by hand: ready once anything is on disk, else a good swarm.
    if (rest.health === undefined) it.health = it.cached > 0 ? "ready" : "good";
    if (rest.seeders === undefined) it.seeders = it.peers;
    this.items.push(it);
    return it;
  }

  private seed() {
    const day = 86400;
    const progress = (f: number, minutes: number, ago: number) => ({
      position: f * minutes * 60,
      duration: minutes * 60,
      updatedAt: now() - ago,
    });
    const movie = (name: string, file: string, size: number, ago: number, extra: Partial<MockItem> = {}) => {
      const t = this.addTitle(name);
      this.addItem(t, file, size, { ago, ...extra });
      return t;
    };

    const bbb = movie("Big Buck Bunny", "Big.Buck.Bunny.2008.1080p.BluRay.x264.mkv", 0.9 * GB, 40 * day);
    this.addItem(bbb, "Big.Buck.Bunny.2008.2160p.60fps.mp4", 3.4 * GB, { ago: 3 * day, cached: 1.2 * GB, peers: 14 });
    const sintel = movie("Sintel", "Sintel.2010.1080p.mkv", 1.2 * GB, 9 * day, { progress: progress(0.41, 15, 3600) });
    // Added and never played: nothing on disk and not loaded.
    // Not checked yet: the trackers have not been asked.
    this.addItem(sintel, "Sintel.2010.2160p.mkv", 4.1 * GB, { ago: 2 * day, cached: 0, health: "unknown", seeders: null, swarmCheckedAt: 0 });
    this.addItem(bbb, "Big.Buck.Bunny.2008.720p.mkv", 0.5 * GB, { ago: 1 * day, cached: 0, seeders: 41 });
    this.addItem(bbb, "Big.Buck.Bunny.2008.1080p.mkv", 1.1 * GB, { ago: 600, cached: 0, peers: 12, swarmCheckedAt: 0 }); // good before any check
    movie("Tears of Steel", "Tears.of.Steel.2012.1080p.webm", 571 * MB, 6 * day, { progress: progress(0.72, 12, 2 * day) });
    // Not on disk, and the swarm is thin or empty.
    movie("Elephants Dream", "Elephants.Dream.2006.720p.mp4", 420 * MB, 30 * day, {
      cached: 0,
      health: "slow",
      seeders: 6,
      speed: 670 * 1024,
    });
    movie("Cosmos Laundromat", "Cosmos.Laundromat.2015.1080p.mp4", 1.4 * GB, 12 * day, {
      progress: progress(0.18, 12, 5 * day),
      pinned: true,
    });
    // Checked, but no tracker answered.
    movie("Spring", "Spring.2019.2160p.mkv", 2.1 * GB, 1 * day, { cached: 0, health: "unknown", seeders: null });
    movie("Charge", "Charge.2022.1080p.mp4", 690 * MB, 600, { cached: 210 * MB, peers: 23 });
    const sprite = movie("Sprite Fright", "Sprite.Fright.2021.1080p.mp4", 980 * MB, 4 * day);
    movie("Agent 327: Operation Barbershop", "Agent.327.Operation.Barbershop.2017.mkv", 410 * MB, 20 * day, {
      cached: 0,
      health: "unavailable",
      seeders: 0,
    });
    const coffee = movie("Coffee Run", "Coffee.Run.2020.1080p.mp4", 180 * MB, 15 * day);
    movie("Nosferatu", "Nosferatu.1922.restored.mkv", 2.6 * GB, 60 * day, { pinned: true });
    movie("The General", "The.General.1926.mkv", 2.2 * GB, 55 * day, { progress: progress(1, 78, 20 * day) });
    movie("His Girl Friday", "His.Girl.Friday.1940.mkv", 2.4 * GB, 50 * day, { cached: 0.6 * GB });
    movie("Night of the Living Dead", "Night.of.the.Living.Dead.1968.mkv", 2.8 * GB, 45 * day, {
      progress: progress(0.55, 96, 3 * day),
    });

    // A title that metadata could not identify; one has a frame grab.
    const lake = this.addTitle("Lake Trip", { match: "none", entry: null, localYear: 2019 });
    this.addItem(lake, "lake trip 2019/GOPR0412.MP4", 3.9 * GB, { ago: 2 * day });
    const glass = this.addTitle("glass half final v2", { match: "none", entry: null, localYear: null });
    this.addItem(glass, "glass half final v2.mov", 260 * MB, { ago: 70 * day, hasThumb: false });

    const pioneer = this.addTitle("Pioneer One");
    const s1 = [1, 2, 3, 4].map((e) =>
      this.addItem(pioneer, `Pioneer.One.S01E0${e}.720p.mkv`, 350 * MB + e * 7 * MB, {
        ago: 8 * day - e,
        season: 1,
        episode: e,
        fileIndex: e - 1,
      }),
    );
    for (const it of s1) it.infoHash = hex(0x9100);
    const [e1, e2, e3] = s1;
    if (e1) e1.progress = progress(1, 35, 4 * day);
    if (e2) e2.progress = progress(0.98, 36, 4 * day - 3000);
    if (e3) e3.progress = progress(0.41, 36, 1800);
    const s2e1 = this.addItem(pioneer, "Pioneer.One.S02E01.720p.mkv", 380 * MB, {
      ago: 3600 * 5,
      season: 2,
      episode: 1,
      cached: 40 * MB,
      peers: 6,
    });
    s2e1.infoHash = hex(0x9200);

    // One torrent holding two titles, complete and shared now and then.
    for (const [i, [t, file]] of ([[sprite, "Sprite.Fright.2021.2160p.mp4"], [coffee, "Coffee.Run.2020.2160p.mp4"]] as const).entries()) {
      const it = this.addItem(t, `Blender.Open.Movies/${file}`, (i + 1) * 1.1 * GB, { ago: 6 * day, fileIndex: i, peers: 5 });
      it.infoHash = hex(0x9300);
    }

    const cam = this.addTitle("Caminandes");
    [1, 2, 3].forEach((e) =>
      this.addItem(cam, `Caminandes ${e}.mp4`, 60 * MB * e, { ago: 25 * day, season: 1, episode: e, fileIndex: e - 1 }),
    );

    // An invented show no metadata knows, with a double episode.
    const harbor = this.addTitle("Harbor Lights", { kind: "show", match: "none", entry: null, localYear: 2021 });
    const harborFiles = [
      this.addItem(harbor, "Harbor.Lights.S01E01E02.mkv", 520 * MB, { ago: 10 * day, season: 1, episode: 1, episodeEnd: 2 }),
      this.addItem(harbor, "Harbor.Lights.S01E03.mkv", 270 * MB, { ago: 10 * day, season: 1, episode: 3, fileIndex: 1 }),
    ];
    for (const it of harborFiles) it.infoHash = hex(0x9400);

    this.pending.push({ infoHash: hex(0x77ab), name: "Wing.It.2023.1080p.WEB", peers: 3, addedAt: now() - 40 });
  }

  /** Called on every library read: data trickles in like a real swarm. */
  tick() {
    for (const it of this.items) {
      if (it.cached < it.size && it.peers > 0) {
        it.cached = Math.min(it.size, it.cached + Math.round(it.size * 0.004));
        it.peers = Math.max(1, it.peers + (Math.random() < 0.5 ? -1 : 1));
      }
    }
  }

  get metadataOn(): boolean {
    return this.scenario !== "nometa";
  }

  private shown(t: MockTitle): CatalogEntry | null {
    return this.metadataOn && t.match !== "unmatched" && t.match !== "pending" ? t.entry : null;
  }

  title(t: MockTitle): Title {
    const e = this.shown(t);
    const items = this.items.filter((i) => i.titleId === t.id);
    const base = `/api/titles/${t.id}/`;
    const out: Title = {
      id: t.id,
      kind: t.kind,
      title: e?.title ?? t.localTitle,
      year: e?.year ?? t.localYear,
      localTitle: t.localTitle,
      localYear: t.localYear,
      overview: e?.overview ?? "",
      runtime: e?.runtime ?? null,
      genres: e?.genres ?? [],
      rating: e?.rating ?? null,
      posterUrl: e ? `${base}poster?v=p${e.providerId}x${t.version}` : null,
      backdropUrl: e ? `${base}backdrop?v=b${e.providerId}x${t.version}` : null,
      match: this.metadataOn ? t.match : "pending",
      provider: e ? "tmdb" : "",
      providerId: e?.providerId ?? null,
      itemCount: items.length,
      addedAt: Math.max(0, ...items.map((i) => i.addedAt)),
    };
    if (t.kind === "show") {
      const seasons = this.seasons(t);
      out.seasonCount = seasons.length;
      out.episodeCount = seasons.reduce((n, s) => n + s.episodes.length, 0);
      out.availableEpisodeCount = seasons.reduce((n, s) => n + s.episodes.filter((x) => x.itemIds.length).length, 0);
    }
    return out;
  }

  item(it: MockItem): Item {
    const t = this.titles.find((x) => x.id === it.titleId);
    const e = t ? this.shown(t) : null;
    const { localTitle, hasThumb, ...rest } = it;
    return {
      ...rest,
      title: e?.title ?? localTitle,
      year: e?.year ?? t?.localYear ?? null,
      thumbUrl: hasThumb ? `/api/items/${it.id}/thumb?v=${it.addedAt}` : null,
      streamUrl: `/stream/${it.infoHash}/${it.fileIndex}`,
      nextId: this.nextEpisode(it)?.id ?? null,
    };
  }

  /** The next episode of the same show that has a file. */
  private nextEpisode(it: MockItem): MockItem | undefined {
    if (it.season == null || it.episode == null) return undefined;
    const order = (x: MockItem) => (x.season ?? 0) * 1000 + (x.episode ?? 0);
    return this.items
      .filter((x) => x.titleId === it.titleId && x.season != null && x.episode != null && order(x) > order(it))
      .sort((a, b) => order(a) - order(b))[0];
  }

  /** What the player endpoints need to know of an item. */
  mediaSource(it: MockItem): MediaSource {
    const t = this.titles.find((x) => x.id === it.titleId);
    const e = t ? this.shown(t) : null;
    const runtime = it.season != null ? e?.seasons?.[it.season - 1]?.[(it.episode ?? 1) - 1]?.runtime : e?.runtime;
    return {
      id: it.id,
      path: it.path,
      size: it.size,
      cached: it.cached,
      peers: it.peers,
      infoHash: it.infoHash,
      name: e?.title ?? it.localTitle,
      duration: it.progress?.duration ?? (runtime ? runtime * 60 : 600),
    };
  }

  private seasons(t: MockTitle): Season[] {
    const e = this.shown(t);
    const files = this.items.filter((i) => i.titleId === t.id && i.season != null && i.episode != null);
    const map = new Map<string, Season["episodes"][number] & { season: number }>();
    e?.seasons?.forEach((eps, si) =>
      eps.forEach((ep, ei) => {
        const season = si + 1;
        const episode = ei + 1;
        map.set(`${season}/${episode}`, {
          season,
          episode,
          name: ep.name,
          overview: ep.overview,
          airDate: `${e.year + si}-0${(ei % 9) + 1}-1${ei % 9}`,
          runtime: ep.runtime,
          stillUrl: `/api/titles/${t.id}/seasons/${season}/episodes/${episode}/still?v=s${t.version}`,
          itemIds: [],
        });
      }),
    );
    for (const f of files) {
      const first = f.episode ?? 0;
      // A file of several episodes is listed under each of them, as on the server.
      for (let n = first; n <= Math.max(first, f.episodeEnd ?? first); n++) {
        const key = `${f.season}/${n}`;
        const ep = map.get(key) ?? {
          season: f.season ?? 0,
          episode: n,
          name: "",
          overview: "",
          airDate: null,
          runtime: null,
          stillUrl: null,
          itemIds: [],
        };
        ep.itemIds.push(f.id);
        map.set(key, ep);
      }
    }
    const out: Season[] = [];
    for (const ep of [...map.values()].sort((a, b) => a.season - b.season || a.episode - b.episode)) {
      const { season, ...rest } = ep;
      let s = out.at(-1);
      if (!s || s.season !== season) {
        s = { season, episodes: [] };
        out.push(s);
      }
      s.episodes.push(rest);
    }
    return out;
  }

  detail(t: MockTitle): TitleDetail {
    const e = this.shown(t);
    const cast: CastMember[] = (e?.cast ?? []).map(([name, character], i) => ({
      name,
      character,
      photoUrl: i % 4 === 3 ? null : `/api/titles/${t.id}/cast/${i}/photo?v=c${t.version}`,
    }));
    const out: TitleDetail = {
      ...this.title(t),
      cast,
      items: this.items.filter((i) => i.titleId === t.id).map((i) => this.item(i)),
    };
    if (t.kind === "show") out.seasons = this.seasons(t);
    return out;
  }

  library(): Library {
    this.tick();
    return {
      items: this.items.map((i) => this.item(i)),
      pending: this.pending,
      titles: this.titles.filter((t) => this.items.some((i) => i.titleId === t.id)).map((t) => this.title(t)),
    };
  }

  findTitle(id: number) {
    return this.titles.find((t) => t.id === id);
  }

  findItem(id: number) {
    return this.items.find((i) => i.id === id);
  }

  candidates(t: MockTitle, query: string, year: number | undefined): MatchCandidate[] {
    const q = (query || t.localTitle).toLowerCase();
    const words = q.split(/\W+/).filter((w) => w.length > 2);
    return catalog
      .filter((c) => c.kind === t.kind || words.length === 0)
      .map((c) => {
        const name = c.title.toLowerCase();
        const score = name === q ? 10 : name.includes(q) ? 6 : words.filter((w) => name.includes(w)).length;
        return { c, score: score + (year && c.year === year ? 2 : 0) };
      })
      .filter((x) => x.score > 0)
      .sort((a, b) => b.score - a.score)
      .slice(0, 6)
      .map(({ c }) => ({
        providerId: c.providerId,
        title: c.title,
        originalTitle: c.title,
        year: c.year,
        overview: c.overview,
        posterUrl: c.providerId % 5 === 4 ? null : `/api/titles/${t.id}/matches/${c.providerId}/poster`,
      }));
  }

  /** Simulates a background lookup: pending now, settled a moment later. */
  relookup(t: MockTitle) {
    t.match = "pending";
    setTimeout(() => {
      const name = t.localTitle.toLowerCase();
      const entry = catalog.find((c) => c.kind === t.kind && c.title.toLowerCase() === name) ?? null;
      t.entry = entry ?? t.entry;
      t.match = entry || t.entry ? "matched" : "none";
      t.version++;
    }, 1500);
  }

  addPending(name: string) {
    const infoHash = hex(Math.floor(Math.random() * 0xffffffff));
    this.pending.push({ infoHash, name, peers: 0, addedAt: now() });
    return infoHash;
  }
}
