// Command devseed seeds one local file on loopback and prints a magnet link
// that points straight at it. Paste the link into a Phinema started with
// PHINEMA_OFFLINE=true to exercise the whole pipeline without touching the
// public BitTorrent network.
//
//	go run ./cmd/devseed path/to/video.mp4
package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/piotutic/phinema/internal/engine"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: devseed <file>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "devseed:", err)
		os.Exit(1)
	}
}

func run(file string) error {
	file, err := filepath.Abs(file)
	if err != nil {
		return err
	}

	info := metainfo.Info{PieceLength: 256 << 10}
	if err := info.BuildFromFilePath(file); err != nil {
		return err
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		return err
	}
	var torrentFile bytes.Buffer
	if err := (&metainfo.MetaInfo{InfoBytes: infoBytes}).Write(&torrentFile); err != nil {
		return err
	}

	// The file's own directory is the data dir, so the seeder finds it in place.
	eng, err := engine.New(engine.Config{DataDir: filepath.Dir(file), Flat: true, Seed: true, Offline: true})
	if err != nil {
		return err
	}
	defer eng.Close()

	meta, err := eng.AddTorrentFile(torrentFile.Bytes())
	if err != nil {
		return err
	}
	t, _ := eng.Client().Torrent(metainfo.NewHashFromHex(meta.InfoHash))
	if err := t.VerifyDataContext(context.Background()); err != nil {
		return err
	}

	q := url.Values{
		"dn":   {meta.Name},
		"x.pe": {fmt.Sprintf("127.0.0.1:%d", eng.Client().LocalPort())},
	}
	fmt.Println("magnet:?xt=urn:btih:" + meta.InfoHash + "&" + q.Encode())
	fmt.Fprintln(os.Stderr, "seeding on loopback; Ctrl-C to stop")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	<-ctx.Done()
	return nil
}
