package library

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/store"
	"github.com/piotutic/phinema/internal/testutil"
)

func TestHealth(t *testing.T) {
	const MiB = 1 << 20
	checked := func(seeders int, speed int64) store.Torrent {
		return store.Torrent{Seeders: seeders, SwarmAt: 1000, Speed: speed}
	}
	for _, c := range []struct {
		name         string
		cached, size int64
		t            store.Torrent
		connected    int
		want         string
		seeders      int
	}{
		{"start on disk", 16 * MiB, 900 * MiB, checked(0, 0), 0, "ready", 0},
		{"a small file, whole", 5 * MiB, 5 * MiB, store.Torrent{}, 0, "ready", -1},
		{"an empty file is not ready", 0, 0, store.Torrent{}, 0, "unknown", -1},
		{"never checked", 0, 900 * MiB, store.Torrent{}, 0, "unknown", -1},
		{"no tracker answered", 0, 900 * MiB, checked(-1, 0), 0, "unknown", -1},
		{"no tracker answered, connected to three", 0, 900 * MiB, checked(-1, 0), 3, "slow", 3},
		{"nobody seeding", 0, 900 * MiB, checked(0, 0), 0, "unavailable", 0},
		{"nobody seeding, fast last time", 0, 900 * MiB, checked(0, 4*MiB), 0, "unavailable", 0},
		{"tracker says none, connected to two", 0, 900 * MiB, checked(0, 0), 2, "slow", 2},
		{"few seeders", 0, 900 * MiB, checked(6, 0), 0, "slow", 6},
		{"ten seeders is enough", 0, 900 * MiB, checked(10, 0), 0, "good", 10},
		{"many seeders, slow last time", 0, 900 * MiB, checked(41, 670<<10), 0, "slow", 41},
		{"few seeders, fast last time", 0, 900 * MiB, checked(6, 4*MiB), 0, "good", 6},
		{"1 MiB/s is enough", 0, 900 * MiB, checked(3, MiB), 0, "good", 3},
		{"a little on disk is not ready", 15 * MiB, 900 * MiB, checked(41, 0), 0, "good", 41},
	} {
		got, seeders := health(c.cached, c.size, c.t, c.connected)
		if got != c.want || seeders != c.seeders {
			t.Errorf("%s: health = %q, %d seeders; want %q, %d", c.name, got, seeders, c.want, c.seeders)
		}
	}
}

func TestItemsCarryHealth(t *testing.T) {
	// A new torrent is checked at once; with no answer that check stores -1,
	// and once it is stored it cannot overwrite the swarm set below.
	answer(t, 0, 0, false)
	s := open(t, t.TempDir())
	seed := addSeeded(t, s)
	eventually(t, "the first check is stored", func() bool {
		ts, _ := s.store.Torrents()
		return len(ts) == 1 && ts[0].SwarmAt > 0
	})
	it := s.items(t)[0]
	if it.Health != "unknown" || it.Seeders != -1 {
		t.Fatalf("after a check without an answer: %q, %d seeders", it.Health, it.Seeders)
	}
	if err := s.store.SetSwarm(it.InfoHash, 41, 7, 1000); err != nil {
		t.Fatal(err)
	}
	it = s.items(t)[0]
	if it.Health != "good" || it.Seeders != 41 || it.SwarmAt != 1000 {
		t.Fatalf("after a check: %+v", it)
	}
	d, err := s.lib.Title(it.TitleID)
	if err != nil || len(d.Items) != 1 || d.Items[0].Health != "good" {
		t.Fatalf("Title items after a check: %+v, %v", d.Items, err)
	}
	s.readAll(t, seed, 0)
	if it = s.items(t)[0]; it.Health != "ready" {
		t.Fatalf("once on disk: %q, want ready", it.Health)
	}
	one, err := s.lib.Item(it.ID)
	if err != nil || one.Health != "ready" {
		t.Fatalf("Item: %q, %v", one.Health, err)
	}
}

func TestSwarmDue(t *testing.T) {
	now := int64(100_000)
	ts := []store.Torrent{
		{InfoHash: "fresh", SwarmAt: now - 60},
		{InfoHash: "old", SwarmAt: now - 3600},
		{InfoHash: "older", SwarmAt: now - 7200},
		{InfoHash: "never"},
		{InfoHash: "edge", SwarmAt: now - 1800},
	}
	names := func(ts []store.Torrent) (out []string) {
		for _, t := range ts {
			out = append(out, t.InfoHash)
		}
		return out
	}
	if got, want := names(swarmDue(ts, now, 3)), []string{"never", "older", "old"}; !slices.Equal(got, want) {
		t.Errorf("first three due = %v, want %v", got, want)
	}
	if got, want := names(swarmDue(ts, now, 10)), []string{"never", "older", "old", "edge"}; !slices.Equal(got, want) {
		t.Errorf("all due = %v, want %v", got, want)
	}
}

// answer makes every scrape return the same thing and counts the asks.
func answer(t *testing.T, seeders, leechers int, ok bool) *atomic.Int32 {
	t.Helper()
	var asks atomic.Int32
	old := swarmScrape
	swarmScrape = func(context.Context, *engine.Engine, store.Torrent) (int, int, bool) {
		asks.Add(1)
		return seeders, leechers, ok
	}
	t.Cleanup(func() { swarmScrape = old })
	return &asks
}

// addSeeded adds a torrent of one small video and returns it.
func addSeeded(t *testing.T, s *stack) *testutil.Seeded {
	t.Helper()
	seed := testutil.Seed(t, "Film.2020.1080p", map[string][]byte{"Film.2020.1080p.mkv": testutil.RandomBytes(1, 1<<20)})
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	return seed
}

func TestANewTorrentIsCheckedAtOnce(t *testing.T) {
	answer(t, 41, 7, true)
	s := open(t, t.TempDir())
	addSeeded(t, s)
	eventually(t, "the check is stored", func() bool {
		it := s.items(t)[0]
		return it.Health == "good" && it.Seeders == 41 && it.SwarmAt > 0
	})
}

func TestSwarmCheckRecordsAnAttemptWithoutAnAnswer(t *testing.T) {
	answer(t, 0, 0, false)
	s := open(t, t.TempDir())
	addSeeded(t, s)
	eventually(t, "the attempt is stored", func() bool {
		ts, _ := s.store.Torrents()
		return len(ts) == 1 && ts[0].Seeders == -1 && ts[0].SwarmAt > 0
	})
	if it := s.items(t)[0]; it.Health != "unknown" {
		t.Fatalf("health = %q, want unknown", it.Health)
	}
	// It is not due again until swarmFresh has passed.
	ts, _ := s.store.Torrents()
	if due := swarmDue(ts, now(), swarmBatch); len(due) != 0 {
		t.Fatalf("due again at once: %v", due)
	}
}

// clockAhead makes the clock run ahead of real time by what the returned
// offset holds, in nanoseconds. Call it before opening the library: the
// swarm loop reads the clock on its own goroutine, so the offset is an
// atomic, and the clock is set back after the library is closed (cleanups
// run last first).
func clockAhead(t *testing.T) *atomic.Int64 {
	var ahead atomic.Int64
	old := timeNow
	timeNow = func() time.Time { return old().Add(time.Duration(ahead.Load())) }
	t.Cleanup(func() { timeNow = old })
	return &ahead
}

func TestOpeningATitleChecksItAgainWhenStale(t *testing.T) {
	asks := answer(t, 41, 7, true)
	ahead := clockAhead(t)
	s := open(t, t.TempDir())
	addSeeded(t, s)
	eventually(t, "the first check is stored", func() bool { return s.items(t)[0].SwarmAt > 0 })
	id := s.items(t)[0].TitleID
	before := asks.Load()
	if _, err := s.lib.Title(id); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if asks.Load() != before {
		t.Fatal("a title checked a minute ago was checked again")
	}
	ahead.Store(int64(swarmStale + time.Minute))
	if _, err := s.lib.Title(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the stale title is checked again", func() bool { return asks.Load() > before })
}
