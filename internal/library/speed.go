package library

import "time"

// Remembering the download speed: while a torrent downloads, its rate is
// sampled, and the peak of each burst of downloading is stored as the
// torrent's speed once the burst ends. Playing from disk downloads nothing,
// so it records nothing.

const (
	// speedEvery is how often the download rates are sampled.
	speedEvery = 5 * time.Second
	// burstGap is how long a torrent downloads nothing before its burst
	// ends; a shorter pause, as when a player has buffered enough, is part
	// of the same burst.
	burstGap = time.Minute
	// burstMin is the fewest bytes a burst must move for its peak to be
	// stored: a smaller one is limited by what was asked for, not by the
	// swarm.
	burstMin = 8 << 20
)

// burst is the download of one torrent so far.
type burst struct {
	last  time.Time // the last sample with a download
	moved int64     // bytes, a sample counting as its rate times speedEvery
	peak  int64     // bytes per second
}

// bursts follows the bursts of downloading of every torrent from samples of
// their rates. A zero value is ready to use.
type bursts struct {
	open map[string]*burst
}

// observe takes a sample of the download rates in bytes per second, keyed
// by info hash, a missing torrent having rate 0, taken at now. It returns
// the peak rate of each burst that ended with this sample and moved at
// least burstMin bytes.
func (b *bursts) observe(rates map[string]int64, now time.Time) map[string]int64 {
	if b.open == nil {
		b.open = make(map[string]*burst)
	}
	for h, rate := range rates {
		if rate <= 0 {
			continue
		}
		u := b.open[h]
		if u == nil {
			u = &burst{}
			b.open[h] = u
		}
		u.last = now
		u.moved += rate * int64(speedEvery/time.Second)
		u.peak = max(u.peak, rate)
	}
	var ended map[string]int64
	for h, u := range b.open {
		if now.Sub(u.last) < burstGap {
			continue
		}
		// Dropped whether stored or not, so a torrent leaves nothing behind.
		delete(b.open, h)
		if u.moved < burstMin {
			continue
		}
		if ended == nil {
			ended = make(map[string]int64)
		}
		ended[h] = u.peak
	}
	return ended
}

// speedLoop samples the download rates every speedEvery and stores the peak
// of each burst that ends. Its time is the ticker's, not the package clock.
func (l *Library) speedLoop() {
	defer l.wg.Done()
	tick := time.NewTicker(speedEvery)
	defer tick.Stop()
	var b bursts
	for {
		select {
		case <-l.ctx.Done():
			return
		case now := <-tick.C:
			stats := l.engine.Stats()
			rates := make(map[string]int64, len(stats))
			for h, s := range stats {
				rates[h] = s.DownloadRate
			}
			for h, peak := range b.observe(rates, now) {
				if err := l.store.SetSpeed(h, peak); err != nil {
					l.log.Warn("could not store a download speed", "infoHash", h, "error", err)
				}
			}
		}
	}
}
