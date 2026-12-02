// Package store is the SQLite database: torrents, library items, watch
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

const schema = `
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
);
`

// Torrent is a torrent the library knows about. MetaInfo is nil until its
// metadata has been fetched.
type Torrent struct {
	InfoHash string
	Name     string
	Magnet   string
	MetaInfo []byte
	AddedAt  int64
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
	Pinned    bool
	// ThumbAt is when the thumbnail was made; 0 means there is none.
	ThumbAt  int64
	AddedAt  int64
	Progress *Progress
}

// Store wraps the database handle.
type Store struct {
	db *sql.DB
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
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	return &Store{db: db}, nil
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
	rows, err := s.db.Query(`SELECT infohash, name, magnet, metainfo, added_at FROM torrents `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Torrent
	for rows.Next() {
		var t Torrent
		if err := rows.Scan(&t.InfoHash, &t.Name, &t.Magnet, &t.MetaInfo, &t.AddedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteTorrent removes a torrent with its items and their progress.
func (s *Store) DeleteTorrent(infoHash string) error {
	res, err := s.db.Exec(`DELETE FROM torrents WHERE infohash = ?`, infoHash)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// AddItems inserts items, skipping any (infohash, file_index) already there.
func (s *Store) AddItems(items []Item) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, it := range items {
		_, err := tx.Exec(`
			INSERT INTO items (infohash, file_index, path, size, title, year, kind, season, episode, added_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (infohash, file_index) DO NOTHING`,
			it.InfoHash, it.FileIndex, it.Path, it.Size, it.Title, it.Year, it.Kind,
			it.Season, it.Episode, it.AddedAt)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

const itemQuery = `
	SELECT i.id, i.infohash, i.file_index, i.path, i.size, i.title, i.year, i.kind,
	       i.season, i.episode, i.pinned, i.thumb_at, i.added_at,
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
			pos, dur          sql.NullFloat64
			progressUpdatedAt sql.NullInt64
		)
		if err := rows.Scan(&it.ID, &it.InfoHash, &it.FileIndex, &it.Path, &it.Size, &it.Title,
			&year, &it.Kind, &season, &ep, &it.Pinned, &it.ThumbAt, &it.AddedAt,
			&pos, &dur, &progressUpdatedAt); err != nil {
			return nil, err
		}
		it.Year, it.Season, it.Episode = intPtr(year), intPtr(season), intPtr(ep)
		if pos.Valid {
			it.Progress = &Progress{Position: pos.Float64, Duration: dur.Float64, UpdatedAt: progressUpdatedAt.Int64}
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ItemPatch holds the item fields a user may change; nil leaves one as it is.
type ItemPatch struct {
	Title  *string
	Pinned *bool
}

// UpdateItem applies a patch.
func (s *Store) UpdateItem(id int64, p ItemPatch) error {
	var sets []string
	var args []any
	if p.Title != nil {
		sets = append(sets, "title = ?")
		args = append(args, *p.Title)
	}
	if p.Pinned != nil {
		sets = append(sets, "pinned = ?")
		args = append(args, *p.Pinned)
	}
	if len(sets) == 0 {
		_, err := s.Item(id)
		return err
	}
	args = append(args, id)
	res, err := s.db.Exec(`UPDATE items SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// DeleteItem removes one item and reports how many items its torrent has left.
func (s *Store) DeleteItem(id int64) (infoHash string, remaining int, err error) {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	err = tx.QueryRow(`DELETE FROM items WHERE id = ? RETURNING infohash`, id).Scan(&infoHash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	if err != nil {
		return "", 0, err
	}
	if err := tx.QueryRow(`SELECT COUNT(*) FROM items WHERE infohash = ?`, infoHash).Scan(&remaining); err != nil {
		return "", 0, err
	}
	return infoHash, remaining, tx.Commit()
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
