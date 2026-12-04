package engine

import (
	"os"

	"github.com/anacrolix/torrent"
)

// Stats is the live state of a loaded torrent.
type Stats struct {
	// Name is the torrent's name, or the magnet's display name until the
	// metadata has arrived.
	Name  string
	Ready bool
	// Peers is the number of connected peers, Seeders those of them that
	// have the whole torrent.
	Peers, Seeders int
	// Size is the total size of the torrent; 0 until Ready.
	Size      int64
	Completed int64
	// DownloadRate and UploadRate are in bytes of torrent data per second,
	// averaged over about the last second.
	DownloadRate, UploadRate int64
	// FileCompleted is indexed by file index; empty until Ready. Only Stats
	// fills it.
	FileCompleted []int64
}

// Range is a span of bytes, Start inclusive and End exclusive.
type Range struct {
	Start, End int64
}

// Stats returns the live state of every loaded torrent, keyed by info hash.
func (e *Engine) Stats() map[string]Stats {
	out := map[string]Stats{}
	for _, t := range e.client.Torrents() {
		s := e.statsOf(t)
		if s.Ready {
			files := t.Files()
			s.FileCompleted = make([]int64, len(files))
			for i, f := range files {
				s.FileCompleted[i] = f.BytesCompleted()
			}
		}
		out[t.InfoHash().HexString()] = s
	}
	return out
}

// TorrentStats returns the live state of one loaded torrent, without
// FileCompleted.
func (e *Engine) TorrentStats(infoHash string) (Stats, error) {
	t, err := e.lookup(infoHash)
	if err != nil {
		return Stats{}, err
	}
	return e.statsOf(t), nil
}

func (e *Engine) statsOf(t *torrent.Torrent) Stats {
	ts := t.Stats()
	s := Stats{Name: t.Name(), Peers: ts.ActivePeers, Seeders: ts.ConnectedSeeders}
	s.DownloadRate, s.UploadRate = e.rates.get(t.InfoHash().HexString())
	if t.Info() != nil {
		s.Ready = true
		s.Size = t.Length()
		s.Completed = t.BytesCompleted()
	}
	return s
}

// FileRanges returns the downloaded parts of one file as byte ranges within
// the file, in order and merged. Only verified pieces count.
func (e *Engine) FileRanges(infoHash string, index int) (size int64, ranges []Range, err error) {
	f, err := e.file(infoHash, index)
	if err != nil {
		return 0, nil, err
	}
	var off int64
	for _, ps := range f.State() {
		if ps.Complete {
			if n := len(ranges); n > 0 && ranges[n-1].End == off {
				ranges[n-1].End += ps.Bytes
			} else {
				ranges = append(ranges, Range{off, off + ps.Bytes})
			}
		}
		off += ps.Bytes
	}
	return f.Length(), ranges, nil
}

// Streaming reports whether any reader is open on the torrent.
func (e *Engine) Streaming(infoHash string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.readers[infoHash] > 0
}

// HasData reports whether the torrent has a data directory on disk.
func (e *Engine) HasData(infoHash string) bool {
	if e.flat {
		return false
	}
	_, err := os.Stat(e.torrentDir(infoHash))
	return err == nil
}
