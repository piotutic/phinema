package library

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/store"
)

// How quickly an item would start playing, from what is on disk and what
// its torrent's trackers and last download said.
const (
	healthReady       = "ready"
	healthGood        = "good"
	healthSlow        = "slow"
	healthUnavailable = "unavailable"
	healthUnknown     = "unknown"
)

const (
	// readyBytes is how much of a file on disk makes it ready to play at
	// once. It stands for "the start of the file is on disk": the exact
	// byte ranges cost a walk over the file's pieces, too much for every
	// item on every poll.
	readyBytes = warmMin
	// fewSeeders is the number of seeders under which an item with no
	// known speed is slow.
	fewSeeders = 10
	// slowSpeed is the last download speed, in bytes per second, under
	// which an item is slow.
	slowSpeed = 1 << 20
)

// health says how quickly a file would start playing: cached of its size
// bytes are on disk, t is its torrent as stored, and connected is the
// number of seeders connected now (0 when the torrent is not loaded). It
// also returns the seeders it counted, -1 when nothing is known.
func health(cached, size int64, t store.Torrent, connected int) (state string, seeders int) {
	told := t.Seeders
	if t.SwarmAt == 0 {
		told = -1
	}
	seeders = max(told, connected)
	if told < 0 && connected == 0 {
		seeders = -1
	}
	switch {
	case size > 0 && cached >= min(readyBytes, size):
		return healthReady, seeders
	case seeders < 0:
		return healthUnknown, seeders
	case seeders == 0:
		return healthUnavailable, seeders
	case t.Speed > 0:
		if t.Speed < slowSpeed {
			return healthSlow, seeders
		}
		return healthGood, seeders
	case seeders < fewSeeders:
		return healthSlow, seeders
	}
	return healthGood, seeders
}

// Checking the swarms: each torrent's trackers are asked for its seeder
// count in the background, a few torrents a minute, so the counts stay
// recent without a burst of requests to the trackers. A new torrent and an
// opened title page ask for a check at once.

const (
	// swarmEvery is how often a round of checks runs, and swarmBatch how
	// many torrents a round checks at most.
	swarmEvery = time.Minute
	swarmBatch = 4
	// swarmFresh is how long a check counts for in the rounds; swarmStale
	// is how old it must be before an ask checks it again, so a title page
	// that polls does not check its torrents on every poll.
	swarmFresh = 30 * time.Minute
	swarmStale = 5 * time.Minute
	// swarmAsks is how many asks wait at most; the round finds the others.
	swarmAsks = 32
)

// swarmScrape asks a torrent's trackers for its swarm; tests answer for
// the trackers.
var swarmScrape = func(ctx context.Context, e *engine.Engine, t store.Torrent) (seeders, leechers int, ok bool) {
	return e.Swarm(ctx, t.InfoHash, t.Magnet, t.MetaInfo)
}

// swarmDue returns at most n of ts whose last check is swarmFresh old or
// older, the oldest check first; one never checked is the oldest.
func swarmDue(ts []store.Torrent, now int64, n int) []store.Torrent {
	var due []store.Torrent
	for _, t := range ts {
		if t.SwarmAt == 0 || now-t.SwarmAt >= int64(swarmFresh.Seconds()) {
			due = append(due, t)
		}
	}
	slices.SortStableFunc(due, func(a, b store.Torrent) int { return cmp.Compare(a.SwarmAt, b.SwarmAt) })
	return due[:min(n, len(due))]
}

// checkSwarm asks t's trackers for its swarm and stores the answer. A check
// without an answer is stored too, as -1 seeders, so a torrent no tracker
// knows waits swarmFresh like any other; one cut short by Close is not.
func (l *Library) checkSwarm(t store.Torrent) {
	seeders, leechers, ok := swarmScrape(l.ctx, l.engine, t)
	if l.ctx.Err() != nil {
		return
	}
	if !ok {
		seeders = -1
	}
	if err := l.store.SetSwarm(t.InfoHash, seeders, leechers, now()); err != nil {
		l.log.Warn("could not store a swarm check", "infoHash", t.InfoHash, "error", err)
	}
}

// askSwarm asks for a check of a torrent soon. It never blocks: with the
// queue full, the ask is dropped and a round finds the torrent.
func (l *Library) askSwarm(infoHash string) {
	select {
	case l.swarmAsk <- infoHash:
	default:
	}
}

// swarmLoop runs a round of checks at start and every swarmEvery, and the
// asks in between, one check at a time.
func (l *Library) swarmLoop() {
	defer l.wg.Done()
	tick := time.NewTicker(swarmEvery)
	defer tick.Stop()
	l.swarmRound()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-tick.C:
			l.swarmRound()
		case h := <-l.swarmAsk:
			// Read when handled, so an ask for a torrent since deleted, or
			// checked since it was asked for, is nothing.
			t, err := l.store.Torrent(h)
			if err != nil {
				if !errors.Is(err, store.ErrNotFound) {
					l.log.Warn("could not read a torrent to check", "infoHash", h, "error", err)
				}
				continue
			}
			if now()-t.SwarmAt < int64(swarmStale.Seconds()) {
				continue
			}
			l.checkSwarm(t)
		}
	}
}

// swarmRound checks the torrents whose check is the most out of date.
func (l *Library) swarmRound() {
	ts, err := l.store.Torrents()
	if err != nil {
		l.log.Warn("could not list torrents to check", "error", err)
		return
	}
	for _, t := range swarmDue(ts, now(), swarmBatch) {
		if l.ctx.Err() != nil {
			return
		}
		l.checkSwarm(t)
	}
}
