package library

import (
	"testing"
	"time"
)

func TestBursts(t *testing.T) {
	const MiB = 1 << 20
	at := func(s int) time.Time { return time.Unix(1000, 0).Add(time.Duration(s) * time.Second) }
	var b bursts
	none := func(step string, got map[string]int64) {
		t.Helper()
		if len(got) != 0 {
			t.Fatalf("%s: ended %v, want nothing", step, got)
		}
	}
	// Three samples at 2, 4 and 3 MiB/s: 45 MiB moved, peak 4 MiB/s.
	none("downloading", b.observe(map[string]int64{"a": 2 * MiB}, at(0)))
	none("downloading", b.observe(map[string]int64{"a": 4 * MiB}, at(5)))
	none("downloading", b.observe(map[string]int64{"a": 3 * MiB}, at(10)))
	none("just stopped", b.observe(nil, at(15)))
	none("59 s after the last download", b.observe(nil, at(69)))
	if got := b.observe(nil, at(70)); len(got) != 1 || got["a"] != 4*MiB {
		t.Fatalf("a minute after the last download: %v, want a at 4 MiB/s", got)
	}
	none("reported once", b.observe(nil, at(75)))

	// Too small to say anything of the swarm: 5 MiB.
	none("a few pieces", b.observe(map[string]int64{"b": MiB}, at(100)))
	none("too small a burst", b.observe(nil, at(160)))

	// A pause shorter than the gap is one burst; two torrents do not mix.
	b.observe(map[string]int64{"c": 2 * MiB, "d": 9 * MiB}, at(200))
	b.observe(nil, at(230))
	b.observe(map[string]int64{"c": 6 * MiB}, at(250))
	got := b.observe(nil, at(260))
	if len(got) != 1 || got["d"] != 9*MiB {
		t.Fatalf("d ended alone: %v", got)
	}
	if got = b.observe(nil, at(310)); len(got) != 1 || got["c"] != 6*MiB {
		t.Fatalf("c ended after its pause: %v", got)
	}

	// Nothing downloading, as when playing from disk.
	none("idle", b.observe(map[string]int64{"e": 0}, at(400)))
	none("idle", b.observe(nil, at(500)))
}
