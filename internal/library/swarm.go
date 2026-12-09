package library

import "github.com/piotutic/phinema/internal/store"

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
