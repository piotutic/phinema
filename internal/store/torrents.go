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
	// Seeders and Leechers are what its trackers last said (see SetSwarm);
	// Seeders is -1 when that check got no answer. SwarmAt is when it was
	// checked, 0 for never.
	Seeders, Leechers int
	SwarmAt           int64
	// Speed is how fast it last downloaded, in bytes per second; 0 when
	// unknown.
	Speed int64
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

// SetSwarm records what a torrent's trackers said of its swarm at a time;
// seeders is -1 when they gave no answer. A torrent deleted meanwhile is no
// error: there is nothing left to record.
func (s *Store) SetSwarm(infoHash string, seeders, leechers int, at int64) error {
	_, err := s.db.Exec(`UPDATE torrents SET seeders = ?, leechers = ?, swarm_at = ? WHERE infohash = ?`,
		seeders, leechers, at, infoHash)
	return err
}

// SetSpeed records how fast a torrent last downloaded, in bytes per second.
// Like SetSwarm, it ignores a torrent deleted meanwhile.
func (s *Store) SetSpeed(infoHash string, speed int64) error {
	_, err := s.db.Exec(`UPDATE torrents SET speed = ? WHERE infohash = ?`, speed, infoHash)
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
	rows, err := s.db.Query(`SELECT infohash, name, magnet, metainfo, added_at, parsed_with,
		seeders, leechers, swarm_at, speed FROM torrents `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Torrent
	for rows.Next() {
		var t Torrent
		if err := rows.Scan(&t.InfoHash, &t.Name, &t.Magnet, &t.MetaInfo, &t.AddedAt, &t.ParsedWith,
			&t.Seeders, &t.Leechers, &t.SwarmAt, &t.Speed); err != nil {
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
