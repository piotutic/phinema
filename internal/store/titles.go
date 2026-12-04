package store

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// Title kinds.
const (
	Movie = "movie"
	Show  = "show"
)

// Match states of a title.
const (
	// MatchPending titles wait for the metadata worker.
	MatchPending = "pending"
	// MatchAuto titles were matched by the worker.
	MatchAuto = "matched"
	// MatchManual titles were matched by the user; the worker refreshes their
	// metadata but never changes which entry they point at.
	MatchManual = "manual"
	// MatchNone titles were looked up without a confident result.
	MatchNone = "none"
	// MatchFailed titles could not be looked up because of an error.
	MatchFailed = "failed"
	// MatchOff titles were unmatched by the user and keep their parsed name.
	MatchOff = "unmatched"
)

// titleKind is the kind of title an item of the given kind belongs to.
func titleKind(itemKind string) string {
	if itemKind == "episode" {
		return Show
	}
	return Movie
}

// Title is a movie, or a show whose items are its episodes. Its display
// fields (Title, Year and the metadata) come from the metadata provider once
// it is matched, and from LocalTitle and LocalYear until then.
type Title struct {
	ID   int64
	Kind string
	// LocalTitle and LocalYear are parsed from file names, or set by the user.
	LocalTitle string
	LocalYear  *int
	Title      string
	Year       *int
	Overview   string
	// Runtime is in minutes; for a show, a typical episode's.
	Runtime *int
	Genres  []string
	// Rating is the provider's average vote, from 0 to 10.
	Rating *float64
	// Poster and Backdrop are the provider's image paths, such as
	// "/abc.jpg"; "" means there is no image on disk.
	Poster     string
	Backdrop   string
	Provider   string
	ProviderID *int64
	Match      string
	// Attempts counts failed or fruitless lookups since the last success.
	Attempts    int
	AttemptedAt int64
	// FetchedAt is when the metadata was fetched; 0 means there is none.
	FetchedAt int64
	// Language is the language the metadata was fetched in. It is cleared to
	// ask for the metadata to be fetched again.
	Language  string
	CreatedAt int64
	UpdatedAt int64

	// Counts, from the title's items and known episodes.
	ItemCount int
	// AddedAt is when the title's newest item was added.
	AddedAt int64
	// SeasonCount and EpisodeCount count the seasons and episodes known from
	// the provider or from files; AvailableCount the episodes with a file.
	SeasonCount    int
	EpisodeCount   int
	AvailableCount int
}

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

type querier interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// ensureTitle returns the title a file with the given parsed name and year
// belongs to, creating it when there is none. Titles of one kind with the
// same name key are told apart by year:
//
//   - With a year, the title with that year is used. Failing that, a title of
//     that name without a year takes the year and is used, so a show whose
//     first file named no year and whose next one did stays one title.
//   - Without a year, the only title of that name is used whatever its year.
//     When there are several (a remake), the one without a year is used, or
//     a new one without a year is made: guessing would merge two films.
func ensureTitle(q querier, kind, key, name string, year *int, now int64) (int64, error) {
	rows, err := q.Query(`SELECT id, local_year FROM titles WHERE kind = ? AND name_key = ? ORDER BY id`, kind, key)
	if err != nil {
		return 0, err
	}
	type candidate struct {
		id   int64
		year *int
	}
	var found []candidate
	for rows.Next() {
		var c candidate
		var y sql.NullInt64
		if err := rows.Scan(&c.id, &y); err != nil {
			rows.Close()
			return 0, err
		}
		c.year = intPtr(y)
		found = append(found, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	if year != nil {
		for _, c := range found {
			if c.year != nil && *c.year == *year {
				return c.id, nil
			}
		}
		for _, c := range found {
			if c.year == nil {
				// The year helps the lookup, so a title that found nothing
				// before is tried again.
				_, err := q.Exec(`
					UPDATE titles SET local_year = ?,
						year = CASE WHEN fetched_at = 0 THEN ? ELSE year END,
						match_state = CASE WHEN match_state IN (?, ?) THEN ? ELSE match_state END,
						attempts = 0, updated_at = ?
					WHERE id = ?`,
					*year, *year, MatchNone, MatchFailed, MatchPending, now, c.id)
				return c.id, err
			}
		}
	} else {
		if len(found) == 1 {
			return found[0].id, nil
		}
		for _, c := range found {
			if c.year == nil {
				return c.id, nil
			}
		}
	}
	var id int64
	err = q.QueryRow(`
		INSERT INTO titles (kind, name_key, local_title, local_year, title, year, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		kind, key, name, year, name, year, now, now).Scan(&id)
	return id, err
}

// HasTitle reports whether a title of a kind with the name key exists.
func (s *Store) HasTitle(kind, key string) (bool, error) {
	var ok bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM titles WHERE kind = ? AND name_key = ?)`, kind, key).Scan(&ok)
	return ok, err
}

// pruneTitles deletes the titles that have no items and returns their ids.
func pruneTitles(q querier) ([]int64, error) {
	rows, err := q.Query(`
		DELETE FROM titles WHERE NOT EXISTS (SELECT 1 FROM items WHERE items.title_id = titles.id)
		RETURNING id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var gone []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		gone = append(gone, id)
	}
	return gone, rows.Err()
}

const titleQuery = `
	SELECT id, kind, local_title, local_year, title, year, overview, runtime, genres, rating,
	       poster, backdrop, provider, provider_id, match_state, attempts, attempted_at,
	       fetched_at, language, created_at, updated_at
	FROM titles `

// Titles returns every title, in no particular order.
func (s *Store) Titles() ([]Title, error) {
	return s.titles(0)
}

// Title returns one title.
func (s *Store) Title(id int64) (Title, error) {
	ts, err := s.titles(id)
	if err != nil {
		return Title{}, err
	}
	if len(ts) == 0 {
		return Title{}, ErrNotFound
	}
	return ts[0], nil
}

// titles reads one title, or all of them when id is 0, with their counts.
func (s *Store) titles(id int64) ([]Title, error) {
	where, args := "", []any{}
	if id != 0 {
		where, args = "WHERE id = ?", []any{id}
	}
	rows, err := s.db.Query(titleQuery+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Title{}
	for rows.Next() {
		var (
			t                        Title
			localYear, year, runtime sql.NullInt64
			providerID               sql.NullInt64
			rating                   sql.NullFloat64
			genres                   string
		)
		if err := rows.Scan(&t.ID, &t.Kind, &t.LocalTitle, &localYear, &t.Title, &year, &t.Overview,
			&runtime, &genres, &rating, &t.Poster, &t.Backdrop, &t.Provider, &providerID, &t.Match,
			&t.Attempts, &t.AttemptedAt, &t.FetchedAt, &t.Language, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		t.LocalYear, t.Year, t.Runtime = intPtr(localYear), intPtr(year), intPtr(runtime)
		if providerID.Valid {
			t.ProviderID = &providerID.Int64
		}
		if rating.Valid {
			t.Rating = &rating.Float64
		}
		if err := json.Unmarshal([]byte(genres), &t.Genres); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, s.countTitles(out, where, args)
}

// countTitles fills in the counts of the given titles. where and args select
// the same titles by title_id, or all of them.
func (s *Store) countTitles(ts []Title, where string, args []any) error {
	byID := make(map[int64]*Title, len(ts))
	for i := range ts {
		byID[ts[i].ID] = &ts[i]
	}
	type episodeKey struct {
		title         int64
		season, epNum int
	}
	known := map[episodeKey]bool{} // true when a file exists
	filter := ""
	if where != "" {
		filter = "AND title_id = ?"
	}

	rows, err := s.db.Query(`SELECT title_id, season, episode, episode_end, added_at FROM items WHERE title_id IS NOT NULL `+filter, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var (
			titleID, addedAt int64
			season, ep, end  sql.NullInt64
		)
		if err := rows.Scan(&titleID, &season, &ep, &end, &addedAt); err != nil {
			rows.Close()
			return err
		}
		t := byID[titleID]
		if t == nil {
			continue
		}
		t.ItemCount++
		t.AddedAt = max(t.AddedAt, addedAt)
		if season.Valid && ep.Valid {
			// A file of several episodes has each of them.
			last := max(ep.Int64, end.Int64)
			for n := ep.Int64; n <= last; n++ {
				known[episodeKey{titleID, int(season.Int64), int(n)}] = true
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	rows, err = s.db.Query(`SELECT title_id, season, episode FROM episodes WHERE 1 `+filter, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k episodeKey
		if err := rows.Scan(&k.title, &k.season, &k.epNum); err != nil {
			rows.Close()
			return err
		}
		if !known[k] {
			known[k] = false
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	seasons := map[episodeKey]bool{}
	for k, available := range known {
		t := byID[k.title]
		if t == nil {
			continue
		}
		t.EpisodeCount++
		if available {
			t.AvailableCount++
		}
		if s := (episodeKey{k.title, k.season, 0}); !seasons[s] {
			seasons[s] = true
			t.SeasonCount++
		}
	}
	return nil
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

// ItemSeasons returns the seasons a show has files for.
func (s *Store) ItemSeasons(titleID int64) (map[int]bool, error) {
	rows, err := s.db.Query(`SELECT DISTINCT season FROM items WHERE title_id = ? AND season IS NOT NULL`, titleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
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

// RenameTitle sets a title's local name and year and drops its match, so it
// is looked up again under the new name. When another title of the same kind
// already has that name and year, the items move there instead and the
// renamed title is deleted. It returns the id of the title the items now
// belong to.
func (s *Store) RenameTitle(id int64, name, key string, year *int, now int64) (int64, error) {
	t, err := s.Title(id)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var target int64
	err = tx.QueryRow(`
		SELECT id FROM titles
		WHERE kind = ? AND name_key = ? AND local_year IS ? AND id != ?
		ORDER BY id LIMIT 1`, t.Kind, key, year, id).Scan(&target)
	switch {
	case err == nil:
		if _, err := tx.Exec(`UPDATE items SET title_id = ? WHERE title_id = ?`, target, id); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`DELETE FROM titles WHERE id = ?`, id); err != nil {
			return 0, err
		}
		return target, tx.Commit()
	case !errors.Is(err, sql.ErrNoRows):
		return 0, err
	}
	_, err = tx.Exec(`
		UPDATE titles SET local_title = ?, local_year = ?, name_key = ?, title = ?, year = ?,
			overview = '', runtime = NULL, genres = '[]', rating = NULL, poster = '', backdrop = '',
			provider = '', provider_id = NULL, match_state = ?, attempts = 0, attempted_at = 0,
			fetched_at = 0, language = '', updated_at = ?
		WHERE id = ?`, name, year, key, name, year, MatchPending, now, id)
	if err != nil {
		return 0, err
	}
	if err := clearDetails(tx, id); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}
