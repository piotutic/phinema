# Architecture

How Phinema is put together, the rules that keep it that way, and what still
has to move. This file is the source of truth: when code and this file
disagree, one of them is wrong. `internal/arch/arch_test.go` and
`web/scripts/check-imports.mjs` check what a program can check. Where the
code breaks a rule today, the rule names the backlog step that fixes it.

## Principles

- **Deep modules.** A small interface hiding a lot, like `settings` behind
  `Get`, `Watch` and `Update`. Judge a change by what callers must now know.
- **Information hiding.** SQL, ffmpeg arguments, the torrent library and
  TMDB's URLs each live in one module and leak through no type or error.
- **One owner per concept.** Others ask the owner and copy none of its rules.
- **Dependencies point one way**, down the import table. No cycles.
- **Define errors out of existence.** `store.AddItems` skips files it has,
  `null` in a settings update means "the default", closing twice is harmless.
- **No pass-through layers.** Call the owner, or make the layer do real work.
- **A new exported name needs a reason.** Unexported is the default.

## Backend

### Modules

**settings** owns configuration: the declarations in `schema.go`, environment
parsing, validation, saved values, change notification. Interface: `Get`,
`Watch`, and `Snapshot`/`Update` for the API. It persists through its own
`Store` interface, which `store.Store` satisfies.

**store** owns the SQLite database: schema, migrations, every SQL statement,
behind typed methods on `Store`. No other package writes SQL.

**engine** owns the BitTorrent client: storage, rate limits, peers.
Interface: `AddMagnet`, `AddTorrentFile`, `WaitMeta`, `Open`/`OpenCached`,
`Stats`, `FileRanges`, `Purge`. Exception today: `Client()` (B7).

**media** owns ffprobe and ffmpeg: arguments, timeouts and process limits
(`Tools`), `Parse`, `DirectPlay`, `PlanConversion`, `Sidecars`, `Extract`
(live subtitle extraction) and `ReadCues`. Rule: no
other package builds an ffmpeg command line. Exception today:
`library.makeThumb` (B2).

**metadata** owns matching titles to TMDB and their images: the TMDB client
(rate limit, retries, what may be fetched), scoring, the background worker,
the image files. Interface: `Service` and `Normalize`.

**convert** owns HLS conversion sessions: folders, pacing against the
player, reaping, the concurrency limit. Interface: `Manager`. It reads items
through its `Source` interface, which `library` implements.

**library** owns the catalogue: torrents and files, how files become titles,
progress, thumbnails, cache eviction, media info, subtitles and previews. It
alone ties `store`, `engine`, `media` and `metadata` together.

**server** is the HTTP layer: routes, JSON shapes, the stream endpoint, the
host and origin guard, the embedded UI. Rule: a handler turns the request
into a call to the owning module and the result into JSON. Exceptions today:
title and media handlers that decide things themselves (B5, B6).

**testutil** holds test torrents, seeders and a fake TMDB. **cmd/phinema**
wires every module; rule: it is the only package that knows them all
(exception today: `server` imports all seven others, B3-B6). **cmd/devseed**
seeds a local file for offline development.

### Import table

The law for non-test files anywhere in the module, enforced by
`internal/arch/arch_test.go`. A package outside `internal/` and `cmd/` (such
as `web`) needs a row once it imports a module package. Changing the table is
an architecture decision: say why in the commit.

| Package | May import |
|---|---|
| `settings`, `store`, `engine` | nothing internal |
| `media` | `engine` (until B1) |
| `metadata` | `settings`, `store` |
| `convert` | `media`, `settings` |
| `library` | `engine`, `media`, `metadata`, `settings`, `store` |
| `server` | `convert`, `engine`, `library`, `media`, `metadata`, `settings`, `store` (target: `convert`, `library`, `metadata`, `settings`) |
| `testutil` | `engine` |
| `cmd/phinema` | all of the above except `testutil`, and `web` |
| `cmd/devseed` | `engine` |

Rules the table does not show:

- `server` stays thin: no business rules, SQL, ffmpeg or torrent knowledge.
  A decision about titles, items or media belongs in the module.
- `store` types stay inside the modules that own the concept (`library`,
  `metadata`) and do not reach `server`. Exception today: `server/titles.go`
  (B5).
- `testutil` is imported from `_test.go` files only.
- A module that needs another it may not import declares a small interface
  (`settings.Store`, `convert.Source`); `cmd/phinema` passes the implementation.

## Web

### Target layout

```
web/src/
  app/              main.tsx, App.tsx (shell, route -> screen), Rail, NotFound, global CSS
  features/<name>/  home, browse, search, title, activity, settings, player, add
    index.ts        the feature's only public surface
    <name>.css      its styles, beside the code that uses them
  shared/
    api/            server calls and types, one file per domain, and the polls
    ui/             components used by more than one feature, with their CSS
    nav/            router (href, navigate, goBack), focus, spatial navigation, keys
    lib/            formatting and pure helpers
```

### Rules

- Outside a feature, import it only through its `index.ts`.
- Features import `shared/*` and other features' `index.ts`, never `app/`.
- `shared/` never imports a feature, `app/` or the legacy layout. What a
  shared component needs from a feature comes in as a prop.
- Code used by one feature lives in it; it moves to `shared/` when a second
  feature needs it.
- Nothing new at the top of `web/src` or in the legacy folders.
- The URL helpers live in `shared/nav/router.ts` because every feature
  links; `app/App.tsx` only maps routes to screens.

`pnpm check` enforces these for `app/`, `features/` and `shared/`, fails on a
relative import that names no file, and holds the legacy layout to
`web/scripts/import-baseline.txt`.

## Changing the baseline or a budget

`arch_test.go` caps each internal package's exported names: package-level
constants, variables, types and functions, and methods of exported types
(not struct fields or interface methods). Budgets and the web baseline
shrink as the backlog lands: drop fixed lines (`pnpm check --prune`) and
lower budgets in the commit that narrows. A baseline line may be added, or a
budget raised, only when the proper fix is a named backlog step that has not
landed yet, and the commit message names the step and the reason. B3-B6 move
work into `library`: they raise its budget while `server` loses imports and
other budgets fall. `pnpm check --write` regenerates the whole baseline, for
the maintainer after merging branches that moved code; it is never a way to
make a failure go away.

The budgets were re-measured once, after the fix lanes merged, because those
lanes added interface other packages use (`library` 59 to 70, `store` 51 to
57, `media` 44 to 50, `metadata` 44 to 46). From then on the rule above
applies to every raise.

## Conventions

- **Names.** Go: packages are short nouns for what they own, files are named
  after their concept (`titles.go`), services are `New(Options)` with
  `Start`/`Close`. TypeScript: one component per `PascalCase.tsx`, anything
  else `camelCase.ts(x)`, hooks `useX`, CSS named after its feature.
- **Tests.** Go: table tests in `<file>_test.go`, same package (external only
  when a cycle forces it, as `engine_test`). New logic comes with a test that
  failed first. The web has no test runner yet: keep logic in `.ts` modules.
- **Comments** say why. Every package and exported name gets a doc comment.
- **Size.** A file over about 400 lines, or a package whose exported count
  keeps growing, needs a look. A prompt, not a cap.

### Recipes

**Add a setting.** Declare it in `internal/settings/schema.go`; read it with
`settings.Get` where it is used; for a live one call `settings.Watch` in that
module's constructor (`library.New`, cache limit) or in `cmd/phinema/main.go`
(the engine's rates). The API and Settings page need no code. Add it to
`web/mock/settings.ts`, and to `read` in `player/prefs.ts` if the player
uses it.

**Add an endpoint.** Put the work in the owning module, with a test.
Register the route in `server.New`; the handler goes in the server file for
its resource, its JSON type beside it: parse, call the owning module, map
errors with `s.fail`, write JSON. Add the call to `web/src/api.ts` (later
`shared/api/<domain>.ts`) and a fake to `web/mock/plugin.ts`.

**Add a page.** Add the route to `Route`, `parseHash` and `href` in
`router.ts`; create `features/<name>/index.ts` exporting the page; render it
in `Screen` and `titleFor` in `App.tsx`, and link it from `Rail.tsx`. Before
W1-W3 land, each legacy import of the new feature needs a baseline line.

## Backlog: where things are today and what moves

Each step is one mergeable change that keeps every check green and updates
the table, budgets and baseline in the same commit.

### Backend

- **B1. media stops importing engine.** `media.Sidecars` takes
  `[]engine.File`, its only use of `engine`. Give it a media-owned file list,
  converted in `library.Media`.
- **B2. One ffmpeg owner.** `library.makeThumb` runs ffmpeg through `os/exec`
  with its own arguments beside `media.Tools.Frame`. And `library.New` and
  `cmd/phinema` each build a `media.Tools`, so the process limits are per
  copy. Build one in `cmd/phinema`, pass it to both, make thumbnails with it.
- **B3. library returns only its own errors.** `server.fail` matches
  `engine.ErrNotFound`, `engine.ErrNotReady` and `store.ErrNotFound` because
  `Open`/`OpenCached` return `engine.ErrNotReady` and `probe` returns
  `store.Media`'s error unmapped. Map them to `library` errors.
- **B4. Streams without engine types.** `library.Open`/`OpenCached` return
  `*engine.Stream`. Return a library-owned stream, one method with a
  cached-only flag. With B3, `server` drops `engine`.
- **B5. Titles shaped in library.** `library.Titles` passes `store.Title`
  straight to `server`; `TitleDetail` embeds `store.Title` and has
  `Cast []store.Credit`, `Episodes []store.Episode`; `Item` embeds
  `store.Item`. `server.toTitleDetailJSON` groups episodes and files by
  season, and `patchTitle` reads the title to merge a partial update: both
  are business rules, as are listing a multi-episode file under each episode
  it covers (`toTitleDetailJSON`) and normalising genres with
  `metadata.Genres` (`toTitleJSON`). Move them into `library` (seasons in
  `TitleDetail`, a `TitlePatch` for `UpdateTitle`). Give `library` its own type only where the
  shape or meaning differs from the store type; no mirror types. `server`
  drops `store`.
- **B6. Media info shaped in library.** `server.toMediaJSON` calls
  `media.VideoHint`/`AudioHint`, tests `media.Text`, builds track ids
  (`"e"+index`, `"s"+fileIndex`, parsed by `library.trackRe`) and maps
  sidecar formats to codecs (`sidecarCodecs`). Let `library.MediaInfo` carry
  per-stream verdicts and one subtitle list with ids and codecs; `Transfer`
  stops embedding `engine.Stats`. `server` drops `media`.
- **B7. engine without the torrent library in its interface.**
  `Engine.Client()` serves `testutil` and `cmd/devseed`, which verify data,
  read the port and connect peers. Replace it with those three operations.
- **B8. Unexport what only the package uses.** `library`: `ParseName`,
  `Parsed`, `CacheLimit`, `Evict`. `media`: `ContainerHint`, `SubtitleKind`,
  `Language`, `QualityHeight`, `ValidQuality`, `Original`, `Q1080`, `Q720`,
  `Yes`/`Maybe`/`No`, `Image`/`Unknown`, and `Q480` once `convert`'s test
  stops using it; fold `HLSArgs` into `Tools.ConvertHLS`, since `convert`
  only hands the arguments back. `metadata`: `APIBase`, `ImageBase`, the five
  `*Size` constants, `Score`, `Best`; `Provider`, `Details`, `TMDB` once the
  server tests reach the fake TMDB through `Options` instead of `NewTMDB`.
  `store`: `TitleKind`. `settings`: `Def`, `Group`, `Key.Def`. `convert`: the
  session states and `Slow*` reasons.
- **B9. Split long files** without changing behaviour: `library.go` (917
  lines), `metadata/service.go` (680), `settings.go` (660), `store/store.go`
  (659), `store/titles.go` (607), `engine.go` (604), `library/live.go` (548),
  `server.go` (528).

### Web

Today: 11 files at the top of `web/src`, plus `pages/`, `components/`,
`nav/`, `player/` (22 files, no entry point) and `styles/` (all CSS).
`api.ts` has 40 exports. Concepts with copies: qualities (`player/direct.ts`,
`media`, the settings schema), subtitle sizes (`player/prefs.ts`, the
schema), codec names (`player/labels.ts`, `media.codecName`), and the schema
itself in `web/mock/settings.ts`. Serve them from the API instead.

Moves, in order. `shared/` may not import legacy code, so each step only
moves code whose imports have moved already; in this order no step needs a
new baseline line. Each runs `pnpm check --prune`.

- **W1. shared/nav.** `nav/*` and `router.ts`.
- **W2. shared/api, shared/lib.** `api.ts` splits into `shared/api/client.ts`
  (`request`, `ApiError`, `errorText`), `library.ts` (items, titles,
  torrents, matching, progress), `playback.ts` (media info, subtitles,
  sessions, stats, `previewUrl`), `activity.ts`, `settings.ts`, `status.ts`
  (with the `status.ts` poll). `library.ts` becomes `shared/api/useLibrary.ts`;
  `format.ts` becomes `shared/lib/format.ts`, with `fraction`, `isWatched`,
  `isInProgress` in `shared/lib/progress.ts`; `derive.ts` becomes
  `shared/lib/titles.ts`. Update the `src/api` imports in `web/mock/*`.
- **W3. shared/ui.** `components/Icons`, `Art` (with `titleHue`), `Cards`,
  `Controls`, `CopyLink`, `Dialog`, `ErrorState` and `GridSkeleton` from
  `States.tsx`; `toast.ts` and `Toasts` from `App.tsx`. CSS: `cards.css`,
  `controls.css`, `dialogs.css` (minus Add and Fix match), the full-page
  states of `shell.css`.
- **W4. features/add.** `components/AddDialog.tsx`, `ui.ts`, the Add part of
  `dialogs.css`, the drop target of `shell.css`.
- **W5. features/home.** `HomePage.tsx`, `EmptyLibrary` and `HomeSkeleton`,
  `continueWatching`, `home.css`.
- **W6-W9. features/browse, search, activity, settings**, one step each:
  `BrowsePage.tsx`; `SearchPage.tsx` with `searchTitles`; `ActivityPage.tsx`;
  `SettingsPage.tsx` with `pages/settings/SettingRow.tsx` and `settings.css`.
  `pages.css` splits by its sections.
- **W10. features/title.** `TitlePage.tsx`, `pages/title/*`, `detail.css`,
  the Fix match part of `dialogs.css`.
- **W11. features/player.** `player/*`, `PlayerPage.tsx`, `hls-light.d.ts`,
  `player.css`.
- **W12. app/.** `main.tsx` (update `index.html`), `App.tsx`, `Rail.tsx`,
  `NotFoundPage.tsx`, `base.css`, the rest of `shell.css`. `styles/index.css`
  goes; check the cascade, since CSS then loads in import order.

After W12 the baseline is empty.
