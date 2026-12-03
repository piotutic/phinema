package metadata

import "slices"

// tvGenres maps TMDB's compound TV genres to its film genres, so that films
// and shows share one vocabulary. It goes by the English names: genres
// fetched in another metadata language pass through unchanged.
var tvGenres = map[string][]string{
	"Action & Adventure": {"Action", "Adventure"},
	"Sci-Fi & Fantasy":   {"Science Fiction", "Fantasy"},
	"War & Politics":     {"War"},
}

// Genres puts a title's genres in the film vocabulary: a compound TV genre
// becomes the film genres it stands for, and each genre appears once, in
// the order first seen. It never returns nil.
func Genres(in []string) []string {
	out := []string{}
	for _, g := range in {
		names, ok := tvGenres[g]
		if !ok {
			names = []string{g}
		}
		for _, n := range names {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}
