package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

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
		titleID, err := ensureTitle(tx, titleKind(it.Kind), nameKey(it.Title), it.Title, it.Year, it.AddedAt)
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
		titleID, err := ensureTitle(tx, titleKind(it.Kind), nameKey(it.Title), it.Title, it.Year, now)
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
		titleID, err := ensureTitle(tx, titleKind(it.Kind), nameKey(it.Title), it.Title, it.Year, now)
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
	titleID, err := ensureTitle(tx, titleKind(it.Kind), nameKey(name), name, it.Year, now)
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
