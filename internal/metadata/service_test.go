package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
	"github.com/piotutic/phinema/internal/testutil"
)

type env struct {
	t     *testing.T
	store *store.Store
	cfg   *settings.Settings
	svc   *Service
	tmdb  *testutil.FakeTMDB
	dir   string
}

// newEnv builds a service over a fresh store and a fake TMDB, with the key
// saved in settings unless it is "".
func newEnv(t *testing.T, key string) *env {
	t.Helper()
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "phinema.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if key != "" {
		if err := db.UpdateSettings(map[string]*string{"metadata.tmdb_key": &key}); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := settings.New(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Load(db, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, store: db, cfg: cfg, tmdb: testutil.NewFakeTMDB(t), dir: filepath.Join(root, "metadata")}
	e.svc = e.service()
	return e
}

// service builds a new Service over the env's store, as after a restart.
func (e *env) service() *Service {
	svc := New(Options{
		Store: e.store, Settings: e.cfg, Dir: e.dir, Logger: slog.New(slog.DiscardHandler),
		Provider: NewTMDB(TMDBOptions{
			Key:     func() string { return settings.Get(e.cfg, settings.TMDBKey) },
			APIBase: e.tmdb.APIBase, ImageBase: e.tmdb.ImageBase, Retry: time.Millisecond,
		}),
	})
	e.t.Cleanup(svc.Close)
	return svc
}

func (e *env) set(key, value string) {
	e.t.Helper()
	raw, _ := json.Marshal(value)
	if err := e.cfg.Update(map[string]json.RawMessage{key: raw}); err != nil {
		e.t.Fatal(err)
	}
}

// add stores files of one torrent and returns the title of the first.
func (e *env) add(hash string, items ...store.Item) int64 {
	e.t.Helper()
	if err := e.store.AddTorrent(store.Torrent{InfoHash: hash, AddedAt: 1}); err != nil {
		e.t.Fatal(err)
	}
	for i := range items {
		items[i].InfoHash, items[i].FileIndex, items[i].Size, items[i].AddedAt = hash, i, 1, 1
		items[i].Path = hash + "/" + items[i].Title
	}
	if err := e.store.AddItems(items, Normalize); err != nil {
		e.t.Fatal(err)
	}
	all, err := e.store.Items()
	if err != nil {
		e.t.Fatal(err)
	}
	for _, it := range all {
		if it.InfoHash == hash && it.FileIndex == 0 {
			return it.TitleID
		}
	}
	e.t.Fatal("not stored")
	return 0
}

func (e *env) title(id int64) store.Title {
	e.t.Helper()
	ti, err := e.store.Title(id)
	if err != nil {
		e.t.Fatal(err)
	}
	return ti
}

func (e *env) exists(titleID int64, name string) bool {
	_, err := os.Stat(filepath.Join(e.dir, itoa(titleID), name))
	return err == nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func movie(title string, y int) store.Item {
	return store.Item{Title: title, Year: &y, Kind: "movie"}
}

func episode(title string, s, ep int) store.Item {
	return store.Item{Title: title, Kind: "episode", Season: &s, Episode: &ep}
}

// setClock fixes the clock for the test.
func setClock(t *testing.T, at time.Time) *time.Time {
	clock := at
	timeNow = func() time.Time { return clock }
	t.Cleanup(func() { timeNow = time.Now })
	return &clock
}

func TestMatchFlow(t *testing.T) {
	e := newEnv(t, testutil.TMDBKey)
	sintel := e.add("s", movie("Sintel", 2010))
	show := e.add("p", episode("Pioneer One", 1, 1), episode("Pioneer One", 1, 2))
	cosmos := e.add("c", movie("Cosmos Laundromat", 2015))
	e.svc.sweep()

	s := e.title(sintel)
	if s.Match != store.MatchAuto || *s.ProviderID != testutil.TMDBSintel || s.Title != "Sintel" ||
		!strings.Contains(s.Overview, "dragon") || s.Language != "en-US" || s.FetchedAt == 0 {
		t.Fatalf("sintel = %+v", s)
	}
	if !e.exists(sintel, "poster-sintelposter.jpg") || !e.exists(sintel, "backdrop-sintelbackdrop.jpg") ||
		!e.exists(sintel, "profile-castsintel.jpg") {
		t.Error("sintel images not on disk")
	}

	p := e.title(show)
	if p.Match != store.MatchAuto || p.Kind != store.Show || *p.Runtime != 35 || p.EpisodeCount != 3 ||
		p.AvailableCount != 2 || p.SeasonCount != 1 {
		t.Fatalf("show = %+v", p)
	}
	eps, _ := e.store.Episodes(show)
	if len(eps) != 3 || eps[2].Name != "Questions" || eps[2].Still != "/pioneerstill3.jpg" {
		t.Fatalf("episodes = %+v", eps)
	}
	if !e.exists(show, "still-pioneerstill3.jpg") || !e.exists(show, "profile-castagent.jpg") {
		t.Error("show images not on disk")
	}
	if e.tmdb.Count("/3/tv/2001/season/0") != 0 {
		t.Error("specials fetched without files of them")
	}

	if c := e.title(cosmos); c.Match != store.MatchNone || c.Attempts != 1 || c.Title != "Cosmos Laundromat" {
		t.Fatalf("cosmos = %+v", c)
	}
	if st, _ := e.svc.Status(); !st.Enabled || st.Waiting != 0 || st.Error != "" {
		t.Errorf("status = %+v", st)
	}

	// After a restart nothing is looked up again: the match is fresh and the
	// fruitless lookup waits.
	before := len(e.tmdb.Requests())
	e.service().sweep()
	if n := len(e.tmdb.Requests()); n != before {
		t.Errorf("a restart made %d requests", n-before)
	}
}

// TestMatchRetriesWithoutLastSegment checks that a name with a description
// after a dash ("Name - Genre") is looked up again without it.
func TestMatchRetriesWithoutLastSegment(t *testing.T) {
	e := newEnv(t, testutil.TMDBKey)
	id := e.add("s", movie("Sintel - Fantasy Adventure", 2010))
	none := e.add("n", movie("Cosmos Laundromat - Sintel", 2015))
	e.svc.sweep()
	if ti := e.title(id); ti.Match != store.MatchAuto || ti.ProviderID == nil || *ti.ProviderID != testutil.TMDBSintel {
		t.Fatalf("title = %+v", ti)
	}
	if _, q, ok, err := e.svc.search(context.Background(), e.title(id), "en-US"); !ok || err != nil || q != "Sintel" {
		t.Errorf("search reports query %q, %v, %v; want Sintel", q, ok, err)
	}
	// Only the last segment is dropped: the start of the name must match.
	if ti := e.title(none); ti.Match != store.MatchNone {
		t.Errorf("title = %+v", ti)
	}
}

func TestForgetOthers(t *testing.T) {
	e := newEnv(t, "")
	for _, d := range []string{"1", "2", "notes"} {
		if err := os.MkdirAll(filepath.Join(e.dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.svc.ForgetOthers(map[int64]bool{1: true})
	for d, want := range map[string]bool{"1": true, "2": false, "notes": true} {
		if _, err := os.Stat(filepath.Join(e.dir, d)); (err == nil) != want {
			t.Errorf("%s kept = %v, want %v", d, err == nil, want)
		}
	}
}

func TestNoKeyMeansNoRequests(t *testing.T) {
	e := newEnv(t, "")
	id := e.add("s", movie("Sintel", 2010))
	e.svc.Start()
	e.svc.Wake()
	e.svc.sweep()
	ctx := context.Background()
	if _, err := e.svc.Search(ctx, id, "", nil); !errors.Is(err, ErrDisabled) {
		t.Errorf("Search: %v", err)
	}
	if err := e.svc.Match(id, testutil.TMDBSintel); !errors.Is(err, ErrDisabled) {
		t.Errorf("Match: %v", err)
	}
	if err := e.svc.Refresh(id); !errors.Is(err, ErrDisabled) {
		t.Errorf("Refresh: %v", err)
	}
	if _, err := e.svc.CandidatePoster(ctx, id, testutil.TMDBSintel); !errors.Is(err, ErrDisabled) {
		t.Errorf("CandidatePoster: %v", err)
	}
	if st, _ := e.svc.Status(); st.Enabled || st.Waiting != 1 {
		t.Errorf("status = %+v", st)
	}
	time.Sleep(50 * time.Millisecond)
	if r := e.tmdb.Requests(); len(r) != 0 {
		t.Fatalf("requests without a key: %v", r)
	}
	if ti := e.title(id); ti.Match != store.MatchPending {
		t.Errorf("title = %+v", ti)
	}
}

func TestKeySetLaterStartsMatching(t *testing.T) {
	e := newEnv(t, "")
	id := e.add("s", movie("Sintel", 2010))
	e.svc.Start()
	e.set("metadata.tmdb_key", testutil.TMDBToken)
	deadline := time.Now().Add(10 * time.Second)
	for e.title(id).Match != store.MatchAuto {
		if time.Now().After(deadline) {
			t.Fatalf("not matched after the key was set: %+v", e.title(id))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWrongKeyStopsAndRecovers(t *testing.T) {
	e := newEnv(t, "not-the-key")
	a := e.add("s", movie("Sintel", 2010))
	b := e.add("b", movie("Big Buck Bunny", 2008))
	e.svc.sweep()
	if n := len(e.tmdb.Requests()); n != 1 {
		t.Errorf("%d requests with a refused key, want 1", n)
	}
	if st, _ := e.svc.Status(); !strings.Contains(st.Error, "refused") {
		t.Errorf("status = %+v", st)
	}
	if e.title(a).Match != store.MatchPending || e.title(b).Match != store.MatchPending {
		t.Error("titles marked although the key was at fault")
	}
	e.set("metadata.tmdb_key", testutil.TMDBKey)
	e.svc.sweep()
	if e.title(a).Match != store.MatchAuto || e.title(b).Match != store.MatchAuto {
		t.Error("not matched with the right key")
	}
	if st, _ := e.svc.Status(); st.Error != "" {
		t.Errorf("error kept: %q", st.Error)
	}
}

func TestFailedLookupsWait(t *testing.T) {
	clock := setClock(t, time.Unix(1_800_000_000, 0))
	e := newEnv(t, testutil.TMDBKey)
	id := e.add("s", movie("Sintel", 2010))
	e.tmdb.FailWith(http.StatusInternalServerError)
	e.svc.sweep()
	if ti := e.title(id); ti.Match != store.MatchFailed || ti.Attempts != 1 {
		t.Fatalf("title = %+v", ti)
	}
	n := len(e.tmdb.Requests())
	e.service().sweep()
	if len(e.tmdb.Requests()) != n {
		t.Error("a failed lookup was retried at once")
	}
	e.tmdb.FailWith(0)
	*clock = clock.Add(2 * time.Hour)
	e.svc.sweep()
	if ti := e.title(id); ti.Match != store.MatchAuto {
		t.Fatalf("not retried later: %+v", ti)
	}
}

func TestManualMatch(t *testing.T) {
	clock := setClock(t, time.Unix(1_800_000_000, 0))
	e := newEnv(t, testutil.TMDBKey)
	id := e.add("s", movie("Sintel", 2010))
	e.svc.sweep()
	ctx := context.Background()

	cands, err := e.svc.Search(ctx, id, "", nil)
	if err != nil || len(cands) != 2 {
		t.Fatalf("candidates = %+v, %v", cands, err)
	}
	if img, err := e.svc.CandidatePoster(ctx, id, testutil.TMDBSintelExtras); err != nil || len(img) == 0 {
		t.Fatalf("candidate poster: %v", err)
	}
	if _, err := e.svc.CandidatePoster(ctx, id, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("poster of an unlisted entry: %v", err)
	}

	if err := e.svc.Match(id, testutil.TMDBSintelExtras); err != nil {
		t.Fatal(err)
	}
	ti := e.title(id)
	if ti.Match != store.MatchManual || ti.Title != "Sintel: Behind the Dragon" || ti.Poster != "/sintelextras.jpg" {
		t.Fatalf("after manual match: %+v", ti)
	}
	if e.exists(id, "poster-sintelposter.jpg") || !e.exists(id, "poster-sintelextras.jpg") {
		t.Error("old poster kept or new one missing")
	}
	if cast, _ := e.store.Credits(id); len(cast) != 0 {
		t.Errorf("cast of the previous match kept: %+v", cast)
	}

	// Automatic refreshes keep the manual choice.
	*clock = clock.Add(100 * 24 * time.Hour)
	e.svc.sweep()
	if ti := e.title(id); ti.Match != store.MatchManual || *ti.ProviderID != testutil.TMDBSintelExtras || ti.FetchedAt != clock.Unix() {
		t.Fatalf("after refresh: %+v", ti)
	}

	// Unmatching goes back to the parsed name and stays there.
	if err := e.svc.Unmatch(id); err != nil {
		t.Fatal(err)
	}
	ti = e.title(id)
	if ti.Match != store.MatchOff || ti.Title != "Sintel" || ti.ProviderID != nil || ti.Poster != "" || ti.Overview != "" {
		t.Fatalf("after unmatch: %+v", ti)
	}
	if _, err := os.Stat(filepath.Join(e.dir, itoa(id))); !os.IsNotExist(err) {
		t.Error("images kept after unmatch")
	}
	n := len(e.tmdb.Requests())
	e.svc.sweep()
	if len(e.tmdb.Requests()) != n {
		t.Error("an unmatched title was looked up")
	}

	// A refresh looks it up again.
	if err := e.svc.Refresh(id); err != nil {
		t.Fatal(err)
	}
	e.svc.sweep()
	if ti := e.title(id); ti.Match != store.MatchAuto || *ti.ProviderID != testutil.TMDBSintel {
		t.Fatalf("after refresh: %+v", ti)
	}
	if err := e.svc.Match(id, 424242); !errors.Is(err, ErrNotFound) {
		t.Errorf("match to a missing entry: %v", err)
	}
	if err := e.svc.Unmatch(9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unmatch of a missing title: %v", err)
	}
}

func TestLanguageChangeRefreshesText(t *testing.T) {
	e := newEnv(t, testutil.TMDBKey)
	id := e.add("p", episode("Pioneer One", 1, 1))
	e.svc.sweep()
	images := e.tmdb.Count("/t/p/")
	e.set("metadata.language", "de-DE")
	e.svc.sweep()
	ti := e.title(id)
	if ti.Language != "de-DE" || !strings.HasPrefix(ti.Overview, "[de-DE]") || !strings.HasPrefix(ti.Title, "[de-DE]") {
		t.Fatalf("after language change: %+v", ti)
	}
	if eps, _ := e.store.Episodes(id); !strings.HasPrefix(eps[0].Name, "[de-DE]") {
		t.Errorf("episode names not refreshed: %+v", eps[0])
	}
	if n := e.tmdb.Count("/t/p/"); n != images {
		t.Errorf("%d images downloaded again", n-images)
	}
}

func TestOldMetadataExpires(t *testing.T) {
	clock := setClock(t, time.Unix(1_800_000_000, 0))
	e := newEnv(t, testutil.TMDBKey)
	id := e.add("s", movie("Sintel", 2010))
	e.svc.sweep()
	e.set("metadata.tmdb_key", "")
	*clock = clock.Add(181 * 24 * time.Hour)
	e.svc.sweep()
	ti := e.title(id)
	if ti.Overview != "" || ti.Poster != "" || ti.FetchedAt != 0 || ti.Match != store.MatchAuto || *ti.ProviderID != testutil.TMDBSintel {
		t.Fatalf("after expiry: %+v", ti)
	}
	if _, err := os.Stat(filepath.Join(e.dir, itoa(id))); !os.IsNotExist(err) {
		t.Error("expired images kept")
	}
	e.set("metadata.tmdb_key", testutil.TMDBKey)
	e.svc.sweep()
	if ti := e.title(id); ti.Poster == "" || ti.FetchedAt != clock.Unix() {
		t.Errorf("not fetched again: %+v", ti)
	}
}
