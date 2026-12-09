package library

import (
	"testing"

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
	s := open(t, t.TempDir())
	seed := testutil.Seed(t, "Film.2020.1080p", map[string][]byte{"Film.2020.1080p.mkv": testutil.RandomBytes(1, 1<<20)})
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	it := s.items(t)[0]
	if it.Health != "unknown" || it.Seeders != -1 {
		t.Fatalf("before a check: %q, %d seeders", it.Health, it.Seeders)
	}
	if err := s.store.SetSwarm(it.InfoHash, 41, 7, 1000); err != nil {
		t.Fatal(err)
	}
	it = s.items(t)[0]
	if it.Health != "good" || it.Seeders != 41 || it.SwarmAt != 1000 {
		t.Fatalf("after a check: %+v", it)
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
