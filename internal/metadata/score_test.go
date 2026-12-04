package metadata

import "testing"

func year(n int) *int { return &n }

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"Big Buck Bunny":            "big buck bunny",
		"  The   Daily Dweebs ":     "daily dweebs",
		"Spring & Autumn":           "spring and autumn",
		"Agent 327's Barbershop":    "agent 327s barbershop",
		"Sintel: Behind-the-Scenes": "sintel behind the scenes",
		"Rêve d'éléphants":          "rêve déléphants",
		"The":                       "the",
		"!!!":                       "",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScoring(t *testing.T) {
	cases := []struct {
		name   string
		parsed string
		year   *int
		cand   Candidate
		match  bool
	}{
		{"exact", "Sintel", nil, Candidate{Title: "Sintel", Year: year(2010)}, true},
		{"exact with year", "Sintel", year(2010), Candidate{Title: "Sintel", Year: year(2010)}, true},
		{"year off by one", "Sintel", year(2011), Candidate{Title: "Sintel", Year: year(2010)}, true},
		{"wrong year", "Sintel", year(2016), Candidate{Title: "Sintel", Year: year(2010)}, false},
		{"case and punctuation", "big buck bunny", nil, Candidate{Title: "Big Buck Bunny!", Year: year(2008)}, true},
		{"leading article", "Daily Dweebs", nil, Candidate{Title: "The Daily Dweebs"}, true},
		{"small typo", "Tears of Stel", year(2012), Candidate{Title: "Tears of Steel", Year: year(2012)}, true},
		{"original title", "Elephants Dream", nil, Candidate{Title: "Rêve d'éléphants", OriginalTitle: "Elephants Dream"}, true},
		{"different film", "Tears of Steel", nil, Candidate{Title: "Tears of the Moon"}, false},
		{"longer title", "Sintel", nil, Candidate{Title: "Sintel: Behind the Dragon"}, false},
		{"shorter title", "Pioneer One Special", nil, Candidate{Title: "Pioneer One"}, false},
		{"unrelated", "Cosmos Laundromat", nil, Candidate{Title: "Big Buck Bunny"}, false},
		{"empty name", "", nil, Candidate{Title: "Sintel"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := matchScore(c.parsed, c.year, c.cand)
			if (s >= minScore) != c.match {
				t.Errorf("Score = %.3f, want match=%v", s, c.match)
			}
			if _, ok := best(c.parsed, c.year, []Candidate{c.cand}); ok != c.match {
				t.Errorf("Best matched = %v, want %v", ok, c.match)
			}
		})
	}
}

func TestBest(t *testing.T) {
	cands := []Candidate{
		{ID: 1, Title: "Sintel: Behind the Dragon", Year: year(2011)},
		{ID: 2, Title: "Sintel", Year: year(2010)},
		{ID: 3, Title: "Sintel", Year: year(2020)},
	}
	cases := []struct {
		name string
		year *int
		want int64
	}{
		// Without a year the two exact titles tie; TMDB's order decides.
		{"no year", nil, 2},
		{"year picks the remake", year(2020), 3},
		{"year picks the original", year(2010), 2},
	}
	for _, c := range cases {
		got, ok := best("Sintel", c.year, cands)
		if !ok || got.ID != c.want {
			t.Errorf("%s: Best = %d (%v), want %d", c.name, got.ID, ok, c.want)
		}
	}
	if _, ok := best("Sintel", year(1999), cands); ok {
		t.Error("matched although every candidate has the wrong year")
	}
	if _, ok := best("Sintel", nil, nil); ok {
		t.Error("matched nothing")
	}
}
