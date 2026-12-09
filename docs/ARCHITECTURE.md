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
`Stats`, `FileRanges`, `Swarm` (what a torrent's trackers say of its seeders,
loaded or not), `Purge`; for seeders in tests and `cmd/devseed`,
`Port` and `Connect` (a `Flat` engine checks its files as it adds them). No
type of the torrent library appears in the interface.

**media** owns ffprobe and ffmpeg: arguments, timeouts and process limits
(`Tools`, one shared by `library` and `convert`, built in `cmd/phinema`),
`Parse`, `DirectPlay`, `PlanConversion`, `ConvertHLS` (which picks the
hardware encoder, see `hw.go`), `Sidecars`, `Extract` (live
subtitle extraction), `Thumbnail` and `ReadCues`. Rule: no other package
builds an ffmpeg command line. Because there is one `Tools`, its limits are
shared: the two ffprobe slots serve both media-info probes and the keyframe
lookups that start conversions, so one can wait behind the other. Failures
come back as Tools' errors (program, exit status, start of stderr), which is
how a failed thumbnail is logged.

**metadata** owns matching titles to TMDB and their images: the TMDB client
(rate limit, retries, what may be fetched), scoring, the background worker,
the image files. Interface: `Service`, `Normalize`, `Genres` and the image
roles (`Poster`, `Backdrop`, `Still`, `Profile`).

**convert** owns HLS conversion sessions: folders, pacing against the
player, reaping, the concurrency limit. Interface: `Manager`. It reads items
through its `Source` interface, which `library` implements.

**library** owns the catalogue: torrents and files, how files become titles,
progress, thumbnails, cache eviction, media info, subtitles and previews,
and what is downloaded ahead of time: the buffer in front of a stream and
the warming of what is likely to be played next (`warm.go`), and how soon
each item would start: seeder counts asked of trackers in the background,
the speed of the last download, and the health they add up to
(`swarm.go`). It alone ties `store`, `engine`, `media` and `metadata`
together.

**server** is the HTTP layer: routes, JSON shapes, the stream endpoint, the
host and origin guard, the embedded UI. Rule: a handler turns the request
into a call to the owning module and the result into JSON.

**testutil** holds test torrents, seeders and a fake TMDB. **cmd/phinema**
wires every module; rule: it is the only package that knows them all. **cmd/devseed**
seeds a local file for offline development.

### Import table

The law for non-test files anywhere in the module, enforced by
`internal/arch/arch_test.go`. A package outside `internal/` and `cmd/` (such
as `web`) needs a row once it imports a module package. Changing the table is
an architecture decision: say why in the commit.

| Package | May import |
|---|---|
| `settings`, `store`, `engine`, `media` | nothing internal |
| `metadata` | `settings`, `store` |
| `convert` | `media`, `settings` |
| `library` | `engine`, `media`, `metadata`, `settings`, `store` |
| `server` | `convert`, `library`, `metadata`, `settings` |
| `testutil` | `engine` |
| `cmd/phinema` | all of the above except `testutil`, and `web` |
| `cmd/devseed` | `engine` |

Rules the table does not show:

- `server` stays thin: no business rules, SQL, ffmpeg or torrent knowledge.
  A decision about titles, items or media belongs in the module.
- `server` does not import `store`. The modules that own a concept
  (`library`, `metadata`) shape what they return: a type of their own where
  the shape or meaning differs from the store's (`library.Title`,
  `library.TitleDetail`), and no mirror types. A store type that is already
  the right shape is embedded or reused as it is (`library.Item` embeds
  `store.Item`, `library.Episode` embeds `store.Episode`, `TitleDetail.Cast`
  is `[]store.Credit`), so `server` reads its fields but never names it.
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
    index.css       imports them; app/main.tsx loads it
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
- All CSS loads from `app/main.tsx`, a feature's through its `index.css`.
  The order of those imports is the cascade order, which rules of equal
  specificity rely on: keep it as it is, and put a new file after the rules it
  refines. The list is not "shared first": title and settings load before
  the shared dialogs, and moving them needs its own cascade proof.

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

A declared setting is an exported variable, so the "Add a setting" recipe
raises the `settings` budget by one: that is the one raise that needs no
backlog step, only the setting named in the commit (`Preload` and `HardwareEncoding`,
32 to 34).

The budgets were re-measured once, after the fix lanes merged, because those
lanes added interface other packages use (`library` 59 to 63, `store` 51 to
57, `media` 44 to 50, `metadata` 44 to 46). From then on the rule above
applies to every raise.

Swarm health is a feature, not a backlog step, and added interface other
packages call: `store` 56 to 58 (`SetSwarm`, `SetSpeed`) and `engine` 29 to
30 (`Swarm`). A feature that needs a new exported name raises the budget in
the commit that adds the name, and names it in the commit message.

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
`web/mock/settings.ts`, and to `read` in `features/player/prefs.ts` if the
player uses it.

**Add an endpoint.** Put the work in the owning module, with a test.
Register the route in `server.New`; the handler goes in the server file for
its resource, its JSON type beside it: parse, call the owning module, map
errors with `s.fail`, write JSON. Add the call to the `api` object of
`web/src/shared/api/<domain>.ts` and a fake to `web/mock/plugin.ts`.

**Add a page.** Add the route to `Route`, `parseHash` and `href` in
`shared/nav/router.ts`; create `features/<name>/index.ts` exporting the
page; render it in `Screen` and `titleFor` in `app/App.tsx`, and link it
from `app/Rail.tsx`. Its styles go in `features/<name>/<name>.css`, imported
by its `index.css`, which `app/main.tsx` imports after the CSS it refines.

## Backlog: where things are today and what moves

Each step is one mergeable change that keeps every check green and updates
the table, budgets and baseline in the same commit.

### Backend

Nothing left: B1-B9 have landed. `convert/convert.go` (425 lines) and
`metadata/tmdb.go` (445) are each one concept, the conversion manager and
the TMDB client, and stay whole; `store/titles.go` (408) sits at the line.

### Web

The layout above is in place and the web baseline is empty. Concepts with
copies: qualities (`features/player/direct.ts`, `media`, the settings
schema), subtitle sizes (`features/player/prefs.ts`, the schema), codec
names (`features/player/labels.ts`, `media.codecName`), and the schema
itself in `web/mock/settings.ts`. Serve them from the API instead.
