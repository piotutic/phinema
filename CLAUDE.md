# Phinema: rules for coding agents

Phinema is a self-hosted torrent streaming app: a Go server in `internal/`
and `cmd/`, a React + Vite UI in `web/`. Read `docs/ARCHITECTURE.md` before
any structural change: a new package, file or folder, a new exported name, a
moved type, a new import between modules. It is the source of truth.

## Hard rules

- Respect the import table in `docs/ARCHITECTURE.md`. Do not add an internal
  import it does not allow; changing the table is a decision to explain.
- Do not export a new name unless another package needs it. Unexported is the
  default; each package has a budget in `internal/arch/arch_test.go`.
- Keep `server` thin: parse the request, call the owning module, map the
  error, write JSON. No business rules, SQL, ffmpeg or torrent logic there.
- `server` imports only `convert`, `library`, `metadata` and `settings`:
  never `store`, `engine` or `media`. The owning module shapes what it
  returns. Test helpers (`internal/testutil`) are for `_test.go` files only.
- Web: import a feature only through its `features/<name>/index.ts`;
  `shared/` never imports `features/`, `app/` or legacy code. Add nothing at
  the top of `web/src` or to the legacy folders.
- Add a line to `web/scripts/import-baseline.txt` or raise a budget only when
  the proper fix is a named backlog step not yet landed, and say which in the
  commit message ("Changing the baseline or a budget" in the doc).
- Logic comes with tests: Go table tests next to the code, written to fail
  first.
- Comments say why. Match the surrounding style.
- Nothing names, links or pre-configures a torrent site, indexer or tracker.
  Examples, fixtures and screenshots use public-domain or Creative Commons
  works, or synthetic video (see `CONTRIBUTING.md`).
- Commits: Conventional Commits (`feat:`, `fix:`, `docs:`, `test:`, `ci:`,
  `chore:`...), a short imperative subject, one logical change each. No
  `Co-Authored-By` or other attribution trailers.

## Commands

Run from the repository root, in this order (the server embeds `web/dist`):

```sh
pnpm -C web install --frozen-lockfile
pnpm -C web build                    # typecheck + build
pnpm -C web check                    # web import rules
gofmt -l $(git ls-files '*.go')      # must print nothing
go vet ./...
go test ./...                        # includes internal/arch
```

Tests that need ffmpeg and ffprobe skip themselves when those are missing.
`pnpm -C web dev:mock` runs the UI against a fake API.

## Before saying done

Run every command above and read the output. All must pass. If a check
fails, fix the cause; never loosen a check or run `pnpm check --write` to
make it pass.
