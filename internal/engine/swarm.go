package engine

import (
	"bytes"
	"context"
	"net/url"
	"sync"
	"time"

	"github.com/anacrolix/torrent/metainfo"
	trackerclient "github.com/anacrolix/torrent/tracker"
	"github.com/anacrolix/torrent/types/infohash"
)

// maxTrackers bounds how many trackers one check asks: some magnets list
// dozens, and the first few answer as well as all of them.
const maxTrackers = 12

// scrapeTimeout bounds a check, so a silent tracker cannot hold it up.
const scrapeTimeout = 10 * time.Second

// Swarm asks a torrent's trackers how many seeders and leechers it has,
// whether or not the torrent is loaded. magnet and torrentFile are where its
// trackers are read from; either may be empty. ok is false when the engine is
// offline, the torrent has no trackers, or none of them answered. A tracker
// that reports no seeders, no leechers and no completed downloads does not
// count as an answer: trackers say that of a hash they have never seen, so it
// says nothing about the torrent.
func (e *Engine) Swarm(ctx context.Context, infoHash, magnet string, torrentFile []byte) (seeders, leechers int, ok bool) {
	if e.offline {
		return 0, 0, false
	}
	ctx, cancel := context.WithTimeout(ctx, scrapeTimeout)
	defer cancel()
	return scrape(ctx, trackersOf(magnet, torrentFile), infoHash)
}

// trackersOf returns the distinct http, https and udp tracker URLs of a
// magnet link and a .torrent, the magnet's first, at most maxTrackers. Other
// schemes are skipped: the tracker client cannot scrape them.
func trackersOf(magnet string, torrentFile []byte) []string {
	var all []string
	if magnet != "" {
		if m, err := metainfo.ParseMagnetV2Uri(magnet); err == nil {
			all = append(all, m.Trackers...)
		}
	}
	if len(torrentFile) > 0 {
		if mi, err := metainfo.Load(bytes.NewReader(torrentFile)); err == nil {
			all = append(all, mi.UpvertedAnnounceList().DistinctValues()...)
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, tr := range all {
		if len(out) == maxTrackers {
			break
		}
		u, err := url.Parse(tr)
		if err != nil || seen[tr] {
			continue
		}
		switch u.Scheme {
		case "http", "https", "udp":
			seen[tr] = true
			out = append(out, tr)
		}
	}
	return out
}

// scrape asks every tracker at once and returns the answer with the most
// seeders. Each request is bounded by ctx.
func scrape(ctx context.Context, trackers []string, infoHash string) (seeders, leechers int, ok bool) {
	var ih infohash.T
	if err := ih.FromHexString(infoHash); err != nil {
		return 0, 0, false
	}
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, tr := range trackers {
		wg.Go(func() {
			cl, err := trackerclient.NewClient(tr, trackerclient.NewClientOpts{})
			if err != nil {
				return
			}
			defer cl.Close()
			resp, err := cl.Scrape(ctx, []infohash.T{ih})
			if err != nil || len(resp) == 0 {
				return
			}
			r := resp[0]
			if r.Seeders == 0 && r.Leechers == 0 && r.Completed == 0 {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if !ok || int(r.Seeders) > seeders {
				seeders, leechers, ok = int(r.Seeders), int(r.Leechers), true
			}
		})
	}
	wg.Wait()
	return seeders, leechers, ok
}
