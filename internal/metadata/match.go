package metadata

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
)

type candidateKey struct {
	kind string
	id   int64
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
