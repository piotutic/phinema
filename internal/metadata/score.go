package metadata

import (
	"strings"
	"unicode"
)

// Normalize reduces a title to what matters when comparing two titles:
// lower case letters and digits separated by single spaces, with "&" read as
// "and" and a leading "the" dropped. The library groups files into titles by
// this key.
func Normalize(title string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r == '&':
			b.WriteString(" and ")
			space = false
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		case r == '\'' || r == '’':
			// "Ocean's" and "Oceans" are the same word.
		default:
			space = true
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if rest, ok := strings.CutPrefix(out, "the "); ok {
		out = rest
	}
	return out
}

// The scoring rule. A candidate's score is how similar its title (or
// original title) is to the name parsed from the files, from 0 to 1, adjusted
// by the year when both are known. Only a candidate scoring at least
// minScore is matched: an unmatched title keeps its parsed name, which is
// better than showing the wrong film.
const (
	minScore = 0.85
	// sameYear rewards an exact year. One year off is neither rewarded nor
	// punished: festival and general releases often straddle New Year.
	sameYear  = 0.1
	wrongYear = -0.4
)

// matchScore rates how well a candidate fits a title parsed from file names.
func matchScore(name string, year *int, c Candidate) float64 {
	q := Normalize(name)
	s := max(similarity(q, Normalize(c.Title)), similarity(q, Normalize(c.OriginalTitle)))
	if year != nil && c.Year != nil {
		switch d := *year - *c.Year; {
		case d == 0:
			s += sameYear
		case d > 1 || d < -1:
			s += wrongYear
		}
	}
	return s
}

// best picks the candidate to match automatically, if any scores high
// enough. On a tie the provider's order (its relevance ranking) wins.
func best(name string, year *int, cs []Candidate) (Candidate, bool) {
	var (
		best  Candidate
		score = minScore
		found bool
	)
	for _, c := range cs {
		if s := matchScore(name, year, c); s > score || (!found && s >= score) {
			best, score, found = c, s, true
		}
	}
	return best, found
}

// similarity is 1 minus the edit distance between a and b relative to the
// longer one: 1 for equal strings, 0 for nothing in common.
func similarity(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	ra, rb := []rune(a), []rune(b)
	return 1 - float64(levenshtein(ra, rb))/float64(max(len(ra), len(rb)))
}

func levenshtein(a, b []rune) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
