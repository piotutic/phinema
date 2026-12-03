package metadata

import (
	"reflect"
	"testing"
)

func TestGenres(t *testing.T) {
	cases := []struct {
		in, want []string
	}{
		{nil, []string{}},
		{[]string{"Drama"}, []string{"Drama"}},
		{[]string{"Action & Adventure", "Drama"}, []string{"Action", "Adventure", "Drama"}},
		{[]string{"Sci-Fi & Fantasy", "Science Fiction"}, []string{"Science Fiction", "Fantasy"}},
		{[]string{"Action", "Action & Adventure", "Adventure"}, []string{"Action", "Adventure"}},
		{[]string{"War & Politics", "War"}, []string{"War"}},
		{[]string{"Kids", "Animation"}, []string{"Kids", "Animation"}},
	}
	for _, c := range cases {
		if got := Genres(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Genres(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
