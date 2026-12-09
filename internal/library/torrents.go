package library

import (
	"errors"
	"fmt"
	"strings"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/store"
)

// Pending is a torrent that is still fetching its metadata.
type Pending struct {
	InfoHash string
	Name     string
	Peers    int
	AddedAt  int64
}

// Added is the result of adding a torrent.
type Added struct {
	InfoHash string
	Name     string
	Ready    bool
}

// AddMagnet adds a torrent by magnet link. Its items appear once metadata has
// been fetched from peers.
func (l *Library) AddMagnet(uri string) (Added, error) {
	infoHash, name, err := l.engine.AddMagnet(uri)
	if err != nil {
		return Added{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if existing, err := l.store.Torrent(infoHash); err == nil && existing.MetaInfo != nil {
		// Already in the library: hand the engine the metadata we have, so it
		// does not wait to fetch it from peers again.
		if _, err := l.engine.AddTorrentFile(existing.MetaInfo); err != nil {
			return Added{}, mapErr(err)
		}
		return Added{InfoHash: infoHash, Name: existing.Name, Ready: true}, nil
	}
	err = l.store.AddTorrent(store.Torrent{
		InfoHash: infoHash, Name: name, Magnet: strings.TrimSpace(uri), AddedAt: now(),
	})
	if err != nil {
		return Added{}, mapErr(err)
	}
	l.awaitMeta(infoHash)
	return Added{InfoHash: infoHash, Name: name}, nil
}

// AddTorrentFile adds a torrent from the contents of a .torrent file.
func (l *Library) AddTorrentFile(data []byte) (Added, error) {
	meta, err := l.engine.AddTorrentFile(data)
	if err != nil {
		return Added{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := l.store.AddTorrent(store.Torrent{InfoHash: meta.InfoHash, Name: meta.Name, AddedAt: now()}); err != nil {
		return Added{}, mapErr(err)
	}
	if err := l.adopt(meta); err != nil {
		return Added{}, mapErr(err)
	}
	return Added{InfoHash: meta.InfoHash, Name: meta.Name, Ready: true}, nil
}

// awaitMeta waits in the background for a magnet's metadata, then turns its
// video files into library items.
func (l *Library) awaitMeta(infoHash string) {
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		meta, err := l.engine.WaitMeta(l.ctx, infoHash)
		if err != nil {
			return // removed or shutting down
		}
		if err := l.adopt(meta); err != nil {
			l.log.Error("could not store torrent metadata", "infoHash", infoHash, "error", err)
			return
		}
		l.log.Info("metadata fetched", "infoHash", infoHash, "name", meta.Name)
	}()
}

// adopt stores a torrent's metadata and creates items for its video files.
func (l *Library) adopt(meta engine.Meta) error {
	if err := l.store.SetTorrentMeta(meta.InfoHash, meta.Name, meta.TorrentFile); err != nil {
		return err
	}
	if err := l.store.AddItems(itemsFor(meta, now(), l.knownShow), metadata.Normalize); err != nil {
		return err
	}
	if err := l.store.SetParsed(meta.InfoHash, parserVersion); err != nil {
		return err
	}
	l.meta.Wake()
	l.warmNow()
	l.askSwarm(meta.InfoHash)
	return nil
}

// knownShow reports whether the library has a show of the given name.
func (l *Library) knownShow(name string) bool {
	ok, err := l.store.HasTitle(store.Show, metadata.Normalize(name))
	return err == nil && ok
}

// itemsFor picks the files of a torrent that belong in the library: videos,
// minus small "sample" clips that sit next to a full-length file. The files
// are parsed together (see parseFiles).
func itemsFor(meta engine.Meta, addedAt int64, knownShow func(string) bool) []store.Item {
	var largest int64
	for _, f := range meta.Files {
		if f.Video && f.Size > largest {
			largest = f.Size
		}
	}
	var files []engine.File
	for _, f := range meta.Files {
		if !f.Video {
			continue
		}
		if strings.Contains(strings.ToLower(f.Path), "sample") && f.Size < largest/4 {
			continue
		}
		files = append(files, f)
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	parsed := parseFiles(paths, meta.Name, knownShow)
	items := make([]store.Item, 0, len(files))
	for i, f := range files {
		p := parsed[i]
		items = append(items, store.Item{
			InfoHash: meta.InfoHash, FileIndex: f.Index, Path: f.Path, Size: f.Size,
			Title: p.Title, Year: p.Year, Kind: p.Kind, Season: p.Season, Episode: p.Episode,
			EpisodeEnd: p.EpisodeEnd, AddedAt: addedAt,
		})
	}
	return items
}

// DeleteTorrent removes a torrent, its items and its cached data, and the
// titles left without items.
func (l *Library) DeleteTorrent(infoHash string) error {
	items, err := l.store.Items()
	if err != nil {
		return mapErr(err)
	}
	gone, err := l.store.DeleteTorrent(infoHash)
	if err != nil {
		return mapErr(err)
	}
	l.meta.Forget(gone...)
	for _, it := range items {
		if it.InfoHash == infoHash {
			l.removeThumb(it.ID)
			l.forgetMedia(it.ID)
		}
	}
	if err := l.engine.Purge(infoHash); err != nil && !errors.Is(err, engine.ErrNotFound) {
		return mapErr(err)
	}
	return nil
}
