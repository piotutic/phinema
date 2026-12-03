// Package store is the SQLite database: torrents, library items, the titles
// they belong to with their metadata, what probing their files found, watch
// progress and settings.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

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
	`CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,
}

// migrate applies the steps a database has not had yet, each in its own
// transaction. A database with items is first copied next to path as it is
// (see writeBackup), so the release it came from can still open the copy.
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
			if backup, err = writeBackup(db, path, version); err != nil {
				return fmt.Errorf("back up before upgrading: %w", err)
			}
		}
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if err := applyStep(tx, i); err != nil {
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
		return recordBackup(db, backup, min(version, releasedSteps))
	}
	return nil
}

// applyStep runs migration step i. A step after the last release runs one
// statement at a time and skips a column that is already there: a backup
// stamped with the last release's version (see writeBackup) has them, and
// must open here again once restored.
func applyStep(tx *sql.Tx, i int) error {
	if i < releasedSteps {
		_, err := tx.Exec(migrations[i])
		return err
	}
	for _, stmt := range strings.Split(migrations[i], ";") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if _, err := tx.Exec(stmt); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return err
		}
	}
	return nil
}

// Torrent is a torrent the library knows about. MetaInfo is nil until its
// metadata has been fetched.
type Torrent struct {
	InfoHash string
	Name     string
	Magnet   string
	MetaInfo []byte
	AddedAt  int64
	// ParsedWith is the version of the file name parser that read its files
	// (see SetParsed); 0 for none.
	ParsedWith int
}

// Progress is how far an item has been watched, in seconds.
type Progress struct {
	Position  float64
	Duration  float64
	UpdatedAt int64
}

// Item is one playable file in the library.
type Item struct {
	ID        int64
	InfoHash  string
	FileIndex int
	Path      string
	Size      int64
	Title     string
	Year      *int
	Kind      string
	Season    *int
	Episode   *int
	// EpisodeEnd is the last episode of a file holding several; nil for one.
	EpisodeEnd *int
	Pinned     bool
	// UserSet says the user named the item or chose its episode, which a new
	// reading of its file name keeps.
	UserSet bool
	// TitleID is the title the item belongs to; 0 only for items stored
	// before titles existed, until the library assigns them one.
	TitleID int64
	// ThumbAt is when the thumbnail was made; 0 means there is none.
	ThumbAt  int64
	AddedAt  int64
	Progress *Progress
}

// Store wraps the database handle.
type Store struct {
	db   *sql.DB
	path string
}

// Open opens (creating if needed) the database at path.
func Open(path string) (*Store, error) {
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	// One connection: the workload is tiny and this rules out lock contention.
	db.SetMaxOpenConns(1)
	if err := migrate(db, path); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return &Store{db: db, path: path}, nil
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

// AddTorrent records a torrent. An existing row keeps its data; a magnet is
// filled in when the row had none.
func (s *Store) AddTorrent(t Torrent) error {
	_, err := s.db.Exec(`
		INSERT INTO torrents (infohash, name, magnet, metainfo, added_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (infohash) DO UPDATE SET
			magnet = CASE WHEN torrents.magnet = '' THEN excluded.magnet ELSE torrents.magnet END`,
		t.InfoHash, t.Name, t.Magnet, t.MetaInfo, t.AddedAt)
	return err
}

// SetTorrentMeta stores a torrent's name and .torrent contents once known.
func (s *Store) SetTorrentMeta(infoHash, name string, metaInfo []byte) error {
	_, err := s.db.Exec(`UPDATE torrents SET name = ?, metainfo = ? WHERE infohash = ?`,
		name, metaInfo, infoHash)
	return err
}

// Torrent returns one torrent.
func (s *Store) Torrent(infoHash string) (Torrent, error) {
	ts, err := s.torrents(`WHERE infohash = ?`, infoHash)
	if err != nil {
		return Torrent{}, err
	}
	if len(ts) == 0 {
		return Torrent{}, ErrNotFound
	}
	return ts[0], nil
}

// Torrents returns every torrent, oldest first.
func (s *Store) Torrents() ([]Torrent, error) {
	return s.torrents(`ORDER BY added_at, infohash`)
}

func (s *Store) torrents(where string, args ...any) ([]Torrent, error) {
	rows, err := s.db.Query(`SELECT infohash, name, magnet, metainfo, added_at, parsed_with FROM torrents `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Torrent
	for rows.Next() {
		var t Torrent
		if err := rows.Scan(&t.InfoHash, &t.Name, &t.Magnet, &t.MetaInfo, &t.AddedAt, &t.ParsedWith); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteTorrent removes a torrent with its items and their progress, and the
// titles left without items, whose ids it returns.
func (s *Store) DeleteTorrent(infoHash string) (gone []int64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM torrents WHERE infohash = ?`, infoHash)
	if err != nil {
		return nil, err
	}
	if err := mustAffect(res); err != nil {
		return nil, err
	}
	if gone, err = pruneTitles(tx); err != nil {
		return nil, err
	}
	return gone, tx.Commit()
}

// AddItems inserts items, skipping any (infohash, file_index) already there.
// Each new item joins the title for its name and year (see ensureTitle), which
// is created when there is none; nameKey normalises a name for grouping.
func (s *Store) AddItems(items []Item, nameKey func(string) string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, it := range items {
		var exists bool
		err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM items WHERE infohash = ? AND file_index = ?)`,
			it.InfoHash, it.FileIndex).Scan(&exists)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		titleID, err := ensureTitle(tx, TitleKind(it.Kind), nameKey(it.Title), it.Title, it.Year, it.AddedAt)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`
			INSERT INTO items (infohash, file_index, path, size, title, year, kind, season, episode, episode_end, title_id, added_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			it.InfoHash, it.FileIndex, it.Path, it.Size, it.Title, it.Year, it.Kind,
			it.Season, it.Episode, it.EpisodeEnd, titleID, it.AddedAt)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AssignTitles gives every item without a title the one it would get if it
// were added now. It reports how many items it assigned.
func (s *Store) AssignTitles(nameKey func(string) string, now int64) (int, error) {
	items, err := s.items(`WHERE i.title_id IS NULL`)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, it := range items {
		titleID, err := ensureTitle(tx, TitleKind(it.Kind), nameKey(it.Title), it.Title, it.Year, now)
		if err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`UPDATE items SET title_id = ? WHERE id = ?`, titleID, it.ID); err != nil {
			return 0, err
		}
	}
	return len(items), tx.Commit()
}

// SetParsed records which version of the file name parser read a torrent's
// files.
func (s *Store) SetParsed(infoHash string, version int) error {
	_, err := s.db.Exec(`UPDATE torrents SET parsed_with = ? WHERE infohash = ?`, version, infoHash)
	return err
}

// Reparse stores what a new reading of a torrent's file names found: each
// changed item gets its new name, year, kind and episode, and moves to the
// title for them (see ensureTitle), keeping its id, progress and pin. Titles
// left without items are deleted and their ids returned. Each renumbered
// item only gets its new season and episodes, and stays in its title. The
// torrent is marked as read by the given parser version.
func (s *Store) Reparse(infoHash string, changed, renumbered []Item, version int, nameKey func(string) string, now int64) (gone []int64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, it := range changed {
		titleID, err := ensureTitle(tx, TitleKind(it.Kind), nameKey(it.Title), it.Title, it.Year, now)
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(`
			UPDATE items SET title = ?, year = ?, kind = ?, season = ?, episode = ?, episode_end = ?, title_id = ?
			WHERE id = ? AND infohash = ?`,
			it.Title, it.Year, it.Kind, it.Season, it.Episode, it.EpisodeEnd, titleID, it.ID, infoHash)
		if err != nil {
			return nil, err
		}
	}
	for _, it := range renumbered {
		_, err := tx.Exec(`UPDATE items SET season = ?, episode = ?, episode_end = ? WHERE id = ? AND infohash = ?`,
			it.Season, it.Episode, it.EpisodeEnd, it.ID, infoHash)
		if err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`UPDATE torrents SET parsed_with = ? WHERE infohash = ?`, version, infoHash); err != nil {
		return nil, err
	}
	if gone, err = pruneTitles(tx); err != nil {
		return nil, err
	}
	return gone, tx.Commit()
}

const itemQuery = `
	SELECT i.id, i.infohash, i.file_index, i.path, i.size, i.title, i.year, i.kind,
	       i.season, i.episode, i.episode_end, i.pinned, i.user_set, COALESCE(i.title_id, 0), i.thumb_at, i.added_at,
	       p.position, p.duration, p.updated_at
	FROM items i LEFT JOIN progress p ON p.item_id = i.id `

// Items returns every item, newest first.
func (s *Store) Items() ([]Item, error) {
	return s.items(`ORDER BY i.added_at DESC, i.infohash, i.file_index`)
}

// Item returns one item.
func (s *Store) Item(id int64) (Item, error) {
	items, err := s.items(`WHERE i.id = ?`, id)
	if err != nil {
		return Item{}, err
	}
	if len(items) == 0 {
		return Item{}, ErrNotFound
	}
	return items[0], nil
}

func (s *Store) items(where string, args ...any) ([]Item, error) {
	rows, err := s.db.Query(itemQuery+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		var (
			it                Item
			year, season, ep  sql.NullInt64
			epEnd             sql.NullInt64
			pos, dur          sql.NullFloat64
			progressUpdatedAt sql.NullInt64
		)
		if err := rows.Scan(&it.ID, &it.InfoHash, &it.FileIndex, &it.Path, &it.Size, &it.Title,
			&year, &it.Kind, &season, &ep, &epEnd, &it.Pinned, &it.UserSet, &it.TitleID, &it.ThumbAt, &it.AddedAt,
			&pos, &dur, &progressUpdatedAt); err != nil {
			return nil, err
		}
		it.Year, it.Season, it.Episode, it.EpisodeEnd = intPtr(year), intPtr(season), intPtr(ep), intPtr(epEnd)
		if pos.Valid {
			it.Progress = &Progress{Position: pos.Float64, Duration: dur.Float64, UpdatedAt: progressUpdatedAt.Int64}
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// SetPinned sets whether an item is kept in the cache.
func (s *Store) SetPinned(id int64, pinned bool) error {
	res, err := s.db.Exec(`UPDATE items SET pinned = ? WHERE id = ?`, pinned, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// RetitleItem renames an item and moves it to the title for its new name,
// which is created when there is none. The item counts as set by the user
// from then on. A title left without items is deleted; its id is returned in
// gone.
func (s *Store) RetitleItem(id int64, name string, nameKey func(string) string, now int64) (gone []int64, err error) {
	it, err := s.Item(id)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	titleID, err := ensureTitle(tx, TitleKind(it.Kind), nameKey(name), name, it.Year, now)
	if err != nil {
		return nil, err
	}
	res, err := tx.Exec(`UPDATE items SET title = ?, title_id = ?, user_set = 1 WHERE id = ?`, name, titleID, id)
	if err != nil {
		return nil, err
	}
	if err := mustAffect(res); err != nil {
		return nil, err
	}
	if gone, err = pruneTitles(tx); err != nil {
		return nil, err
	}
	return gone, tx.Commit()
}

// SetEpisode makes an item an episode of a show: it takes the show's name
// and year and the given season and episode, and counts as set by the user
// from then on. ErrNotFound means the item or the show does not exist. A
// title left without items is deleted; its id is returned in gone.
func (s *Store) SetEpisode(id, showID int64, season, episode int, now int64) (gone []int64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`
		UPDATE items SET kind = 'episode', season = ?1, episode = ?2, episode_end = NULL, user_set = 1,
			title = (SELECT local_title FROM titles WHERE id = ?3),
			year = (SELECT local_year FROM titles WHERE id = ?3),
			title_id = ?3
		WHERE id = ?4 AND EXISTS (SELECT 1 FROM titles WHERE id = ?3 AND kind = ?5)`,
		season, episode, showID, id, Show)
	if err != nil {
		return nil, err
	}
	if err := mustAffect(res); err != nil {
		return nil, err
	}
	if gone, err = pruneTitles(tx); err != nil {
		return nil, err
	}
	return gone, tx.Commit()
}

// DeleteItem removes one item and reports how many items its torrent has
// left. When it was the last item of its title, the title goes too and its id
// is returned in gone.
func (s *Store) DeleteItem(id int64) (infoHash string, remaining int, gone []int64, err error) {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return "", 0, nil, err
	}
	defer tx.Rollback()
	err = tx.QueryRow(`DELETE FROM items WHERE id = ? RETURNING infohash`, id).Scan(&infoHash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil, ErrNotFound
	}
	if err != nil {
		return "", 0, nil, err
	}
	if err := tx.QueryRow(`SELECT COUNT(*) FROM items WHERE infohash = ?`, infoHash).Scan(&remaining); err != nil {
		return "", 0, nil, err
	}
	if gone, err = pruneTitles(tx); err != nil {
		return "", 0, nil, err
	}
	return infoHash, remaining, gone, tx.Commit()
}

// SetProgress records how far an item has been watched.
func (s *Store) SetProgress(id int64, p Progress) error {
	_, err := s.db.Exec(`
		INSERT INTO progress (item_id, position, duration, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (item_id) DO UPDATE SET
			position = excluded.position, duration = excluded.duration, updated_at = excluded.updated_at`,
		id, p.Position, p.Duration, p.UpdatedAt)
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return ErrNotFound
	}
	return err
}

// SetThumb records that an item's thumbnail was made at the given time.
func (s *Store) SetThumb(id, at int64) error {
	_, err := s.db.Exec(`UPDATE items SET thumb_at = ? WHERE id = ?`, at, id)
	return err
}

// Settings returns every stored setting.
func (s *Store) Settings() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// UpdateSettings stores and deletes settings in one transaction. A nil value
// deletes the key.
func (s *Store) UpdateSettings(changes map[string]*string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range changes {
		if v == nil {
			_, err = tx.Exec(`DELETE FROM settings WHERE key = ?`, k)
		} else {
			_, err = tx.Exec(`
				INSERT INTO settings (key, value) VALUES (?, ?)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value`, k, *v)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func mustAffect(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func intPtr(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}
