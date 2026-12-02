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

## Metadata

Posters, descriptions and cast are optional and come from TMDB, with your own
free API key set in Settings. This product uses TMDB and the TMDB APIs but is
not endorsed, certified, or otherwise approved by TMDB.

## Contributing and licence

See [CONTRIBUTING.md](CONTRIBUTING.md). Phinema is licensed under the
[GNU AGPL v3.0 only](LICENSE).
