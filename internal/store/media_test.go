package store

import (
	"strings"
	"testing"
)

func TestMedia(t *testing.T) {
	s := openStore(t)
	if err := s.AddTorrent(Torrent{InfoHash: "h", AddedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddItems([]Item{{InfoHash: "h", Path: "a.mkv", Title: "A", Kind: "movie", AddedAt: 1}}, strings.ToLower); err != nil {
		t.Fatal(err)
	}
	id := must(s.Items())[0].ID

	if _, err := s.Media(id); err != ErrNotFound {
		t.Fatalf("before probing: %v", err)
	}
	if err := s.SetSubtitlesExtracted(id, 5); err != ErrNotFound {
		t.Errorf("extraction recorded before probing: %v", err)
	}
	if err := s.SetProbe(id, []byte(`{"format":{}}`), 2); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSubtitlesExtracted(id, 3); err != nil {
		t.Fatal(err)
	}
	m, err := s.Media(id)
	if err != nil || string(m.Probe) != `{"format":{}}` || m.ProbedAt != 2 || m.SubtitlesAt != 3 {
		t.Fatalf("media = %+v, %v", m, err)
	}
	if err := s.SetProbe(999, []byte(`{}`), 2); err != ErrNotFound {
		t.Errorf("probe of a missing item: %v", err)
	}

	// The row goes with its item.
	if _, _, _, err := s.DeleteItem(id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Media(id); err != ErrNotFound {
		t.Errorf("after deleting the item: %v", err)
	}
}
