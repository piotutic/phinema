package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
)

// releasedSteps is the number of migration steps of the last release. A
// backup is stamped with at most this version, so that release can open it:
// it refuses a database newer than its own steps, and the columns added
// since are ones it does not read. Raise it when a release ships new steps.
const releasedSteps = 3

// Where the backup recorded for this database is, in the meta table, and the
// schema version it holds.
const (
	backupPathKey    = "backup.path"
	backupVersionKey = "backup.version"
)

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

// writeBackup copies the database next to path as it is now, as
// "<path>.pre-v<N>.bak" where N is the schema version the copy holds (see
// releasedSteps). A file of that name that is not this database's backup is
// left alone and a numbered name is used instead. The copy is written under
// a temporary name and renamed into place, so a backup file is never partial.
func writeBackup(db *sql.DB, path string, version int) (string, error) {
	stamp := min(version, releasedSteps)
	dst := fmt.Sprintf("%s.pre-v%d.bak", path, stamp)
	for n := 1; ; n++ {
		if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
			break
		}
		dst = fmt.Sprintf("%s.pre-v%d.%d.bak", path, stamp, n)
	}
	tmp := dst + ".tmp"
	os.Remove(tmp)
	if _, err := db.Exec(`VACUUM INTO ?`, tmp); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if stamp != version {
		if err := setVersion(tmp, stamp); err != nil {
			os.Remove(tmp)
			return "", err
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return dst, nil
}

func setVersion(file string, version int) error {
	db, err := sql.Open("sqlite", "file:"+file)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version))
	return err
}

// recordBackup notes a backup of this database, so that only it is trusted.
func recordBackup(db *sql.DB, file string, version int) error {
	_, err := db.Exec(`
		INSERT INTO meta (key, value) VALUES (?, ?), (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		backupPathKey, file, backupVersionKey, strconv.Itoa(version))
	return err
}

// EnsureBackup returns the backup recorded for this database, making one
// when there is none or its file is gone. A backup made now holds the
// current data, stamped with the last release's schema version (see
// releasedSteps).
func (s *Store) EnsureBackup() (string, error) {
	var file string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, backupPathKey).Scan(&file)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if file != "" {
		if _, err := os.Stat(file); err == nil {
			return file, nil
		}
	}
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return "", err
	}
	if file, err = writeBackup(s.db, s.path, version); err != nil {
		return "", err
	}
	return file, recordBackup(s.db, file, min(version, releasedSteps))
}

// ForgetBackup stops trusting the recorded backup, once the changes it
// guarded are done; the next EnsureBackup makes a new one. The file stays.
func (s *Store) ForgetBackup() error {
	_, err := s.db.Exec(`DELETE FROM meta WHERE key IN (?, ?)`, backupPathKey, backupVersionKey)
	return err
}
