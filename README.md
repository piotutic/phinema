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

## Where your data lives

Everything Phinema keeps is in the Docker volume `phinema-data`, mounted at
`/data` in the container: the database (`db/phinema.db`, with your library,
torrents and watch progress), posters and subtitles under `db/`, and the
downloaded torrent data under `cache/`. It is not in this checkout, so
deleting or re-cloning the repository keeps it, and so do
`docker compose down`, rebuilds and upgrades.

To back up the database, which is small and is all you need to get your
library back (the cache downloads again):

```sh
docker compose exec phinema tar -C /data -cf - db | gzip > phinema-db.tar.gz
```

To delete everything, library, torrents and cache, which cannot be undone:

```sh
docker compose down
docker volume rm phinema-data
```

## Converting video

A video the browser cannot play is converted while it plays. That runs on
the processor unless the server has video hardware ffmpeg can use: an Intel
or AMD graphics chip on Linux (through VA-API or Quick Sync), an Nvidia card
where ffmpeg was built for it, or any Mac. In Docker, the container has to be
given the chip in a `docker-compose.override.yml`, which git ignores; the
comment in `docker-compose.yml` shows what goes in it. Phinema tries the hardware when it first converts, falls back to the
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
