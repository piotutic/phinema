package metadata

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
)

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
