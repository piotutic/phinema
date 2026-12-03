# Contributing to Phinema

## Licence and CLA

Phinema is licensed under the GNU Affero General Public License, version 3
only (`AGPL-3.0-only`); see [LICENSE](LICENSE).

Before a pull request can be merged, its author has to accept the
[Contributor License Agreement](CLA.md). You do that by ticking the box in the
pull request template, next to this sentence:

> I have read the Phinema Contributor License Agreement, version 1.0, and I agree to it.

## Project rules

These apply to code, tests, documentation, screenshots and examples alike.

- **No sources.** Nothing in this repository names, links to or pre-configures
  a torrent site, indexer or tracker. Phinema ships no indexer definitions and
  no scrapers.
- **Free media only.** Examples, fixtures and screenshots use public-domain or
  Creative Commons works, or synthetic test video.

## Building and testing

You need Go, Node.js with pnpm, and ffmpeg.

```sh
cd web && pnpm install && pnpm build && cd ..   # build the web UI into web/dist
go test ./...                                   # run the tests
go run ./cmd/phinema                            # start the server on :8080
```

For development without touching the public BitTorrent network, start the
server in offline mode and seed a local file to it over loopback:

```sh
PHINEMA_OFFLINE=true go run ./cmd/phinema
go run ./cmd/devseed path/to/video.mp4          # prints a magnet link to paste
```

## Architecture

[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) describes the modules, which may
import which, the web layout and the restructuring still to do. Read it before
a structural change. Two checks enforce its rules, and CI runs both:

```sh
go test ./internal/arch     # Go import table and exported-name budgets
cd web && pnpm check        # web import boundaries
```

## Commits

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/):
`feat:`, `fix:`, `docs:`, `chore:` and so on, with a short imperative subject.
Keep each commit to one logical change.
