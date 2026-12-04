package library

import (
	"errors"
	"math"
	"sort"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/store"
)

// maxRanges caps the downloaded ranges reported for one file.
const maxRanges = 64

// ItemStats is the live download state of an item's file, cheap enough to
// poll every second while playing.
type ItemStats struct {
	// Loaded says the torrent is in the engine; when it is not, nothing is
	// being transferred and the rest is zero.
	Loaded                   bool
	Peers, Seeders           int
	DownloadRate, UploadRate int64
	Size                     int64
	// Completed counts the file's verified pieces, so it can trail the
	// item's Cached, which also counts pieces still arriving.
	Completed int64
	// Ranges are the downloaded parts of the file as [start, end] fractions
	// of its size, in order, at most maxRanges of them.
	Ranges [][2]float64
}

// ItemStats returns the live download state of an item's file.
func (l *Library) ItemStats(id int64) (ItemStats, error) {
	it, err := l.store.Item(id)
	if err != nil {
		return ItemStats{}, mapErr(err)
	}
	out := ItemStats{Size: it.Size, Ranges: [][2]float64{}}
	st, err := l.engine.TorrentStats(it.InfoHash)
	if errors.Is(err, engine.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return ItemStats{}, mapErr(err)
	}
	out.Loaded = true
	out.Peers, out.Seeders = st.Peers, st.Seeders
	out.DownloadRate, out.UploadRate = st.DownloadRate, st.UploadRate
	size, ranges, err := l.engine.FileRanges(it.InfoHash, it.FileIndex)
	if errors.Is(err, engine.ErrNotReady) {
		return out, nil
	}
	if err != nil {
		return ItemStats{}, mapErr(err)
	}
	out.Completed = rangeBytes(ranges)
	if size > 0 {
		for _, r := range capRanges(ranges, maxRanges) {
			out.Ranges = append(out.Ranges, [2]float64{round4(float64(r.Start) / float64(size)), round4(float64(r.End) / float64(size))})
		}
	}
	return out, nil
}

// capRanges merges ranges until there are at most n, closing the smallest
// gaps first, so the picture stays as close to the truth as n allows.
func capRanges(rs []engine.Range, n int) []engine.Range {
	if len(rs) <= n || n < 1 {
		return rs
	}
	// gaps[i] is the gap before rs[i+1].
	gaps := make([]int, len(rs)-1)
	for i := range gaps {
		gaps[i] = i
	}
	sort.SliceStable(gaps, func(a, b int) bool {
		return rs[gaps[a]+1].Start-rs[gaps[a]].End < rs[gaps[b]+1].Start-rs[gaps[b]].End
	})
	closed := make([]bool, len(rs)-1)
	for _, g := range gaps[:len(rs)-n] {
		closed[g] = true
	}
	out := []engine.Range{rs[0]}
	for i := 1; i < len(rs); i++ {
		if closed[i-1] {
			out[len(out)-1].End = rs[i].End
		} else {
			out = append(out, rs[i])
		}
	}
	return out
}

func rangeBytes(rs []engine.Range) int64 {
	var n int64
	for _, r := range rs {
		n += r.End - r.Start
	}
	return n
}

// covered reports whether ranges hold every byte from start to end.
func covered(rs []engine.Range, start, end int64) bool {
	for _, r := range rs {
		if r.Start <= start && end <= r.End {
			return true
		}
	}
	return false
}

func round4(f float64) float64 {
	return math.Round(f*1e4) / 1e4
}

// Transfer states.
const (
	transferMetadata    = "metadata"
	transferDownloading = "downloading"
	transferSeeding     = "seeding"
	transferIdle        = "idle"
)

// Transfer is a torrent loaded in the engine, for the activity screen.
type Transfer struct {
	InfoHash string
	// Name is the torrent's name, or the magnet's display name until the
	// metadata has arrived.
	Name string
	// State is what the torrent is doing now: fetching its metadata,
	// downloading, uploading (seeding), or nothing ("metadata",
	// "downloading", "seeding", "idle").
	State string
	// Peers is the number of connected peers, Seeders those of them that
	// have the whole torrent.
	Peers, Seeders int
	// Size is the torrent's total size; nil until its metadata has arrived.
	Size      *int64
	Completed int64
	// DownloadRate and UploadRate are in bytes per second.
	DownloadRate, UploadRate int64
	Streaming                bool
	ItemIDs                  []int64
}

// Activity returns every torrent loaded in the engine, by name.
func (l *Library) Activity() ([]Transfer, error) {
	items, err := l.store.Items()
	if err != nil {
		return nil, mapErr(err)
	}
	ids := map[string][]int64{}
	for _, it := range items {
		ids[it.InfoHash] = append(ids[it.InfoHash], it.ID)
	}
	out := []Transfer{}
	for hash, s := range l.engine.Stats() {
		t := Transfer{
			InfoHash: hash, Name: s.Name, Peers: s.Peers, Seeders: s.Seeders, Completed: s.Completed,
			DownloadRate: s.DownloadRate, UploadRate: s.UploadRate,
			Streaming: l.engine.Streaming(hash), ItemIDs: ids[hash],
		}
		if s.Ready {
			t.Size = &s.Size
		}
		switch {
		case !s.Ready:
			t.State = transferMetadata
		case s.DownloadRate > 0:
			t.State = transferDownloading
		case s.UploadRate > 0:
			t.State = transferSeeding
		default:
			t.State = transferIdle
		}
		if t.ItemIDs == nil {
			t.ItemIDs = []int64{}
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].InfoHash < out[j].InfoHash
	})
	return out, nil
}

// nextEpisodes maps each episode to the next episode of the same show that
// is in the library, in season and episode order. Episodes without a season
// number count as season 0. When the next episode is in several files, the
// one from the same torrent is preferred, then the oldest item. A file of
// several episodes leads to the episode after its last one.
func nextEpisodes(items []store.Item) map[int64]int64 {
	shows := map[int64][]store.Item{}
	for _, it := range items {
		if it.Kind == "episode" && it.Episode != nil && it.TitleID != 0 {
			shows[it.TitleID] = append(shows[it.TitleID], it)
		}
	}
	key := func(it store.Item) [2]int {
		s := 0
		if it.Season != nil {
			s = *it.Season
		}
		return [2]int{s, *it.Episode}
	}
	less := func(a, b [2]int) bool { return a[0] < b[0] || a[0] == b[0] && a[1] < b[1] }
	next := map[int64]int64{}
	for _, eps := range shows {
		sort.Slice(eps, func(i, j int) bool {
			ki, kj := key(eps[i]), key(eps[j])
			if ki != kj {
				return less(ki, kj)
			}
			return eps[i].ID < eps[j].ID
		})
		for i, it := range eps {
			// A file of several episodes is followed by the one after its last.
			last := key(it)
			if it.EpisodeEnd != nil {
				last[1] = max(last[1], *it.EpisodeEnd)
			}
			j := i + 1
			for j < len(eps) && !less(last, key(eps[j])) {
				j++
			}
			if j == len(eps) {
				continue
			}
			pick := eps[j]
			for k := j; k < len(eps) && key(eps[k]) == key(eps[j]); k++ {
				if eps[k].InfoHash == it.InfoHash {
					pick = eps[k]
					break
				}
			}
			next[it.ID] = pick.ID
		}
	}
	return next
}
