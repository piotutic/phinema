package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// backupKey holds, in the meta table, the backup recorded for this database:
// its file name relative to the database's directory, so moving the data
// directory keeps it.
const backupKey = "backup.path"

// Backups are never removed automatically: the owner deletes them once
// satisfied that an upgrade went well.

// hasItems reports whether a database, at any version, holds library items.
func hasItems(db *sql.DB) (bool, error) {
	var table bool
	err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'items')`).Scan(&table)
	if err != nil || !table {
		return false, err
	}
	var any bool
	err = db.QueryRow(`SELECT EXISTS (SELECT 1 FROM items)`).Scan(&any)
	return any, err
}

// writeBackup copies the database as it is now, at its own schema version,
// to "<path>.<name>.bak". A file of that name that is not this database's
// backup is left alone and a numbered name is used instead. The copy is
// written under a temporary name and renamed into place, so a backup file
// is never partial. It returns the copy's path.
func writeBackup(db *sql.DB, path, name string) (string, error) {
	dst := fmt.Sprintf("%s.%s.bak", path, name)
	for n := 1; ; n++ {
		if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
			break
		}
		dst = fmt.Sprintf("%s.%s.%d.bak", path, name, n)
	}
	tmp := dst + ".tmp"
	os.Remove(tmp)
	if _, err := db.Exec(`VACUUM INTO ?`, tmp); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return dst, nil
}

// recordBackup notes a backup of the database at path, so that only it is
// trusted.
func recordBackup(db *sql.DB, path, file string) error {
	rel, err := filepath.Rel(filepath.Dir(path), file)
	if err != nil {
		return err
	}
	_, err = db.Exec(`
		INSERT INTO meta (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, backupKey, rel)
	return err
}

// EnsureBackup returns the backup recorded for this database, making one
// named "<db>.<name>.bak" when there is none or its file is gone.
func (s *Store) EnsureBackup(name string) (string, error) {
	var rel string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, backupKey).Scan(&rel)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if rel != "" {
		file := filepath.Join(filepath.Dir(s.path), rel)
		if _, err := os.Stat(file); err == nil {
			return file, nil
		}
	}
	file, err := writeBackup(s.db, s.path, name)
	if err != nil {
		return "", err
	}
	return file, recordBackup(s.db, s.path, file)
}

// ForgetBackup stops trusting the recorded backup, once the changes it
// guarded are done; the next EnsureBackup makes a new one. The file stays.
func (s *Store) ForgetBackup() error {
	_, err := s.db.Exec(`DELETE FROM meta WHERE key = ?`, backupKey)
	return err
}
