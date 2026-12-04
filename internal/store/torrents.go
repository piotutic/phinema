package store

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
