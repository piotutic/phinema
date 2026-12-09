package library

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/piotutic/phinema/internal/store"
	"github.com/piotutic/phinema/internal/testutil"
)

func TestWarmTargets(t *testing.T) {
	const now = 1_000_000_000
	day := int64(24 * 60 * 60)
	ep := func(id, title int64, season, episode int) store.Item {
		return store.Item{ID: id, TitleID: title, Kind: "episode", Season: &season, Episode: &episode, InfoHash: "show", AddedAt: 10}
	}
	film := func(id, title, added int64) store.Item {
		return store.Item{ID: id, TitleID: title, Kind: "movie", AddedAt: added}
	}
	at := func(it store.Item, position float64, ago int64) store.Item {
		it.Progress = &store.Progress{Position: position, Duration: 1000, UpdatedAt: now - ago}
		return it
	}
	type want struct {
		id int64
		at float64
	}
	tests := []struct {
		name  string
		items []store.Item
		n     int
		want  []want
	}{
		{"off", []store.Item{film(1, 1, 5)}, 0, nil},
		{
			"the episode being watched, then the ones after it",
			[]store.Item{ep(1, 7, 1, 1), at(ep(2, 7, 1, 2), 400, 60), ep(3, 7, 1, 3), ep(4, 7, 1, 4), ep(5, 7, 2, 1)},
			2, []want{{2, 400}, {3, 0}, {4, 0}},
		},
		{
			"a finished episode is not warmed again, the next ones are",
			[]store.Item{at(ep(1, 7, 1, 1), 990, 60), ep(2, 7, 1, 2)},
			3, []want{{2, 0}},
		},
		{
			"only a title's latest episode counts",
			[]store.Item{at(ep(1, 7, 1, 1), 500, 900), at(ep(2, 7, 1, 2), 100, 60), ep(3, 7, 1, 3)},
			1, []want{{2, 100}, {3, 0}},
		},
		{
			"a show left long ago is not kept warm",
			[]store.Item{at(ep(1, 7, 1, 1), 500, 40*day), ep(2, 7, 1, 2)},
			3, nil,
		},
		{
			"the newest titles nobody started, from their first file",
			[]store.Item{film(1, 1, 100), film(2, 2, 300), film(3, 3, 200), ep(5, 9, 1, 2), ep(4, 9, 1, 1)},
			2, []want{{2, 0}, {3, 0}},
		},
		{
			"a film being watched comes before new titles",
			[]store.Item{film(1, 1, 100), at(film(2, 2, 50), 300, 3600)},
			3, []want{{2, 300}, {1, 0}},
		},
		{
			"a new show starts at its first episode",
			[]store.Item{ep(5, 9, 1, 2), ep(4, 9, 1, 1)},
			1, []want{{4, 0}},
		},
	}
	for _, tt := range tests {
		var got []want
		for _, w := range warmTargets(tt.items, tt.n, now) {
			got = append(got, want{w.item.ID, w.at})
		}
		if len(got) != len(tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
			continue
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
				break
			}
		}
	}
}

func TestTitleTarget(t *testing.T) {
	ep := func(id int64, episode int, p *store.Progress) store.Item {
		season := 1
		return store.Item{ID: id, TitleID: 7, Kind: "episode", Season: &season, Episode: &episode, Progress: p}
	}
	tests := []struct {
		name   string
		items  []store.Item
		wantID int64
		wantAt float64
	}{
		{"not started: the first episode", []store.Item{ep(2, 2, nil), ep(1, 1, nil)}, 1, 0},
		{"left midway: there", []store.Item{ep(1, 1, &store.Progress{Position: 300, Duration: 1000, UpdatedAt: 5}), ep(2, 2, nil)}, 1, 300},
		{"finished: the next episode", []store.Item{ep(1, 1, &store.Progress{Position: 990, Duration: 1000, UpdatedAt: 5}), ep(2, 2, nil)}, 2, 0},
		{"finished the last one: it again, from the start", []store.Item{ep(1, 1, &store.Progress{Position: 990, Duration: 1000, UpdatedAt: 5})}, 1, 0},
	}
	for _, tt := range tests {
		got, ok := titleTarget(tt.items, 7)
		if !ok || got.item.ID != tt.wantID || got.at != tt.wantAt {
			t.Errorf("%s: got item %d at %v (%v), want item %d at %v", tt.name, got.item.ID, got.at, ok, tt.wantID, tt.wantAt)
		}
	}
	if _, ok := titleTarget(nil, 7); ok {
		t.Error("a title without items has nothing to warm")
	}
}

func TestWarmRange(t *testing.T) {
	const mb = 1 << 20
	tests := []struct {
		name       string
		size       int64
		duration   float64
		at         float64
		start, end int64
	}{
		{"unknown length: a fixed start", 500 * mb, 0, 0, 0, warmUnprobed},
		{"a small file whole", 10 * mb, 0, 0, 0, 10 * mb},
		// 1 MiB per second: three minutes are 180 MiB.
		{"three minutes from the start", 3600 * mb, 3600, 0, 0, 180 * mb},
		{"from a little before where it was left", 3600 * mb, 3600, 1015, 1000 * mb, 1180 * mb},
		{"never past the end", 3600 * mb, 3600, 3590, 3575 * mb, 3600 * mb},
		{"a high bit rate is capped", 36000 * mb, 3600, 0, 0, warmMax},
		{"a low one still gets a useful start", 180 * mb, 3600, 0, 0, warmMin},
	}
	for _, tt := range tests {
		start, end := warmRange(tt.size, tt.duration, tt.at)
		if start != tt.start || end != tt.end {
			t.Errorf("%s: got %d-%d, want %d-%d", tt.name, start, end, tt.start, tt.end)
		}
	}
}

func TestAheadBytes(t *testing.T) {
	const mb = 1 << 20
	tests := []struct {
		name     string
		size     int64
		duration float64
		want     int64
	}{
		{"not probed yet", 700 * mb, 0, defaultAhead},
		// 1 MiB per second: five minutes are 300 MiB.
		{"five minutes of the file", 3600 * mb, 3600, 300 * mb},
		{"a low bit rate keeps a floor", 360 * mb, 3600, minAhead},
		{"a high one a ceiling", 72000 * mb, 3600, maxAhead},
	}
	for _, tt := range tests {
		if got := aheadBytes(tt.size, tt.duration); got != tt.want {
			t.Errorf("%s: got %d, want %d", tt.name, got, tt.want)
		}
	}
}

// A torrent that was only added has its start downloaded before anyone
// plays it, and no more than its start.
func TestAddedTorrentIsWarmed(t *testing.T) {
	data := testutil.RandomBytes(11, warmUnprobed+32<<20)
	seed := testutil.Seed(t, "Sintel.2010.mkv", map[string][]byte{"Sintel.2010.mkv": data})
	s := open(t, t.TempDir())
	if err := s.settings.Update(map[string]json.RawMessage{"cache.preload": json.RawMessage("3")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the seeder to be connected", func() bool { return seed.Connect(s.engine) })
	it := s.items(t)[0]
	ranges := func() [][2]float64 {
		st, err := s.lib.ItemStats(it.ID)
		if err != nil {
			t.Fatal(err)
		}
		return st.Ranges
	}
	size := float64(len(data))
	eventually(t, "the start and the end of the file to be downloaded", func() bool {
		rs := ranges()
		return len(rs) == 2 && rs[0][0] == 0 && rs[0][1] >= warmUnprobed/size && rs[1][1] == 1
	})
	// Nothing reads on from there.
	time.Sleep(300 * time.Millisecond)
	if rs := ranges(); len(rs) != 2 {
		t.Errorf("downloaded ranges %v: the middle of the file was fetched too", rs)
	}
}

func TestPreloadOff(t *testing.T) {
	data := testutil.RandomBytes(12, 2<<20)
	seed := testutil.Seed(t, "Sintel.2010.mkv", map[string][]byte{"Sintel.2010.mkv": data})
	s := open(t, t.TempDir())
	if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
		t.Fatal(err)
	}
	seed.Connect(s.engine)
	time.Sleep(500 * time.Millisecond)
	if got := s.items(t)[0].Cached; got != 0 {
		t.Errorf("%d bytes downloaded with preloading off", got)
	}
}

// Making room for a warm-up deletes the oldest download that may go: not a
// kept one, not one that is itself being kept ready.
func TestMakeRoom(t *testing.T) {
	clock := time.Now()
	timeNow = func() time.Time { return clock }
	bytesPerGB = 1 << 20
	t.Cleanup(func() { timeNow, bytesPerGB = time.Now, 1<<30 })

	tests := []struct {
		name    string
		prepare func(s *stack, older, newer Item)
		need    int64
		fits    bool
		gone    string // "older", "newer", "both" or ""
	}{
		{"it fits already", nil, 1 << 20, true, ""},
		{"the older download goes", nil, 2 << 20, true, "older"},
		{"a kept one stays, the next oldest goes", func(s *stack, older, _ Item) {
			if _, err := s.lib.UpdateItem(older.ID, ItemPatch{Pinned: ptr(true)}); err != nil {
				t.Fatal(err)
			}
		}, 2 << 20, true, "newer"},
		{"what is being kept ready stays too", func(s *stack, older, _ Item) {
			s.lib.mu.Lock()
			s.lib.warmKeep = map[string]bool{older.InfoHash: true}
			s.lib.mu.Unlock()
		}, 2 << 20, true, "newer"},
		{"more than the cache holds does not fit", nil, 8 << 20, false, "both"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := open(t, t.TempDir())
			if err := s.settings.Update(map[string]json.RawMessage{"cache.limit_gb": json.RawMessage("4")}); err != nil {
				t.Fatal(err)
			}
			add := func(name string, seedN int64, size int) Item {
				seed := testutil.Seed(t, name, map[string][]byte{name: testutil.RandomBytes(seedN, size)})
				if _, err := s.lib.AddTorrentFile(seed.TorrentFile); err != nil {
					t.Fatal(err)
				}
				for _, it := range s.items(t) {
					if it.InfoHash == seed.Meta.InfoHash {
						s.readAll(t, seed, it.FileIndex)
						if err := s.lib.SetProgress(it.ID, 100, 5000); err != nil {
							t.Fatal(err)
						}
						return it
					}
				}
				t.Fatal("item not found after add")
				return Item{}
			}
			older := add("Night.of.the.Living.Dead.1968.mp4", 31, 1_500_000)
			clock = clock.Add(time.Hour)
			newer := add("Sintel.2010.mp4", 32, 1_200_000)
			clock = clock.Add(time.Hour) // past the just-watched window
			if tt.prepare != nil {
				tt.prepare(s, older, newer)
			}
			if got := s.lib.makeRoom(tt.need); got != tt.fits {
				t.Errorf("makeRoom(%d) = %v, want %v", tt.need, got, tt.fits)
			}
			gone := ""
			o, n := !s.engine.HasData(older.InfoHash), !s.engine.HasData(newer.InfoHash)
			switch {
			case o && n:
				gone = "both"
			case o:
				gone = "older"
			case n:
				gone = "newer"
			}
			if gone != tt.gone {
				t.Errorf("deleted %q, want %q", gone, tt.gone)
			}
		})
	}
}
