package store

import (
	"errors"
	"testing"
)

func TestSwarmIsStoredOnTheTorrent(t *testing.T) {
	s := openStore(t)
	if err := s.AddTorrent(Torrent{InfoHash: "aa", Name: "A", AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Torrent("aa")
	if err != nil {
		t.Fatal(err)
	}
	if got.Seeders != 0 || got.Leechers != 0 || got.SwarmAt != 0 || got.Speed != 0 {
		t.Fatalf("new torrent = %+v, want no swarm data", got)
	}
	if err := s.SetSwarm("aa", 41, 7, 1000); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSpeed("aa", 4<<20); err != nil {
		t.Fatal(err)
	}
	if got, err = s.Torrent("aa"); err != nil {
		t.Fatal(err)
	}
	if got.Seeders != 41 || got.Leechers != 7 || got.SwarmAt != 1000 || got.Speed != 4<<20 {
		t.Fatalf("after a check = %+v", got)
	}
	// A check without an answer keeps the speed.
	if err := s.SetSwarm("aa", -1, 0, 2000); err != nil {
		t.Fatal(err)
	}
	if got, err = s.Torrent("aa"); err != nil {
		t.Fatal(err)
	}
	if got.Seeders != -1 || got.SwarmAt != 2000 || got.Speed != 4<<20 {
		t.Fatalf("after a check without an answer = %+v", got)
	}
	// The torrent was deleted while it was being checked.
	if err := s.SetSwarm("gone", 5, 5, 3000); err != nil {
		t.Fatalf("SetSwarm on a deleted torrent: %v", err)
	}
	if err := s.SetSpeed("gone", 1); err != nil {
		t.Fatalf("SetSpeed on a deleted torrent: %v", err)
	}
	if _, err := s.Torrent("gone"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a write made a row for a deleted torrent: %v", err)
	}
}
