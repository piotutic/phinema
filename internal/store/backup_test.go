package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// v3Database makes a database as the last release left it, with one item.
func v3Database(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "phinema.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, step := range migrations[:releasedSteps] {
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

// schemaOf reports a database file's user_version and whether its items
// have the columns added after the last release.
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
	m, err := filepath.Glob(path + ".pre-*")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestNoBackupOfANewDatabase(t *testing.T) {
	s := openStore(t)
	if b := backups(t, s.path); len(b) != 0 {
		t.Errorf("backups of a new database: %v", b)
	}
}

// TestBackupBeforeUpgrade checks that a database of the last release is
// copied, as it was, before any step changes it, and only once.
func TestBackupBeforeUpgrade(t *testing.T) {
	path := v3Database(t)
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
	if got, err := s.EnsureBackup(); err != nil || got != want {
		t.Errorf("EnsureBackup = %q, %v; want the copy made on upgrade", got, err)
	}
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if b := backups(t, path); len(b) != 1 {
		t.Errorf("backups after a second start: %v", b)
	}
}

// TestBackupIgnoresStrangeFiles checks that a file that merely has the
// backup's name is neither trusted nor overwritten.
func TestBackupIgnoresStrangeFiles(t *testing.T) {
	path := v3Database(t)
	stray := path + ".pre-v3.bak"
	if err := os.WriteFile(stray, []byte("not ours"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.EnsureBackup()
	if err != nil || got == stray {
		t.Fatalf("EnsureBackup = %q, %v", got, err)
	}
	if v, _, n := schemaOf(t, got); v != 3 || n != 1 {
		t.Errorf("backup: version %d, %d items", v, n)
	}
	if data, _ := os.ReadFile(stray); string(data) != "not ours" {
		t.Error("a file that was not ours was overwritten")
	}
}

// TestBackupOfAnUpgradedDatabase checks the copy made when the database was
// upgraded before backups existed: stamped with the last release's version,
// which that release accepts, keeping the added columns.
func TestBackupOfAnUpgradedDatabase(t *testing.T) {
	s := openStore(t)
	add(t, s, "a", "Sintel", ip(2010), "movie", nil, nil)
	got, err := s.EnsureBackup()
	if err != nil {
		t.Fatal(err)
	}
	v, cols, n := schemaOf(t, got)
	// The last release refuses a version above its own number of steps.
	if v > releasedSteps || !cols || n != 1 {
		t.Errorf("backup: version %d, new columns %v, %d items", v, cols, n)
	}
	if again, _ := s.EnsureBackup(); again != got {
		t.Errorf("second EnsureBackup = %q, want %q", again, got)
	}
	// Restored, it opens with this release too, which upgrades it again.
	r, err := Open(got)
	if err != nil {
		t.Fatalf("opening the restored backup: %v", err)
	}
	if items := must(r.Items()); len(items) != 1 {
		t.Errorf("restored items = %+v", items)
	}
	r.Close()
	// Once forgotten, a new one is made beside the old one, which is kept.
	if err := s.ForgetBackup(); err != nil {
		t.Fatal(err)
	}
	next, err := s.EnsureBackup()
	if err != nil || next == got {
		t.Fatalf("after ForgetBackup: %q, %v", next, err)
	}
	if _, err := os.Stat(got); err != nil {
		t.Errorf("old backup removed: %v", err)
	}
}
