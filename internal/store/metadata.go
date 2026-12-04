package store

import (
	"database/sql"
	"encoding/json"
)

// Episode is the provider's metadata for one episode of a show.
type Episode struct {
	Season   int
	Episode  int
	Name     string
	Overview string
	// AirDate is YYYY-MM-DD, or "".
	AirDate string
	Runtime *int
	// Still is the provider's image path; "" means none on disk.
	Still string
}

// Credit is one cast member of a title.
type Credit struct {
	Position int
	Name     string
	Role     string
	// Photo is the provider's image path; "" means none on disk.
	Photo string
}

// Metadata is what a provider knows about a title.
type Metadata struct {
	Provider   string
	ProviderID int64
	Language   string
	Title      string
	Year       *int
	Overview   string
	Runtime    *int
	Genres     []string
	Rating     *float64
	Poster     string
	Backdrop   string
	Episodes   []Episode
	Cast       []Credit
}

// Episodes returns the known episodes of a show, in order.
func (s *Store) Episodes(titleID int64) ([]Episode, error) {
	rows, err := s.db.Query(`
		SELECT season, episode, name, overview, air_date, runtime, still
		FROM episodes WHERE title_id = ? ORDER BY season, episode`, titleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Episode{}
	for rows.Next() {
		var e Episode
		var runtime sql.NullInt64
		if err := rows.Scan(&e.Season, &e.Episode, &e.Name, &e.Overview, &e.AirDate, &runtime, &e.Still); err != nil {
			return nil, err
		}
		e.Runtime = intPtr(runtime)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Credits returns the cast of a title, in billing order.
func (s *Store) Credits(titleID int64) ([]Credit, error) {
	rows, err := s.db.Query(`SELECT position, name, role, photo FROM credits WHERE title_id = ? ORDER BY position`, titleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Credit{}
	for rows.Next() {
		var c Credit
		if err := rows.Scan(&c.Position, &c.Name, &c.Role, &c.Photo); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetMetadata stores what the provider knows about a title, replacing its
// episodes and cast, and sets its match state. A non-zero ifUpdatedAt makes
// it store nothing unless the title is unchanged since it was read at that
// time. ErrNotFound means the title is gone or changed.
func (s *Store) SetMetadata(id int64, m Metadata, state string, ifUpdatedAt, now int64) error {
	genres, err := json.Marshal(append([]string{}, m.Genres...))
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`
		UPDATE titles SET title = ?, year = ?, overview = ?, runtime = ?, genres = ?, rating = ?,
			poster = ?, backdrop = ?, provider = ?, provider_id = ?, match_state = ?, attempts = 0,
			attempted_at = ?, fetched_at = ?, language = ?, updated_at = ?
		WHERE id = ? AND (? = 0 OR updated_at = ?)`,
		m.Title, m.Year, m.Overview, m.Runtime, string(genres), m.Rating, m.Poster, m.Backdrop,
		m.Provider, m.ProviderID, state, now, now, m.Language, now, id, ifUpdatedAt, ifUpdatedAt)
	if err != nil {
		return err
	}
	if err := mustAffect(res); err != nil {
		return err
	}
	if err := clearDetails(tx, id); err != nil {
		return err
	}
	for _, e := range m.Episodes {
		_, err := tx.Exec(`
			INSERT INTO episodes (title_id, season, episode, name, overview, air_date, runtime, still)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT DO NOTHING`,
			id, e.Season, e.Episode, e.Name, e.Overview, e.AirDate, e.Runtime, e.Still)
		if err != nil {
			return err
		}
	}
	for i, c := range m.Cast {
		_, err := tx.Exec(`INSERT INTO credits (title_id, position, name, role, photo) VALUES (?, ?, ?, ?, ?)`,
			id, i, c.Name, c.Role, c.Photo)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func clearDetails(q querier, id int64) error {
	if _, err := q.Exec(`DELETE FROM episodes WHERE title_id = ?`, id); err != nil {
		return err
	}
	_, err := q.Exec(`DELETE FROM credits WHERE title_id = ?`, id)
	return err
}

// SetMatchState records a lookup that did not end in a match, unless the
// title changed since it was read at ifUpdatedAt (see SetMetadata).
func (s *Store) SetMatchState(id int64, state string, ifUpdatedAt, now int64) error {
	res, err := s.db.Exec(`
		UPDATE titles SET match_state = ?, attempts = attempts + 1, attempted_at = ?, updated_at = ?
		WHERE id = ? AND updated_at = ?`, state, now, now, id, ifUpdatedAt)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// ClearMetadata drops a title's metadata, so it shows its local name again,
// and sets its match state. keepProvider keeps which provider entry it
// points at, so that the metadata can be fetched again.
func (s *Store) ClearMetadata(id int64, state string, keepProvider bool, now int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`
		UPDATE titles SET title = local_title, year = local_year, overview = '', runtime = NULL,
			genres = '[]', rating = NULL, poster = '', backdrop = '', fetched_at = 0, language = '',
			attempts = 0, attempted_at = 0, match_state = ?,
			provider = CASE WHEN ? THEN provider ELSE '' END,
			provider_id = CASE WHEN ? THEN provider_id ELSE NULL END,
			updated_at = ?
		WHERE id = ?`, state, keepProvider, keepProvider, now, id)
	if err != nil {
		return err
	}
	if err := mustAffect(res); err != nil {
		return err
	}
	if err := clearDetails(tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

// RequestRefresh asks for a title's metadata to be fetched again: a matched
// title keeps its match and is fetched again, any other one is looked up
// again.
func (s *Store) RequestRefresh(id int64, now int64) error {
	res, err := s.db.Exec(`
		UPDATE titles SET language = '', attempts = 0, attempted_at = 0, updated_at = ?,
			match_state = CASE WHEN match_state IN (?, ?) THEN match_state ELSE ? END
		WHERE id = ?`, now, MatchAuto, MatchManual, MatchPending, id)
	if err != nil {
		return err
	}
	return mustAffect(res)
}

// RetryFailed puts every title whose lookup failed back in the queue.
func (s *Store) RetryFailed() error {
	_, err := s.db.Exec(`UPDATE titles SET match_state = ?, attempts = 0 WHERE match_state = ?`,
		MatchPending, MatchFailed)
	return err
}
