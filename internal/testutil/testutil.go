// Package testutil builds small torrents and loopback seeders for tests.
package testutil

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/piotutic/phinema/internal/engine"
)

// PieceLength is the piece size of torrents made by Seed.
const PieceLength = 256 << 10

// Seeded is a torrent being seeded on loopback by its own engine.
type Seeded struct {
	Engine      *engine.Engine
	Meta        engine.Meta
	TorrentFile []byte
}

// RandomBytes returns n deterministic pseudo-random bytes.
func RandomBytes(seed int64, n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// Seed writes files under a fresh directory, builds a torrent named name from
// them and seeds it. With a single entry whose key equals name, the torrent
// is a single-file torrent.
func Seed(t *testing.T, name string, files map[string][]byte) *Seeded {
	t.Helper()
	dir := t.TempDir()
	for rel, data := range files {
		full := filepath.Join(dir, name, rel)
		if rel == name && len(files) == 1 {
			full = filepath.Join(dir, name)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return SeedPath(t, filepath.Join(dir, name))
}

// SeedPath seeds an existing file or directory in place.
func SeedPath(t *testing.T, root string) *Seeded {
	t.Helper()
	info := metainfo.Info{PieceLength: PieceLength}
	if err := info.BuildFromFilePath(root); err != nil {
		t.Fatal(err)
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var torrentFile bytes.Buffer
	if err := (&metainfo.MetaInfo{InfoBytes: infoBytes}).Write(&torrentFile); err != nil {
		t.Fatal(err)
	}

	eng, err := engine.New(engine.Config{DataDir: filepath.Dir(root), Flat: true, Seed: true, Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	meta, err := eng.AddTorrentFile(torrentFile.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	tor, _ := eng.Client().Torrent(metainfo.NewHashFromHex(meta.InfoHash))
	if err := tor.VerifyDataContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := eng.Stats()[meta.InfoHash]; s.Completed != tor.Length() {
		t.Fatalf("seeder has %d of %d bytes", s.Completed, tor.Length())
	}
	return &Seeded{Engine: eng, Meta: meta, TorrentFile: torrentFile.Bytes()}
}

// Magnet returns a magnet link that names the seeder as a direct peer, so a
// client with DHT and trackers disabled can still fetch the metadata.
func (s *Seeded) Magnet() string {
	q := url.Values{
		"dn":   {s.Meta.Name},
		"x.pe": {fmt.Sprintf("127.0.0.1:%d", s.Engine.Client().LocalPort())},
	}
	return "magnet:?xt=urn:btih:" + s.Meta.InfoHash + "&" + q.Encode()
}

// Connect points a downloading engine at the seeder for this torrent. It
// reports false while the torrent is not loaded in the downloader.
func (s *Seeded) Connect(downloader *engine.Engine) bool {
	tor, ok := downloader.Client().Torrent(metainfo.NewHashFromHex(s.Meta.InfoHash))
	if !ok {
		return false
	}
	tor.AddClientPeer(s.Engine.Client())
	return true
}

// FileIndex returns the index of the file whose path ends in suffix.
func (s *Seeded) FileIndex(t *testing.T, suffix string) int {
	t.Helper()
	for _, f := range s.Meta.Files {
		if len(f.Path) >= len(suffix) && f.Path[len(f.Path)-len(suffix):] == suffix {
			return f.Index
		}
	}
	t.Fatalf("no file ending in %q in %+v", suffix, s.Meta.Files)
	return -1
}
