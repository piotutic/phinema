package engine

import (
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"golang.org/x/time/rate"
)

// rateEvery is how often transfer rates are sampled.
const rateEvery = time.Second

// rates samples every torrent's transfer counters once a second and keeps
// the rates of the last interval, so that reading a rate costs a map lookup.
type rates struct {
	mu   sync.Mutex
	last map[string]rateSample
	done chan struct{}
	wg   sync.WaitGroup
}

type rateSample struct {
	at            time.Time
	read, written int64
	down, up      int64 // bytes per second over the previous interval
}

func startRates(client *torrent.Client) *rates {
	r := &rates{last: map[string]rateSample{}, done: make(chan struct{})}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		tick := time.NewTicker(rateEvery)
		defer tick.Stop()
		for {
			select {
			case <-r.done:
				return
			case now := <-tick.C:
				r.sample(client.Torrents(), now)
			}
		}
	}()
	return r
}

func (r *rates) sample(ts []*torrent.Torrent, now time.Time) {
	// The map is replaced, never changed, so the old one can be read unlocked.
	r.mu.Lock()
	last := r.last
	r.mu.Unlock()
	next := make(map[string]rateSample, len(ts))
	for _, t := range ts {
		st := t.Stats()
		s := rateSample{at: now, read: st.BytesReadUsefulData.Int64(), written: st.BytesWrittenData.Int64()}
		prev, ok := last[t.InfoHash().HexString()]
		if !ok {
			// Added since the last sample, with counters that started at
			// zero: everything it moved, it moved within one interval.
			prev = rateSample{at: now.Add(-rateEvery)}
		}
		if secs := now.Sub(prev.at).Seconds(); secs > 0 {
			s.down = max(0, int64(float64(s.read-prev.read)/secs))
			s.up = max(0, int64(float64(s.written-prev.written)/secs))
		}
		next[t.InfoHash().HexString()] = s
	}
	r.mu.Lock()
	r.last = next
	r.mu.Unlock()
}

// get returns the download and upload rate of a torrent in bytes per second.
func (r *rates) get(infoHash string) (down, up int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.last[infoHash]
	return s.down, s.up
}

func (r *rates) stop() {
	close(r.done)
	r.wg.Wait()
}

// rateBurst is the token bucket size of both rate limiters. The client
// requires it to hold a whole upload chunk, and truncates each read from a
// peer to it, so a small burst would stall downloads in tiny reads. Peer
// requests are capped at 1 MiB (the client's MaxAllocPeerRequestDataPerConn),
// so a fixed 1 MiB fits every chunk, whatever the limit is changed to.
const rateBurst = 1 << 20

func newLimiter(bytesPerSec int) *rate.Limiter {
	l := rate.NewLimiter(rate.Inf, rateBurst)
	setRate(l, bytesPerSec)
	return l
}

func setRate(l *rate.Limiter, bytesPerSec int) {
	if bytesPerSec <= 0 {
		l.SetLimit(rate.Inf)
	} else {
		l.SetLimit(rate.Limit(bytesPerSec))
	}
}

// SetUploadRate changes the upload cap in bytes per second; 0 is unlimited.
func (e *Engine) SetUploadRate(bytesPerSec int) {
	setRate(e.up, bytesPerSec)
}

// SetDownloadRate changes the download cap in bytes per second; 0 is
// unlimited.
func (e *Engine) SetDownloadRate(bytesPerSec int) {
	setRate(e.down, bytesPerSec)
}
