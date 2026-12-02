package store

import (
	"database/sql"
	"errors"
	"strings"
)

// Media is what is known about an item's file from probing it.
type Media struct {
	// Probe is ffprobe's JSON output.
	Probe    []byte
	ProbedAt int64
	// SubtitlesAt is when the embedded text subtitles were extracted; 0 when
	// they have not been.
	SubtitlesAt int64
}

// Media returns the probe result of an item, or ErrNotFound when it has not
// been probed.
func (s *Store) Media(itemID int64) (Media, error) {
	var m Media
	err := s.db.QueryRow(`SELECT probe, probed_at, subs_at FROM media WHERE item_id = ?`, itemID).
		Scan(&m.Probe, &m.ProbedAt, &m.SubtitlesAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Media{}, ErrNotFound
	}
	return m, err
}

// SetProbe stores the probe result of an item.
func (s *Store) SetProbe(itemID int64, probe []byte, at int64) error {
	_, err := s.db.Exec(`
		INSERT INTO media (item_id, probe, probed_at) VALUES (?, ?, ?)
		ON CONFLICT (item_id) DO UPDATE SET probe = excluded.probe, probed_at = excluded.probed_at`,
		itemID, probe, at)
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return ErrNotFound
	}
	return err
}

// SetSubtitlesExtracted records when an item's embedded subtitles were
// extracted.
func (s *Store) SetSubtitlesExtracted(itemID, at int64) error {
	res, err := s.db.Exec(`UPDATE media SET subs_at = ? WHERE item_id = ?`, at, itemID)
	if err != nil {
		return err
	}
	return mustAffect(res)
}
