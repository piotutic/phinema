# Architecture

How Phinema is put together, the rules that keep it that way, and what still
has to move. This file is the source of truth: when code and this file
disagree, one of them is wrong. `internal/arch/arch_test.go` and
`web/scripts/check-imports.mjs` check the rules a program can check.

## Principles

- **Deep modules.** A small interface hiding a lot. `settings` hides parsing,
  validation, persistence and change notification behind `Get`, `Watch` and
  `Update`. Judge a change by what callers must now know.
- **Information hiding.** SQL, ffmpeg arguments, the torrent library and
  TMDB's URLs each live in one module and do not leak through its types,
  errors or arguments.
- **One owner per concept.** One module decides about each concept; others
  ask it and keep no copy of its rules.
- **Dependencies point one way**, down the import table. No cycles.
- **Define errors out of existence.** Prefer an API that cannot fail:
  `store.AddItems` skips files it already has, `null` in a settings update
  means "the default", closing a stream twice is harmless.
- **No pass-through layers.** A method that only forwards adds interface and
  hides nothing. Call the owner, or make the layer do real work.
- **A new exported name needs a reason.** Unexported is the default; each Go
  package has an exported-name budget in `internal/arch/arch_test.go`.

## Backend

### Modules

**settings** owns configuration. It hides the declarations in `schema.go`,
environment parsing, validation, the saved values and change notification.
Interface: `settings.Get(s, settings.X)` to read, `settings.Watch` for live
changes, `Snapshot` and `Update` for the API. Persists through its own `Store`
interface, which `store.Store` satisfies.

**store** owns the SQLite database: schema, migrations and every SQL
statement. It hides SQL and transactions behind typed methods on `Store`
(`AddItems`, `RetitleItem`, `SetMetadata`, ...). Rows come out as `Torrent`,
`Item`, `Title`, `Episode`, `Credit`, `Media`. Nothing else writes SQL.

**engine** owns the BitTorrent client (anacrolix/torrent): piece storage,
rate limits, peers. Interface: `AddMagnet`, `AddTorrentFile`, `WaitMeta`,
`Open`/`OpenCached` (a seekable `*Stream`), `Stats`, `FileRanges`, `Purge`.

**media** owns ffprobe and ffmpeg. It hides their arguments, timeouts and
process limits (`Tools`), probe parsing (`Parse` to `Info`), the
browser-support rules (`DirectPlay`), conversion planning (`PlanConversion`)
and which subtitle files belong to a video (`Sidecars`). No other package
builds an ffmpeg command line.

**metadata** owns matching titles to TMDB and their images. It hides the TMDB
client (rate limit, retries, what may be fetched), the scoring rule, the
background worker and the image files. Interface: `Service` with `Start`,
`Wake`, `Status`, `Search`, `Match`, `Unmatch`, `Refresh`, `CandidatePoster`,
`ImageFile`, `Forget`, and `Normalize` for grouping names.

**convert** owns on-the-fly HLS conversion sessions: their folders, pacing
against the player, idle reaping and the concurrency limit. Interface:
`Manager` with `Start`, `Status`, `Playlist`, `File`, `Pace`, `Stop`. It reads
items through the `Source` interface, which `library` implements.

**library** owns the catalogue: which torrents and files are in it, how files
become titles (`parse.go`), progress, thumbnails, cache eviction, media info,
subtitles and seek previews of items. It ties `store`, `engine`, `media` and
`metadata` together, and is the one place that knows all four.

**server** is the HTTP layer: routes, request parsing, JSON shapes, the
range-request stream endpoint, the host and origin guard, the embedded UI. It
translates HTTP into one module call and the result back into JSON.

**testutil** builds torrents, loopback seeders and a fake TMDB for tests.
**cmd/phinema** builds and wires every module, the only place that knows them
all. **cmd/devseed** seeds a local file for offline development.

### Import table

This table is the law; `internal/arch/arch_test.go` enforces it for non-test
files. Changing it is an architecture decision: say why in the commit.

| Package | May import |
|---|---|
| `settings`, `store`, `engine` | nothing internal |
| `media` | `engine` |
| `metadata` | `settings`, `store` |
| `convert` | `media`, `settings` |
| `library` | `engine`, `media`, `metadata`, `settings`, `store` |
| `server` | `convert`, `engine`, `library`, `media`, `metadata`, `settings`, `store` |
| `testutil` | `engine` |
| `cmd/phinema` | all of the above except `testutil`, and `web` |
| `cmd/devseed` | `engine` |

Rules the table does not show:

- `server` stays thin: no business rules, no SQL, no ffmpeg or torrent
  knowledge. If a handler decides something about titles, items or media, that
  decision belongs in the module.
- `store` types do not travel past the modules that own the concept: they stay
  inside `library` and `metadata`, and do not reach `server`.
- `testutil` is imported from `_test.go` files only.
- A module that needs another it may not import declares a small interface
  (`settings.Store`, `convert.Source`), and `cmd/phinema` passes the
  implementation.

## Web

### Target layout

```
web/src/
  app/              main.tsx, App.tsx (shell, route -> screen), Rail, NotFound, global CSS
  features/<name>/  home, browse, search, title, activity, settings, player, add
    index.ts        the feature's only public surface
    *.tsx, *.ts     its components and logic
    <name>.css      its styles, imported by its own code
  shared/
    api/            server calls and types, one file per domain, plus the polls
    ui/             components used by more than one feature, with their CSS
    nav/            router (href, navigate, goBack), focus, spatial navigation, keys
    lib/            formatting and pure helpers
```

### Rules

- Code outside a feature imports it only through its `index.ts`. No deep
  imports across feature boundaries.
- Features import `shared/*` and other features' `index.ts`. They never
  import `app/`; `app/` composes features.
- `shared/` never imports a feature or `app/`. Something a shared component
  needs from a feature is passed in as a prop, or the code was not shared.
- Code used by one feature lives in that feature. It moves to `shared/` when a
  second feature needs it, not before.
- Nothing new at the top of `web/src` or in the legacy folders.
- The URL helpers live in `shared/nav/router.ts` because every feature links;
  `app/App.tsx` only maps routes to screens.

`pnpm check` enforces the boundary rules for `app/`, `features/` and
`shared/`, and holds the legacy layout to `web/scripts/import-baseline.txt`,
which only shrinks.

## Conventions

- **Names.** Go: a package is a short noun for what it owns; files are named
  after the concept they hold (`titles.go`, `sessions.go`); services are built
  with `New(Options)` and have `Start`/`Close` when they run in the
  background. TypeScript: a file with one component is `PascalCase.tsx`,
  anything else `camelCase.ts(x)`; hooks are `useX`; CSS files are named after
  their feature or component.
- **Tests.** Go tests are table tests in `<file>_test.go` next to the code, in
  the same package. An external `_test` package only when an import cycle
  forces it (`engine_test`, because `testutil` imports `engine`). New logic
  comes with a test that failed first. The web has no test runner yet: keep
  logic in plain `.ts` modules, out of components, so it can be tested.
- **Comments** say why, and what a reader cannot see from the code. Every
  package and exported name gets a doc comment.
- **Size.** A file over about 400 lines, or a package whose exported count
  keeps growing, needs a look: usually a concept wants its own file or its
  own module. This is a prompt, not a cap.

### Recipes

**Add a setting.** Declare it in `internal/settings/schema.go` with
`declare(Def{...}, default)`. Read it with `settings.Get` in the module that
uses it; for a live setting call `settings.Watch` in that module's
constructor (as `library.New` does for the cache limit), or in
`cmd/phinema/main.go` when it reconfigures another module (the engine's
rates). The API and the Settings page show it with no further code. Add it to
`web/mock/settings.ts`, and to `read` in `web/src/player/prefs.ts` if the
player uses it.

**Add an endpoint.** Put the work in a method of the owning module, with a
test. Register the route in `server.New` (`internal/server/server.go`); write
the handler in the server file for that resource (`titles.go`, `media.go`,
`sessions.go`, `server.go`) with its JSON type next to it. The handler parses,
calls one method, maps errors with `s.fail`, writes JSON. Add the type and
call to `web/src/api.ts` (later `shared/api/<domain>.ts`) and a fake to
`web/mock/plugin.ts`.

**Add a page.** Add the route to `Route`, `parseHash` and `href` in
`web/src/router.ts`. Create `features/<name>/` with `index.ts` exporting the
page and its CSS beside it. Render it in `Screen` and name it in `titleFor`
in `App.tsx`; link it from `Rail.tsx` if it is top level. A new feature may
only use shared components once `shared/ui` exists (step W3 below).

## Where things are today and what moves

The layering above holds today (`go test ./internal/arch` passes); the
problems are wide interfaces and types that cross too many boundaries. Each
step below is one mergeable change that keeps every check green; when a step
narrows an interface, lower the budget or the import table in the same
commit.

### Backend

- **B1. media stops importing engine.** `media.Sidecars` takes
  `[]engine.File`, the only reason for the import. Give it a media-owned list
  (index, path, video), converted in `library.Media`. Table: `media` imports
  nothing.
- **B2. One ffmpeg owner.** `library.makeThumb` runs ffmpeg through `os/exec`
  with its own arguments, beside `media.Tools.Frame`. And there are two
  `Tools`: `library.New` makes one from `Options.FFmpeg`/`FFprobe`, and
  `cmd/phinema` makes another for `convert`, so the process limits are per
  copy. Build one `Tools` in `cmd/phinema`, pass it to both (`library.Options.Tools`),
  and make thumbnails with it.
- **B3. library returns only its own errors.** `server.fail` matches
  `engine.ErrNotFound`, `engine.ErrNotReady` and `store.ErrNotFound` because
  `library` lets some through: `Open` and `OpenCached` return
  `engine.ErrNotReady`, and `probe` returns `store.Media`'s error unmapped.
  Map them in `library` (`ErrNotFound`, `ErrPending`) and drop those cases.
- **B4. Streams without engine types.** `library.Open` and `OpenCached` return
  `*engine.Stream`, so `server.stream` imports `engine`. Return a
  library-owned stream (reader, name, size), one method with a cached-only
  flag. With B3, `server` drops `engine`.
- **B5. Titles owned by library.** `library.Titles` is a pass-through to
  `store.Titles` and hands `store.Title` to `server`; `TitleDetail` embeds
  `store.Title`, `[]store.Credit`, `[]store.Episode`; `Item` embeds
  `store.Item`. `server.toTitleDetailJSON` merges episodes with files and
  groups them by season, and `patchTitle` reads the title to merge a partial
  update: both are business rules. Give `library` its own `Title`, `Item`,
  `TitleDetail` (with seasons) and a `TitlePatch` for `UpdateTitle`. `server`
  drops `store`.
- **B6. Media info owned by library.** `server.toMediaJSON` calls
  `media.VideoHint` and `media.AudioHint`, tests `media.Text`, builds track
  ids (`"e"+index`, `"s"+fileIndex`, which `library.trackRe` parses) and maps
  sidecar formats to codecs (`sidecarCodecs`). Let `library.MediaInfo` carry
  per-stream verdicts and one list of subtitle tracks with ids and codecs.
  `server` drops `media`, and `library.Transfer` stops embedding
  `engine.Stats`. Table: `server` imports `convert`, `library`, `metadata`,
  `settings`.
- **B7. engine without the torrent library in its interface.**
  `Engine.Client()` returns `*torrent.Client` so that `testutil` and
  `cmd/devseed` can verify data, read the port and connect peers. Replace it
  with those three operations.
- **B8. Unexport what only the package uses.**
  `library`: `ParseName`, `Parsed`, `CacheLimit`, `Evict`.
  `media`: `ContainerHint`, `SubtitleKind`, `Language`, `QualityHeight`,
  `ValidQuality`, `Original`/`Q1080`/`Q720`/`Q480`, `Yes`/`Maybe`/`No`,
  `Image`/`Unknown`; merge `HLSArgs` into `Tools.ConvertHLS`, since `convert`
  only passes the arguments back.
  `metadata`: `APIBase`, `ImageBase`, the five `*Size` constants, `Score`,
  `Best`; `Provider`, `Details` and `TMDB` once the server tests point the
  default client at the fake TMDB through `Options` instead of `NewTMDB`.
  `store`: `TitleKind`. `settings`: `Def`, `Group`, `Key.Def`.
  `convert`: the session states and `Slow*` reasons (`Info` documents the
  strings).
- **B9. Split the long files** without changing behaviour: `library.go`
  (840 lines: cache and eviction, thumbnails, titles), `metadata/service.go`
  (640), `settings.go` (621), `engine.go` (604), `store/titles.go` (596),
  `server.go` (510: error mapping, streaming).

### Web

Today: 11 files at the top of `web/src`, `pages/`, `components/`, `nav/`,
`player/` (22 files, no entry point), and all CSS in `styles/`. `api.ts` has
38 exports and is imported almost everywhere. Concepts with more than one
copy: the qualities (`player/direct.ts`, `media` in Go and the settings
schema), subtitle sizes (`player/prefs.ts` and the schema), codec names
(`player/labels.ts` and `media.codecName`), and the settings schema itself in
`web/mock/settings.ts`. Serve them from the API rather than copying them.

Moves, in order. Each step runs `pnpm check --prune` to drop the baseline
lines it fixed. `web/mock/*` imports from `src/api`, so W1 updates it.

- **W1. shared/api, shared/lib.** `api.ts` splits into `shared/api/`:
  `client.ts` (`request`, `ApiError`, `errorText`), `library.ts` (items,
  titles, torrents, matching, progress), `playback.ts` (media info,
  subtitles, sessions, stats, `previewUrl`), `activity.ts`, `settings.ts`,
  `status.ts` (with the poll from `status.ts`). `library.ts` (the shared
  poll) becomes `shared/api/useLibrary.ts`. `format.ts` becomes
  `shared/lib/format.ts`, with `fraction`, `isWatched`, `isInProgress` in
  `shared/lib/progress.ts`. `derive.ts` becomes `shared/lib/titles.ts`.
- **W2. shared/nav.** `nav/focus.ts`, `nav/keys.ts`, `nav/spatial.ts` and
  `router.ts` move to `shared/nav/`.
- **W3. shared/ui.** `components/Icons.tsx`, `Art.tsx` (with `titleHue` from
  format), `Cards.tsx`, `Controls.tsx`, `CopyLink.tsx`, `Dialog.tsx`, and
  `ErrorState` and `GridSkeleton` from `States.tsx`; `toast.ts` and the
  `Toasts` list from `App.tsx`. CSS: `cards.css`, `controls.css`,
  `dialogs.css` (minus its Add and Fix match parts) and the full-page states
  of `shell.css`, beside their components.
- **W4. features/home.** `pages/HomePage.tsx`, `EmptyLibrary` and
  `HomeSkeleton` from `States.tsx`, `continueWatching` from
  `shared/lib/titles.ts`, `home.css`.
- **W5–W8. features/browse, search, activity, settings**, one step each:
  `BrowsePage.tsx`; `SearchPage.tsx` with `searchTitles`; `ActivityPage.tsx`;
  `SettingsPage.tsx` with `pages/settings/SettingRow.tsx` and `settings.css`.
  `pages.css` splits by its Browse, Search and Activity sections.
- **W9. features/title.** `TitlePage.tsx`, `pages/title/*`, `detail.css`, the
  Fix match part of `dialogs.css`.
- **W10. features/player.** All of `player/`, `pages/PlayerPage.tsx`,
  `hls-light.d.ts`, `player.css`. `index.ts` exports `PlayerPage`.
- **W11. features/add.** `components/AddDialog.tsx` (`AddDialog`,
  `DropTarget`), `ui.ts` (`openAdd`, `closeAdd`, `useAddOpen`), the Add part
  of `dialogs.css` and the drop target of `shell.css`.
- **W12. app/.** `main.tsx` (update `index.html`), `App.tsx`,
  `components/Rail.tsx`, `pages/NotFoundPage.tsx`, `base.css`, the rest of
  `shell.css`. `styles/index.css` goes; watch for cascade changes, since the
  files are then loaded in import order.

After W12 the baseline is empty and every rule is enforced in full.
