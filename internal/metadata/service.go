package metadata

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

type candidateKey struct {
	kind string
	id   int64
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

func matched(t store.Title) bool {
	return (t.Match == store.MatchAuto || t.Match == store.MatchManual) && t.ProviderID != nil
}

// due reports whether the worker should look a title up, or fetch its
// metadata again.
func due(t store.Title, now time.Time, lang string) bool {
	since := func(at int64) time.Duration { return now.Sub(time.Unix(at, 0)) }
	switch {
	case t.Match == store.MatchPending:
		return true
	case t.Match == store.MatchNone:
		return since(t.AttemptedAt) >= retryNone
	case t.Match == store.MatchFailed:
		wait := min(retryFailed<<min(max(t.Attempts-1, 0), 8), retryFailedMax)
		return since(t.AttemptedAt) >= wait
	case matched(t):
		return t.FetchedAt == 0 || t.Language != lang || since(t.FetchedAt) >= refreshAfter
	}
	return false
}

// sweep drops expired metadata and, with a key set, looks up every title
// that is due.
func (s *Service) sweep() {
	enabled := s.enabled()
	if enabled && s.retryFailed.Swap(false) {
		if err := s.store.RetryFailed(); err != nil {
			s.log.Error("metadata: requeue failed titles", "error", err)
		}
	}
	titles, err := s.store.Titles()
	if err != nil {
		s.log.Error("metadata: read titles", "error", err)
		return
	}
	now := timeNow()
	for _, t := range titles {
		if matched(t) && t.FetchedAt != 0 && now.Sub(time.Unix(t.FetchedAt, 0)) >= expireAfter {
			s.expire(t)
		}
	}
	if !enabled {
		return
	}
	lang := settings.Get(s.settings, settings.MetadataLanguage)
	for _, t := range titles {
		if s.ctx.Err() != nil || !s.enabled() {
			return
		}
		if !due(t, now, lang) {
			continue
		}
		err := s.update(t, lang)
		switch {
		case errors.Is(err, errUnauthorized), errors.Is(err, ErrDisabled):
			s.setErr(err)
			s.log.Warn("metadata lookups stopped", "error", err)
			return
		case err != nil && s.ctx.Err() == nil:
			s.log.Warn("metadata lookup failed", "title", t.ID, "name", t.LocalTitle, "error", err)
		case err == nil:
			s.setErr(nil)
		}
	}
}

// expire drops metadata that is too old to keep, keeping the match so it is
// fetched again when a key is set.
func (s *Service) expire(t store.Title) {
	unlock := s.lock(t.ID)
	defer unlock()
	if err := s.store.ClearMetadata(t.ID, t.Match, true, timeNow().Unix()); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.log.Error("metadata: expire", "title", t.ID, "error", err)
	}
	s.tidy(t.ID)
}

// update looks one title up and stores what was found. A matched title has
// its metadata fetched again; any other is searched for.
func (s *Service) update(t store.Title, lang string) error {
	ctx, cancel := context.WithTimeout(s.ctx, applyTimeout)
	defer cancel()
	now := timeNow().Unix()
	if matched(t) {
		err := s.apply(ctx, t, *t.ProviderID, t.Match, lang, t.UpdatedAt)
		if errors.Is(err, ErrNotFound) && t.Match == store.MatchAuto {
			// The entry is gone from TMDB: look the title up afresh.
			if err := s.store.ClearMetadata(t.ID, store.MatchPending, false, now); err != nil {
				return err
			}
			s.tidy(t.ID)
			s.Wake()
			return nil
		}
		return err
	}

	best, query, ok, err := s.search(ctx, t, lang)
	switch {
	case errors.Is(err, errUnauthorized), errors.Is(err, ErrDisabled), ctx.Err() != nil:
		return err
	case err != nil:
		return s.noMatch(t, store.MatchFailed, err)
	case !ok:
		return s.noMatch(t, store.MatchNone, nil)
	}
	err = s.apply(ctx, t, best.ID, store.MatchAuto, lang, t.UpdatedAt)
	if err != nil && !errors.Is(err, errUnauthorized) && ctx.Err() == nil {
		return s.noMatch(t, store.MatchFailed, err)
	}
	if err == nil {
		s.log.Info("title matched", "title", t.ID, "name", t.LocalTitle, "query", query, "tmdb", best.ID)
	}
	return err
}

// search looks for the best entry for a title. When its name finds nothing,
// the name without its last " - " segment is tried, since files often carry
// a description there ("Name - Family Comedy"). It returns the name that
// matched.
func (s *Service) search(ctx context.Context, t store.Title, lang string) (Candidate, string, bool, error) {
	queries := []string{t.LocalTitle}
	if i := strings.LastIndex(t.LocalTitle, " - "); i > 0 {
		if short := strings.TrimSpace(t.LocalTitle[:i]); short != "" {
			queries = append(queries, short)
		}
	}
	for _, q := range queries {
		cands, err := s.provider.Search(ctx, t.Kind, q, t.LocalYear, lang)
		if err != nil {
			return Candidate{}, q, false, err
		}
		if best, ok := best(q, t.LocalYear, cands); ok {
			return best, q, true, nil
		}
		if t.LocalYear != nil {
			// The year may be off, or not the one TMDB files the title
			// under; the score still weighs it.
			cands, err = s.provider.Search(ctx, t.Kind, q, nil, lang)
			if err != nil {
				return Candidate{}, q, false, err
			}
			if best, ok := best(q, t.LocalYear, cands); ok {
				return best, q, true, nil
			}
		}
	}
	return Candidate{}, "", false, nil
}

// noMatch records a lookup that found nothing or failed, unless the title
// changed meanwhile.
func (s *Service) noMatch(t store.Title, state string, cause error) error {
	err := s.store.SetMatchState(t.ID, state, t.UpdatedAt, timeNow().Unix())
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return cause
}

// apply fetches a provider entry with its seasons and images and stores it
// as the title's metadata. With ifUpdatedAt set, nothing is stored when the
// title changed since it was read: the worker passes it, so that a manual
// match or a rename made meanwhile wins.
func (s *Service) apply(ctx context.Context, t store.Title, providerID int64, state, lang string, ifUpdatedAt int64) error {
	unlock := s.lock(t.ID)
	defer unlock()
	defer s.tidy(t.ID)

	d, err := s.provider.Details(ctx, t.Kind, providerID, lang)
	if err != nil {
		return err
	}
	m := d.Metadata
	if t.Kind == store.Show {
		have, err := s.store.ItemSeasons(t.ID)
		if err != nil {
			return err
		}
		for _, n := range d.Seasons {
			if n == 0 && !have[0] {
				continue // specials, unless there are files of them
			}
			eps, err := s.provider.Season(ctx, providerID, n, lang)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			for _, e := range eps {
				// Stills only for seasons with files: a long show has
				// thousands of episodes.
				if !have[n] {
					e.Still = ""
				}
				m.Episodes = append(m.Episodes, e)
			}
		}
	}
	if err := s.download(ctx, t.ID, &m); err != nil {
		return err
	}
	err = s.store.SetMetadata(t.ID, m, state, ifUpdatedAt, timeNow().Unix())
	if errors.Is(err, store.ErrNotFound) {
		return nil // deleted or changed meanwhile
	}
	return err
}

// download fetches the images of m that are not on disk yet. An image that
// cannot be fetched is dropped from m.
func (s *Service) download(ctx context.Context, titleID int64, m *store.Metadata) error {
	type job struct {
		role, size string
		path       *string
	}
	jobs := []job{{Poster, posterSize, &m.Poster}, {Backdrop, backdropSize, &m.Backdrop}}
	for i := range m.Cast {
		jobs = append(jobs, job{Profile, profileSize, &m.Cast[i].Photo})
	}
	for i := range m.Episodes {
		jobs = append(jobs, job{Still, stillSize, &m.Episodes[i].Still})
	}
	dir := s.titleDir(titleID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	queue := make(chan job)
	var wg sync.WaitGroup
	for range maxConcurrent {
		wg.Go(func() {
			for j := range queue {
				if err := s.fetchImage(ctx, dir, j.role, j.size, *j.path); err != nil {
					if ctx.Err() == nil {
						s.log.Debug("image not downloaded", "path", *j.path, "error", err)
					}
					*j.path = ""
				}
			}
		})
	}
	for _, j := range jobs {
		if *j.path != "" {
			queue <- j
		}
	}
	close(queue)
	wg.Wait()
	return ctx.Err()
}

func (s *Service) fetchImage(ctx context.Context, dir, role, size, path string) error {
	file := filepath.Join(dir, imageName(role, path))
	if _, err := os.Stat(file); err == nil {
		return nil
	}
	data, err := s.provider.Image(ctx, size, path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), file)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// tidy removes the image files a title no longer uses, or its whole
// directory when the title is gone.
func (s *Service) tidy(titleID int64) {
	dir := s.titleDir(titleID)
	t, err := s.store.Title(titleID)
	if errors.Is(err, store.ErrNotFound) {
		os.RemoveAll(dir)
		return
	}
	if err != nil {
		return
	}
	keep := map[string]bool{imageName(Poster, t.Poster): true, imageName(Backdrop, t.Backdrop): true}
	credits, err := s.store.Credits(titleID)
	if err != nil {
		return
	}
	for _, c := range credits {
		keep[imageName(Profile, c.Photo)] = true
	}
	eps, err := s.store.Episodes(titleID)
	if err != nil {
		return
	}
	for _, e := range eps {
		keep[imageName(Still, e.Still)] = true
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !keep[e.Name()] {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	os.Remove(dir) // fails unless empty
}

// Forget removes the images of deleted titles.
func (s *Service) Forget(titleIDs ...int64) {
	for _, id := range titleIDs {
		os.RemoveAll(s.titleDir(id))
	}
}

// ForgetOthers removes the images of every title not in keep: those of
// titles deleted by a run that stopped before it could remove them.
func (s *Service) ForgetOthers(keep map[int64]bool) {
	entries, _ := os.ReadDir(s.dir)
	for _, e := range entries {
		id, err := strconv.ParseInt(e.Name(), 10, 64)
		if err != nil || !e.IsDir() || keep[id] {
			continue
		}
		os.RemoveAll(filepath.Join(s.dir, e.Name()))
	}
}

func (s *Service) titleDir(id int64) string {
	return filepath.Join(s.dir, strconv.FormatInt(id, 10))
}

// imageName is the file an image is kept in: its role and the provider's
// file name, so a changed image gets a new name.
func imageName(role, path string) string {
	return role + "-" + strings.TrimPrefix(path, "/")
}

// ImageFile returns the file holding one of a title's images. path is the
// provider path stored with the title, episode or cast member.
func (s *Service) ImageFile(titleID int64, role, path string) (string, error) {
	if !validImagePath(path) {
		return "", ErrNotFound
	}
	return filepath.Join(s.titleDir(titleID), imageName(role, path)), nil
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

// Search lists provider entries that may be a title, for a manual fix. An
// empty query searches for the title's local name.
func (s *Service) Search(ctx context.Context, titleID int64, query string, year *int) ([]Candidate, error) {
	if !s.enabled() {
		return nil, ErrDisabled
	}
	t, err := s.title(titleID)
	if err != nil {
		return nil, err
	}
	query = cmp.Or(strings.TrimSpace(query), t.LocalTitle)
	cands, err := s.provider.Search(ctx, t.Kind, query, year, settings.Get(s.settings, settings.MetadataLanguage))
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if len(s.candidates)+len(cands) > maxCandidates {
		clear(s.candidates)
	}
	for _, c := range cands {
		s.candidates[candidateKey{t.Kind, c.ID}] = c.Poster
	}
	s.mu.Unlock()
	return cands, nil
}

// CandidatePoster fetches the poster of an entry listed by Search, small,
// so the browser does not have to contact the provider.
func (s *Service) CandidatePoster(ctx context.Context, titleID, providerID int64) ([]byte, error) {
	if !s.enabled() {
		return nil, ErrDisabled
	}
	t, err := s.title(titleID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	path := s.candidates[candidateKey{t.Kind, providerID}]
	s.mu.Unlock()
	if path == "" {
		return nil, ErrNotFound
	}
	return s.provider.Image(ctx, thumbnailSize, path)
}

// Match sets a title to a provider entry chosen by the user. Automatic
// matching never changes it afterwards.
func (s *Service) Match(titleID, providerID int64) error {
	if !s.enabled() {
		return ErrDisabled
	}
	t, err := s.title(titleID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.ctx, applyTimeout)
	defer cancel()
	if err := s.apply(ctx, t, providerID, store.MatchManual, settings.Get(s.settings, settings.MetadataLanguage), 0); err != nil {
		return err
	}
	if _, err := s.title(titleID); err != nil {
		return err
	}
	s.setErr(nil)
	s.log.Info("title matched by hand", "title", titleID, "tmdb", providerID)
	return nil
}

// Unmatch drops a title's match and metadata. It keeps its local name and
// is not matched automatically again until it is refreshed.
func (s *Service) Unmatch(titleID int64) error {
	unlock := s.lock(titleID)
	defer unlock()
	err := s.store.ClearMetadata(titleID, store.MatchOff, false, timeNow().Unix())
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.tidy(titleID)
	return nil
}

// Refresh asks for a title to be fetched again in the background, or looked
// up again when it has no match.
func (s *Service) Refresh(titleID int64) error {
	if !s.enabled() {
		return ErrDisabled
	}
	err := s.store.RequestRefresh(titleID, timeNow().Unix())
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.Wake()
	return nil
}

// timeNow is the clock; tests move it.
var timeNow = time.Now
