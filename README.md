# Phinema

A self-hosted torrent streaming app with a personal media library. Add a
magnet link or a .torrent file and watch it in the browser while it downloads.

Phinema ships no content and no sources: no indexers, no scrapers, no catalog.
What goes into your library is up to you.

Early development. Expect things to change.

## Run it

```sh
docker compose up -d --build
```

Then open http://localhost:8080. Settings are in the web UI.

## Converting video

A video the browser cannot play is converted while it plays. That runs on
the processor unless the server has video hardware ffmpeg can use: an Intel
or AMD graphics chip on Linux (through VA-API or Quick Sync), an Nvidia card
where ffmpeg was built for it, or any Mac. In Docker, the container has to be
given the chip: uncomment `devices` and `group_add` in `docker-compose.yml`.
Phinema tries the hardware when it first converts, falls back to the
processor if that fails, and the player's stats say "(hardware)" when the
chip is doing the work. "Convert on the graphics chip" in Settings turns it
off.

## Metadata

Posters, descriptions and cast are optional and come from TMDB, with your own
free API key set in Settings. This product uses TMDB and the TMDB APIs but is
not endorsed, certified, or otherwise approved by TMDB.

## Upgrading and backups

When an upgrade changes the database, Phinema first writes a copy of it next
to the database file, named `phinema.db.pre-v<N>.bak` (a new database layout)
or `phinema.db.pre-reparse-<N>.bak` (reading file names again). This needs
free space equal to the size of the database. If the copy cannot be written,
the server does not start (new layout), or it starts with the files read as
before and shows a notice (reading file names again). A `pre-reparse-<N>`
copy has the current database layout and only undoes the reading of file
names: restored into the same build, the names are read again. When the plain
name is already taken, a copy gets a numbered one such as
`phinema.db.pre-v3.1.bak`.

Copies are never removed automatically; delete them once you are happy with
the upgrade. To restore one, stop the server, replace `phinema.db` with the
copy, and remove the `phinema.db-wal` and `phinema.db-shm` files beside it.

## Contributing and licence

See [CONTRIBUTING.md](CONTRIBUTING.md). Phinema is licensed under the
[GNU AGPL v3.0 only](LICENSE).
