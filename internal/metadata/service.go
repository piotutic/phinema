package metadata

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
)

const (
	// sweepEvery is how often the worker looks for titles due a lookup when
	// nothing wakes it.
	sweepEvery = time.Hour
	// retryNone is how long a title that found no confident match waits
	// before it is looked up again.
	retryNone = 7 * 24 * time.Hour
	// A failed lookup is retried after retryFailed, doubling with each
	// failure up to retryFailedMax.
	retryFailed    = time.Hour
	retryFailedMax = 24 * time.Hour
	// refreshAfter is the age at which metadata is fetched again.
	refreshAfter = 90 * 24 * time.Hour
	// expireAfter is the age at which metadata that could not be refreshed
	// is dropped: TMDB's terms allow caching its content for six months.
	expireAfter = 180 * 24 * time.Hour
	// applyTimeout bounds fetching one title with its seasons and images.
	applyTimeout = 5 * time.Minute
	// maxCandidates bounds the remembered candidate posters.
	maxCandidates = 500
)

// Image roles: the kind of picture, which is also the file name prefix.
const (
	Poster   = "poster"
	Backdrop = "backdrop"
	Still    = "still"
	Profile  = "profile"
)

// Options configures a Service.
type Options struct {
	Store    *store.Store
	Settings *settings.Settings
	// Dir holds the downloaded images, in one directory per title.
	Dir string
	// Version goes into the User-Agent of requests to TMDB.
	Version string
	Logger  *slog.Logger
	// APIBase and ImageBase replace the TMDB hosts, and Retry the first wait
	// after a 429 or 5xx answer. Tests set them to reach a fake TMDB.
	APIBase, ImageBase string
	Retry              time.Duration
}

// Service matches titles in the background and answers the manual matching
// calls of the API.
type Service struct {
	store    *store.Store
	settings *settings.Settings
	dir      string
	provider provider
	log      *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	wake   chan struct{}
	// retryFailed asks the next sweep to retry failed lookups, which may have
	// failed for want of a valid key.
	retryFailed atomic.Bool

	mu         sync.Mutex
	lastErr    string
	locks      map[int64]chan struct{} // titles being written
	candidates map[candidateKey]string // poster paths of candidates shown
}

// New builds a Service. Call Start to begin background matching.
func New(o Options) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		store:      o.Store,
		settings:   o.Settings,
		dir:        o.Dir,
		log:        cmp.Or(o.Logger, slog.Default()),
		ctx:        ctx,
		cancel:     cancel,
		wake:       make(chan struct{}, 1),
		locks:      map[int64]chan struct{}{},
		candidates: map[candidateKey]string{},
	}
	s.provider = newTMDB(tmdbOptions{
		Key:     func() string { return settings.Get(o.Settings, settings.TMDBKey) },
		Version: o.Version, APIBase: o.APIBase, ImageBase: o.ImageBase, Retry: o.Retry,
	})
	settings.Watch(o.Settings, settings.TMDBKey, func(string) {
		s.retryFailed.Store(true)
		s.setErr(nil)
		s.Wake()
	})
	settings.Watch(o.Settings, settings.MetadataLanguage, func(string) { s.Wake() })
	return s
}

// Start begins background matching.
func (s *Service) Start() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		tick := time.NewTicker(sweepEvery)
		defer tick.Stop()
		for {
			s.sweep()
			select {
			case <-s.ctx.Done():
				return
			case <-s.wake:
			case <-tick.C:
			}
		}
	}()
}

// Close stops background work.
func (s *Service) Close() {
	s.cancel()
	s.wg.Wait()
}

// Wake asks the worker to look for titles to match now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// enabled reports whether an API key is set.
func (s *Service) enabled() bool {
	return settings.Get(s.settings, settings.TMDBKey) != ""
}

// Status is the state of metadata for the status API.
type Status struct {
	Enabled bool
	// Waiting counts the titles waiting to be matched or fetched.
	Waiting int
	// Error is the last problem that stops all lookups, such as a refused key.
	Error string
}

// Status reports whether metadata is on and how much work is queued.
func (s *Service) Status() (Status, error) {
	titles, err := s.store.Titles()
	if err != nil {
		return Status{}, err
	}
	st := Status{Enabled: s.enabled()}
	for _, t := range titles {
		if t.Match == store.MatchPending || (matched(t) && t.FetchedAt == 0) {
			st.Waiting++
		}
	}
	s.mu.Lock()
	st.Error = s.lastErr
	s.mu.Unlock()
	return st, nil
}

func (s *Service) setErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.lastErr = ""
	} else {
		s.lastErr = err.Error()
	}
}

// lock serialises writes to one title's metadata and images.
func (s *Service) lock(id int64) (unlock func()) {
	for {
		s.mu.Lock()
		busy, ok := s.locks[id]
		if !ok {
			s.locks[id] = make(chan struct{})
			s.mu.Unlock()
			return func() {
				s.mu.Lock()
				close(s.locks[id])
				delete(s.locks, id)
				s.mu.Unlock()
			}
		}
		s.mu.Unlock()
		<-busy
	}
}

func (s *Service) title(id int64) (store.Title, error) {
	t, err := s.store.Title(id)
	if errors.Is(err, store.ErrNotFound) {
		return t, ErrNotFound
	}
	return t, err
}

// timeNow is the clock; tests move it.
var timeNow = time.Now
