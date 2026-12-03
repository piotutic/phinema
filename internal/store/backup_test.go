package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// v3Database makes a database as the last release left it, with one item.
func v3Database(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "phinema.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, step := range migrations[:3] {
		if _, err := db.Exec(step); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`
		PRAGMA user_version = 3;
		INSERT INTO torrents (infohash, name, added_at) VALUES ('aa', 'Sintel', 1);
		INSERT INTO items (infohash, file_index, path, size, title, kind, added_at)
			VALUES ('aa', 0, 'Sintel (1).mp4', 1, 'Sintel (1)', 'movie', 1);`)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// schemaOf reports a database file's user_version, whether its items have
// the columns added after version 3, and how many items it holds.
func schemaOf(t *testing.T, path string) (version int, newColumns bool, items int) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('items') WHERE name = 'episode_end'`).Scan(&newColumns); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&items); err != nil {
		t.Fatal(err)
	}
	return version, newColumns, items
}

func backups(t *testing.T, path string) []string {
	t.Helper()
	m, err := filepath.Glob(path + ".*.bak")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// restore puts a backup in place of the database, as the owner would.
func restore(t *testing.T, backup, path string) {
	t.Helper()
	data, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(path + "-wal")
	os.Remove(path + "-shm")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNoBackupOfANewDatabase(t *testing.T) {
	s := openStore(t)
	if b := backups(t, s.path); len(b) != 0 {
		t.Errorf("backups of a new database: %v", b)
	}
}

// TestBackupBeforeUpgrade checks that a database of the last release is
// copied, as it was, before any step changes it, only once, and that the
// copy can be restored.
func TestBackupBeforeUpgrade(t *testing.T) {
	path := v3Database(t, t.TempDir())
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	want := path + ".pre-v3.bak"
	if b := backups(t, path); len(b) != 1 || b[0] != want {
		t.Fatalf("backups = %v, want [%s]", b, want)
	}
	// The release that made it can open it: same version, no new columns.
	if v, cols, n := schemaOf(t, want); v != 3 || cols || n != 1 {
		t.Errorf("backup: version %d, new columns %v, %d items", v, cols, n)
	}
	if got, err := s.EnsureBackup("pre-reparse-1"); err != nil || got != want {
		t.Errorf("EnsureBackup = %q, %v; want the copy made on upgrade", got, err)
	}
	s.Close()

	// Opened again at the new version: no second copy.
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if b := backups(t, path); len(b) != 1 {
		t.Errorf("backups after a second start: %v", b)
	}

	// Restored, it upgrades again, and its files are due to be read again.
	restore(t, want, path)
	if s, err = Open(path); err != nil {
		t.Fatalf("opening the restored backup: %v", err)
	}
	defer s.Close()
	if tor := must(s.Torrents()); len(tor) != 1 || tor[0].ParsedWith != 0 {
		t.Errorf("restored torrents = %+v", tor)
	}
}

// TestBackupFollowsTheDataDirectory checks that the record of the backup
// survives moving the database and its copy elsewhere.
func TestBackupFollowsTheDataDirectory(t *testing.T) {
	old := t.TempDir()
	path := v3Database(t, old)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	moved := filepath.Join(t.TempDir(), "data")
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	s, err = Open(filepath.Join(moved, "phinema.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.EnsureBackup("pre-reparse-1")
	if want := filepath.Join(moved, "phinema.db.pre-v3.bak"); err != nil || got != want {
		t.Errorf("EnsureBackup = %q, %v; want %q", got, err, want)
	}
}

// TestBackupIgnoresStrangeFiles checks that a file that merely has the
// backup's name is neither trusted nor overwritten.
func TestBackupIgnoresStrangeFiles(t *testing.T) {
	path := v3Database(t, t.TempDir())
	stray := path + ".pre-v3.bak"
	if err := os.WriteFile(stray, []byte("not ours"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.EnsureBackup("pre-reparse-1")
	if err != nil || got != path+".pre-v3.1.bak" {
		t.Fatalf("EnsureBackup = %q, %v", got, err)
	}
	if v, _, n := schemaOf(t, got); v != 3 || n != 1 {
		t.Errorf("backup: version %d, %d items", v, n)
	}
	if data, _ := os.ReadFile(stray); string(data) != "not ours" {
		t.Error("a file that was not ours was overwritten")
	}
}

// TestBackupBeforeReparse checks the copy made before reading file names
// again: at the current version, opening cleanly, and made anew once the
// recorded one is forgotten, keeping the old one.
func TestBackupBeforeReparse(t *testing.T) {
	s := openStore(t)
	add(t, s, "a", "Sintel", ip(2010), "movie", nil, nil)
	got, err := s.EnsureBackup("pre-reparse-1")
	if err != nil || got != s.path+".pre-reparse-1.bak" {
		t.Fatalf("EnsureBackup = %q, %v", got, err)
	}
	if v, cols, n := schemaOf(t, got); v != len(migrations) || !cols || n != 1 {
		t.Errorf("backup: version %d, new columns %v, %d items", v, cols, n)
	}
	b, err := Open(got)
	if err != nil {
		t.Fatalf("opening the backup: %v", err)
	}
	b.Close()
	if again, _ := s.EnsureBackup("pre-reparse-1"); again != got {
		t.Errorf("second EnsureBackup = %q, want %q", again, got)
	}
	if err := s.ForgetBackup(); err != nil {
		t.Fatal(err)
	}
	next, err := s.EnsureBackup("pre-reparse-2")
	if err != nil || next != s.path+".pre-reparse-2.bak" {
		t.Fatalf("after ForgetBackup: %q, %v", next, err)
	}
	if _, err := os.Stat(got); err != nil {
		t.Errorf("old backup removed: %v", err)
	}
}
