// Package metadata matches library titles to entries of a metadata provider
// (TMDB) and keeps their descriptions, cast, episode lists and images. Images
// are downloaded once and served by Phinema, so the browser never contacts
// the provider.
package metadata

import (
	"context"
	"errors"

	"github.com/piotutic/phinema/internal/store"
)

var (
	// ErrDisabled is returned when no API key is set. Phinema then makes no
	// metadata requests at all.
	ErrDisabled = errors.New("metadata is off: set a TMDB API key in Settings")
	// ErrUnauthorized is returned when the provider refuses the API key.
	ErrUnauthorized = errors.New("TMDB refused the API key")
	// ErrNotFound is returned for a title, entry or image that does not exist.
	ErrNotFound = errors.New("not found")
)

// Candidate is a provider entry that may be the title being matched.
type Candidate struct {
	ID            int64
	Title         string
	OriginalTitle string
	Year          *int
	Overview      string
	// Poster is the provider's image path, or "".
	Poster string
}

// Details is everything the provider says about one entry, except the
// episodes of a show, which come one season at a time. Its image paths are
// the provider's, not yet downloaded.
type Details struct {
	store.Metadata
	// Seasons lists a show's season numbers.
	Seasons []int
}

// Provider is a metadata service.
type Provider interface {
	// Search looks up entries of a kind (store.Movie or store.Show) by name,
	// narrowed to a year when one is given. Adult entries are left out.
	Search(ctx context.Context, kind, query string, year *int, lang string) ([]Candidate, error)
	// Details fetches one entry with its cast.
	Details(ctx context.Context, kind string, id int64, lang string) (Details, error)
	// Season fetches the episodes of one season of a show.
	Season(ctx context.Context, showID int64, season int, lang string) ([]store.Episode, error)
	// Image downloads an image by its provider path at a provider size.
	Image(ctx context.Context, size, path string) ([]byte, error)
}
