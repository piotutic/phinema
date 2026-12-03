package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// oldSchema is the schema as it was before migrations existed.
const oldSchema = `
CREATE TABLE IF NOT EXISTS torrents (
	infohash  TEXT PRIMARY KEY,
	name      TEXT NOT NULL DEFAULT '',
	magnet    TEXT NOT NULL DEFAULT '',
	metainfo  BLOB,
	added_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS items (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	infohash   TEXT NOT NULL REFERENCES torrents(infohash) ON DELETE CASCADE,
	file_index INTEGER NOT NULL,
	path       TEXT NOT NULL,
	size       INTEGER NOT NULL,
	title      TEXT NOT NULL,
	year       INTEGER,
	kind       TEXT NOT NULL,
	season     INTEGER,
	episode    INTEGER,
	pinned     INTEGER NOT NULL DEFAULT 0,
	thumb_at   INTEGER NOT NULL DEFAULT 0,
	added_at   INTEGER NOT NULL,
	UNIQUE (infohash, file_index)
);
CREATE TABLE IF NOT EXISTS progress (
	item_id    INTEGER PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
	position   REAL NOT NULL,
	duration   REAL NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);`

var nameKey = strings.ToLower

func openStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "phinema.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func ip(n int) *int { return &n }

// TestMigrateOldSchema upgrades a database made before titles existed: the
// data stays, and AssignTitles groups the old items.
func TestMigrateOldSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phinema.db")
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(oldSchema + `
		INSERT INTO torrents (infohash, name, added_at) VALUES ('aa', 'Pioneer One', 100), ('bb', 'Sintel', 200);
		INSERT INTO items (infohash, file_index, path, size, title, year, kind, season, episode, pinned, added_at) VALUES
			('aa', 0, 'Pioneer.One.S01E01.mp4', 10, 'Pioneer One', NULL, 'episode', 1, 1, 1, 100),
			('aa', 1, 'Pioneer.One.S01E02.mp4', 10, 'Pioneer One', NULL, 'episode', 1, 2, 0, 100),
			('bb', 0, 'Sintel.2010.mp4', 10, 'Sintel', 2010, 'movie', NULL, NULL, 0, 200);
		INSERT INTO progress (item_id, position, duration, updated_at) VALUES (1, 30, 60, 150);
		INSERT INTO settings (key, value) VALUES ('cache.limit_gb', '5');`)
	if err != nil {
		t.Fatal(err)
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var version int
	s.db.QueryRow(`PRAGMA user_version`).Scan(&version)
	if version != len(migrations) {
		t.Fatalf("user_version = %d, want %d", version, len(migrations))
	}
	items, err := s.Items()
	if err != nil || len(items) != 3 {
		t.Fatalf("items after upgrade: %d, %v", len(items), err)
	}
	for _, it := range items {
		if it.TitleID != 0 {
			t.Fatalf("item %d has a title before AssignTitles", it.ID)
		}
		if it.ID == 1 && (!it.Pinned || it.Progress == nil || it.Progress.Position != 30) {
			t.Errorf("old item data lost: %+v", it)
		}
	}
	if settings, _ := s.Settings(); settings["cache.limit_gb"] != "5" {
		t.Errorf("settings lost: %v", settings)
	}

	n, err := s.AssignTitles(nameKey, 300)
	if err != nil || n != 3 {
		t.Fatalf("AssignTitles = %d, %v", n, err)
	}
	titles, err := s.Titles()
	if err != nil {
		t.Fatal(err)
	}
	if len(titles) != 2 {
		t.Fatalf("titles = %+v", titles)
	}
	for _, ti := range titles {
		switch ti.Kind {
		case Show:
			if ti.Title != "Pioneer One" || ti.ItemCount != 2 || ti.SeasonCount != 1 || ti.EpisodeCount != 2 ||
				ti.AvailableCount != 2 || ti.Match != MatchPending || ti.AddedAt != 100 {
				t.Errorf("show = %+v", ti)
			}
		case Movie:
			if ti.Title != "Sintel" || *ti.Year != 2010 || ti.ItemCount != 1 {
				t.Errorf("movie = %+v", ti)
			}
		}
	}
	if n, _ := s.AssignTitles(nameKey, 300); n != 0 {
		t.Errorf("second AssignTitles assigned %d", n)
	}

	// Opening again runs no step twice.
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	if titles, _ := s.Titles(); len(titles) != 2 {
		t.Errorf("titles after reopening: %d", len(titles))
	}
}

func TestNewerSchemaRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phinema.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.db.Exec(`PRAGMA user_version = 99`)
	s.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("opening a newer database: %v", err)
	}
}

// add stores one item in its own torrent and returns its title id.
func add(t *testing.T, s *Store, hash, title string, year *int, kind string, season, episode *int) int64 {
	t.Helper()
	if err := s.AddTorrent(Torrent{InfoHash: hash, AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	err := s.AddItems([]Item{{InfoHash: hash, Path: hash + ".mp4", Size: 1, Title: title, Year: year,
		Kind: kind, Season: season, Episode: episode, AddedAt: 1}}, nameKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range must(s.Items()) {
		if it.InfoHash == hash {
			return it.TitleID
		}
	}
	t.Fatal("item not stored")
	return 0
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestGrouping(t *testing.T) {
	s := openStore(t)
	// Episodes of one show, with and without a year, are one title.
	e1 := add(t, s, "e1", "Pioneer One", nil, "episode", ip(1), ip(1))
	e2 := add(t, s, "e2", "PIONEER ONE", nil, "episode", ip(1), ip(2))
	e3 := add(t, s, "e3", "Pioneer One", ip(2010), "episode", ip(1), ip(3))
	e4 := add(t, s, "e4", "Pioneer One", nil, "episode", ip(1), ip(4))
	if e1 != e2 || e1 != e3 || e1 != e4 {
		t.Fatalf("episodes split: %d %d %d %d", e1, e2, e3, e4)
	}
	show := must(s.Title(e1))
	if show.Kind != Show || show.LocalYear == nil || *show.LocalYear != 2010 || show.Year == nil || show.EpisodeCount != 4 {
		t.Errorf("show = %+v", show)
	}

	// A movie of the same name is a different title.
	m := add(t, s, "m1", "Pioneer One", nil, "movie", nil, nil)
	if m == e1 {
		t.Error("a movie joined a show")
	}

	// Two files of one film are one title; a remake is another.
	d1 := add(t, s, "d1", "Charade", ip(1963), "movie", nil, nil)
	d2 := add(t, s, "d2", "Charade", ip(1963), "movie", nil, nil)
	d3 := add(t, s, "d3", "Charade", ip(2023), "movie", nil, nil)
	if d1 != d2 || d1 == d3 {
		t.Fatalf("charade titles %d %d %d", d1, d2, d3)
	}
	// Without a year and with two candidates, neither is guessed.
	d4 := add(t, s, "d4", "Charade", nil, "movie", nil, nil)
	if d4 == d1 || d4 == d3 {
		t.Fatalf("year-less file joined a dated title")
	}
	// The next year-less one joins that year-less title.
	if d5 := add(t, s, "d5", "Charade", nil, "movie", nil, nil); d5 != d4 {
		t.Fatalf("year-less files split")
	}
	if n := len(must(s.Titles())); n != 5 {
		t.Errorf("%d titles, want 5", n)
	}
}

// TestDoubleEpisodeCounts checks that a file of two episodes keeps its last
// episode and counts as both.
func TestDoubleEpisodeCounts(t *testing.T) {
	s := openStore(t)
	if err := s.AddTorrent(Torrent{InfoHash: "p", AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	err := s.AddItems([]Item{
		{InfoHash: "p", FileIndex: 0, Path: "a.mkv", Size: 1, Title: "Pioneer One", Kind: "episode",
			Season: ip(1), Episode: ip(1), EpisodeEnd: ip(2), AddedAt: 1},
		{InfoHash: "p", FileIndex: 1, Path: "b.mkv", Size: 1, Title: "Pioneer One", Kind: "episode",
			Season: ip(1), Episode: ip(3), AddedAt: 1},
	}, nameKey)
	if err != nil {
		t.Fatal(err)
	}
	items := must(s.Items())
	byIndex := map[int]Item{}
	for _, it := range items {
		byIndex[it.FileIndex] = it
	}
	if e := byIndex[0].EpisodeEnd; e == nil || *e != 2 {
		t.Errorf("end episode = %v, want 2", e)
	}
	if byIndex[1].EpisodeEnd != nil {
		t.Errorf("single episode has an end: %v", *byIndex[1].EpisodeEnd)
	}
	show := must(s.Title(byIndex[0].TitleID))
	if show.EpisodeCount != 3 || show.AvailableCount != 3 || show.ItemCount != 2 {
		t.Errorf("show = %+v", show)
	}
}

// TestReparse moves items to the titles of a new reading of their names and
// keeps what hangs off their ids.
func TestReparse(t *testing.T) {
	s := openStore(t)
	show := add(t, s, "a", "Pioneer One", nil, "episode", ip(2), ip(1))
	if err := s.AddTorrent(Torrent{InfoHash: "b", AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	err := s.AddItems([]Item{
		{InfoHash: "b", FileIndex: 0, Path: "Pioneer One - 101.avi", Size: 1, Title: "Pioneer One - 101", Kind: "movie", AddedAt: 1},
		{InfoHash: "b", FileIndex: 1, Path: "Sintel.mkv", Size: 1, Title: "Sintel", Kind: "movie", AddedAt: 1},
	}, nameKey)
	if err != nil {
		t.Fatal(err)
	}
	var moved Item
	for _, it := range must(s.Items()) {
		if it.Path == "Pioneer One - 101.avi" {
			moved = it
		}
	}
	old := moved.TitleID
	if err := s.SetPinned(moved.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetProgress(moved.ID, Progress{Position: 5, Duration: 10, UpdatedAt: 2}); err != nil {
		t.Fatal(err)
	}

	moved.Title, moved.Kind, moved.Season, moved.Episode, moved.EpisodeEnd = "Pioneer One", "episode", ip(1), ip(1), ip(2)
	gone, err := s.Reparse("b", []Item{moved}, nil, 3, nameKey, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(gone) != 1 || gone[0] != old {
		t.Errorf("gone = %v, want [%d]", gone, old)
	}
	got := must(s.Item(moved.ID))
	if got.TitleID != show || got.Kind != "episode" || *got.Season != 1 || *got.EpisodeEnd != 2 ||
		!got.Pinned || got.Progress == nil || got.Progress.Position != 5 || got.UserSet {
		t.Errorf("item = %+v", got)
	}
	if tor := must(s.Torrent("b")); tor.ParsedWith != 3 {
		t.Errorf("parsed with %d, want 3", tor.ParsedWith)
	}
	if tor := must(s.Torrent("a")); tor.ParsedWith != 0 {
		t.Errorf("other torrent parsed with %d", tor.ParsedWith)
	}
	if n := len(must(s.Titles())); n != 2 {
		t.Errorf("%d titles, want 2", n)
	}

	// Renaming an item marks it as set by the user.
	if _, err := s.RetitleItem(moved.ID, "Pioneer Two", nameKey, 6); err != nil {
		t.Fatal(err)
	}
	if !must(s.Item(moved.ID)).UserSet {
		t.Error("renamed item not marked as set by the user")
	}
}

// TestBackup copies the database to a file that opens as a store.
func TestBackup(t *testing.T) {
	s := openStore(t)
	add(t, s, "a", "Sintel", ip(2010), "movie", nil, nil)
	dst := s.Path() + ".bak"
	if err := s.Backup(dst); err != nil {
		t.Fatal(err)
	}
	b, err := Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if items := must(b.Items()); len(items) != 1 || items[0].Title != "Sintel" {
		t.Errorf("backup items = %+v", items)
	}
	if err := s.Backup(dst); err == nil {
		t.Error("a backup overwrote an existing file")
	}
}

// TestSetEpisode makes a film's file an episode of a show.
func TestSetEpisode(t *testing.T) {
	s := openStore(t)
	show := add(t, s, "a", "Pioneer One", ip(2010), "episode", ip(1), ip(1))
	film := add(t, s, "b", "Pioneer One - 102 - Quarantine", nil, "movie", nil, nil)
	var id int64
	for _, it := range must(s.Items()) {
		if it.InfoHash == "b" {
			id = it.ID
		}
	}
	gone, err := s.SetEpisode(id, show, 1, 2, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(gone) != 1 || gone[0] != film {
		t.Errorf("gone = %v, want [%d]", gone, film)
	}
	it := must(s.Item(id))
	if it.TitleID != show || it.Kind != "episode" || it.Title != "Pioneer One" || *it.Year != 2010 ||
		*it.Season != 1 || *it.Episode != 2 || it.EpisodeEnd != nil || !it.UserSet {
		t.Errorf("item = %+v", it)
	}
	if ti := must(s.Title(show)); ti.AvailableCount != 2 {
		t.Errorf("show = %+v", ti)
	}
	if _, err := s.SetEpisode(id, 9999, 1, 1, 5); !errors.Is(err, ErrNotFound) {
		t.Errorf("to a missing show: %v", err)
	}
	if _, err := s.SetEpisode(9999, show, 1, 1, 5); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing item: %v", err)
	}
}

func TestRetitleAndDeleteRemoveEmptyTitles(t *testing.T) {
	s := openStore(t)
	old := add(t, s, "a", "Big Buck Bunny", ip(2008), "movie", nil, nil)
	other := add(t, s, "b", "Sintel", ip(2010), "movie", nil, nil)
	err := s.SetMetadata(old, Metadata{
		Provider: "tmdb", ProviderID: 5, Title: "Big Buck Bunny", Poster: "/p.jpg",
		Cast: []Credit{{Name: "A"}}, Episodes: []Episode{{Season: 1, Episode: 1}},
	}, MatchAuto, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	item := must(s.Items())[0]
	if item.InfoHash != "a" {
		t.Fatalf("item order: %+v", item)
	}

	// Renaming the only item of a title to another name moves it to a new
	// title and deletes the old one with its details.
	gone, err := s.RetitleItem(item.ID, "Bunny", nameKey, 20)
	if err != nil || len(gone) != 1 || gone[0] != old {
		t.Fatalf("RetitleItem: gone %v, err %v", gone, err)
	}
	moved := must(s.Item(item.ID))
	if moved.Title != "Bunny" || moved.TitleID == old || moved.TitleID == other {
		t.Fatalf("moved item = %+v", moved)
	}
	if _, err := s.Title(old); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old title: %v", err)
	}
	var n int
	s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM credits) + (SELECT COUNT(*) FROM episodes)`).Scan(&n)
	if n != 0 {
		t.Errorf("%d detail rows left behind", n)
	}
	nt := must(s.Title(moved.TitleID))
	if nt.LocalTitle != "Bunny" || nt.LocalYear == nil || *nt.LocalYear != 2008 || nt.Match != MatchPending {
		t.Errorf("new title = %+v", nt)
	}

	// The same name with another year is still another film.
	if _, err := s.RetitleItem(item.ID, "sintel", nameKey, 30); err != nil || must(s.Item(item.ID)).TitleID == other {
		t.Errorf("renamed onto a film of another year: %v", err)
	}

	_, _, gone, err = s.DeleteItem(item.ID)
	if err != nil || len(gone) != 1 {
		t.Fatalf("DeleteItem: gone %v, err %v", gone, err)
	}
	gone, err = s.DeleteTorrent("b")
	if err != nil || len(gone) != 1 || gone[0] != other {
		t.Fatalf("DeleteTorrent: gone %v, err %v", gone, err)
	}
	if n := len(must(s.Titles())); n != 0 {
		t.Errorf("%d titles left", n)
	}
}

func TestRenameTitle(t *testing.T) {
	s := openStore(t)
	a := add(t, s, "a", "Sintell", ip(2010), "movie", nil, nil)
	b := add(t, s, "b", "Sintel", ip(2010), "movie", nil, nil)
	if err := s.SetMetadata(a, Metadata{Provider: "tmdb", ProviderID: 9, Title: "Wrong"}, MatchManual, 0, 5); err != nil {
		t.Fatal(err)
	}
	// A plain rename drops the match.
	got, err := s.RenameTitle(a, "Sintel (Director's Cut)", "x", ip(2010), 6)
	if err != nil || got != a {
		t.Fatalf("rename: %d, %v", got, err)
	}
	ti := must(s.Title(a))
	if ti.Title != "Sintel (Director's Cut)" || ti.ProviderID != nil || ti.Match != MatchPending {
		t.Errorf("renamed = %+v", ti)
	}
	// Renaming onto another title's name and year merges into it.
	got, err = s.RenameTitle(a, "SINTEL", "sintel", ip(2010), 7)
	if err != nil || got != b {
		t.Fatalf("merge: %d, %v", got, err)
	}
	if _, err := s.Title(a); !errors.Is(err, ErrNotFound) {
		t.Error("merged title still there")
	}
	if must(s.Title(b)).ItemCount != 2 {
		t.Error("items not merged")
	}
}

// TestStaleWritesRefused checks that the worker cannot overwrite a title that
// changed after it read it.
func TestStaleWritesRefused(t *testing.T) {
	s := openStore(t)
	id := add(t, s, "a", "Sintel", nil, "movie", nil, nil)
	read := must(s.Title(id))
	if err := s.SetMetadata(id, Metadata{Provider: "tmdb", ProviderID: 1, Title: "Mine"}, MatchManual, 0, read.UpdatedAt+5); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMetadata(id, Metadata{Provider: "tmdb", ProviderID: 2, Title: "Auto"}, MatchAuto, read.UpdatedAt, read.UpdatedAt+6); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale SetMetadata: %v", err)
	}
	if err := s.SetMatchState(id, MatchNone, read.UpdatedAt, read.UpdatedAt+6); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale SetMatchState: %v", err)
	}
	if ti := must(s.Title(id)); ti.Title != "Mine" || ti.Match != MatchManual {
		t.Errorf("title = %+v", ti)
	}
}
