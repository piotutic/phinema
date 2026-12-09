package store

import (
	"database/sql"
	"fmt"
)

// migrations upgrade the schema one step at a time; a database's
// user_version is the number of steps applied to it. A released step never
// changes: a schema change is a new step at the end.
var migrations = []string{
	// 1: the original schema. Databases made before migrations existed have
	// these tables at user_version 0, hence IF NOT EXISTS.
	`
CREATE TABLE IF NOT EXISTS torrents (
	infohash  TEXT PRIMARY KEY,
	name      TEXT NOT NULL DEFAULT '',
	magnet    TEXT NOT NULL DEFAULT '',
	metainfo  BLOB,
	added_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS items (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	infohash   TEXT NOT NULL REFERENCES torrents(infohash) ON DELETE CASCADE,
	file_index INTEGER NOT NULL,
	path       TEXT NOT NULL,
	size       INTEGER NOT NULL,
	title      TEXT NOT NULL,
	year       INTEGER,
	kind       TEXT NOT NULL,
	season     INTEGER,
	episode    INTEGER,
	pinned     INTEGER NOT NULL DEFAULT 0,
	thumb_at   INTEGER NOT NULL DEFAULT 0,
	added_at   INTEGER NOT NULL,
	UNIQUE (infohash, file_index)
);
CREATE TABLE IF NOT EXISTS progress (
	item_id    INTEGER PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
	position   REAL NOT NULL,
	duration   REAL NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);`,
	// 2: titles (a movie, or a show with episodes) with their metadata and
	// cast. Every item belongs to a title; the library assigns titles to the
	// items that existed before this step when it starts.
	`
CREATE TABLE titles (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	kind         TEXT NOT NULL,
	name_key     TEXT NOT NULL,
	local_title  TEXT NOT NULL,
	local_year   INTEGER,
	title        TEXT NOT NULL,
	year         INTEGER,
	overview     TEXT NOT NULL DEFAULT '',
	runtime      INTEGER,
	genres       TEXT NOT NULL DEFAULT '[]',
	rating       REAL,
	poster       TEXT NOT NULL DEFAULT '',
	backdrop     TEXT NOT NULL DEFAULT '',
	provider     TEXT NOT NULL DEFAULT '',
	provider_id  INTEGER,
	match_state  TEXT NOT NULL DEFAULT 'pending',
	attempts     INTEGER NOT NULL DEFAULT 0,
	attempted_at INTEGER NOT NULL DEFAULT 0,
	fetched_at   INTEGER NOT NULL DEFAULT 0,
	language     TEXT NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL,
	updated_at   INTEGER NOT NULL
);
CREATE INDEX titles_name ON titles (kind, name_key);
CREATE TABLE episodes (
	title_id INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
	season   INTEGER NOT NULL,
	episode  INTEGER NOT NULL,
	name     TEXT NOT NULL DEFAULT '',
	overview TEXT NOT NULL DEFAULT '',
	air_date TEXT NOT NULL DEFAULT '',
	runtime  INTEGER,
	still    TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (title_id, season, episode)
);
CREATE TABLE credits (
	title_id INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
	position INTEGER NOT NULL,
	name     TEXT NOT NULL,
	role     TEXT NOT NULL DEFAULT '',
	photo    TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (title_id, position)
);
ALTER TABLE items ADD COLUMN title_id INTEGER REFERENCES titles(id);
CREATE INDEX items_title ON items (title_id);`,
	// 3: what ffprobe found in an item's file, kept once a probe succeeded,
	// and when its embedded text subtitles were extracted (0: not yet).
	`
CREATE TABLE media (
	item_id   INTEGER PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
	probe     BLOB NOT NULL,
	probed_at INTEGER NOT NULL,
	subs_at   INTEGER NOT NULL DEFAULT 0
);`,
	// 4: the last episode of a file holding several, such as S01E01E02.
	`ALTER TABLE items ADD COLUMN episode_end INTEGER;`,
	// 5: which version of the file name parser read a torrent's files, so
	// that a better parser can read them again, and whether the user set an
	// item's name or episode, which a new reading must keep.
	`
ALTER TABLE torrents ADD COLUMN parsed_with INTEGER NOT NULL DEFAULT 0;
ALTER TABLE items ADD COLUMN user_set INTEGER NOT NULL DEFAULT 0;`,
	// 6: facts about the database itself, such as where its backup is.
	`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,
	// 7: what a torrent's trackers last said of its swarm, and how fast it
	// last downloaded.
	`
ALTER TABLE torrents ADD COLUMN seeders  INTEGER NOT NULL DEFAULT 0;
ALTER TABLE torrents ADD COLUMN leechers INTEGER NOT NULL DEFAULT 0;
ALTER TABLE torrents ADD COLUMN swarm_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE torrents ADD COLUMN speed    INTEGER NOT NULL DEFAULT 0;`,
}

// migrate applies the steps a database has not had yet, each in its own
// transaction. A database with items is first copied next to path as it is,
// so the release it came from can still open the copy (see writeBackup).
func migrate(db *sql.DB, path string) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this Phinema (%d)", version, len(migrations))
	}
	backup := ""
	if version < len(migrations) {
		items, err := hasItems(db)
		if err != nil {
			return err
		}
		if items {
			if backup, err = writeBackup(db, path, fmt.Sprintf("pre-v%d", version)); err != nil {
				return fmt.Errorf("back up before upgrading: %w", err)
			}
		}
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("step %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if backup != "" {
		// Recorded once the meta table exists, so that only it is trusted.
		return recordBackup(db, path, backup)
	}
	return nil
}
