package metadata

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/piotutic/phinema/internal/store"
	"github.com/piotutic/phinema/internal/testutil"
)

func client(f *testutil.FakeTMDB, key string) *TMDB {
	return NewTMDB(TMDBOptions{
		Key: func() string { return key }, Version: "test",
		APIBase: f.APIBase, ImageBase: f.ImageBase, Retry: time.Millisecond,
	})
}

func TestImagePathValidation(t *testing.T) {
	cases := map[string]bool{
		"/1E5baAaEse26fej7uHcjOgEE2t2.jpg":     true,
		"/abc.png":                             true,
		"":                                     false,
		"abc.jpg":                              false,
		"/abc.svg":                             false,
		"/abc.jpg?x=1":                         false,
		"/../etc/passwd.jpg":                   false,
		"/a/b.jpg":                             false,
		"//evil.example.com/x.jpg":             false,
		"http://evil.example.com/x.jpg":        false,
		"/" + strings.Repeat("a", 65) + ".jpg": false,
	}
	for path, want := range cases {
		if got := validImagePath(path); got != want {
			t.Errorf("validImagePath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestNoKeyNoRequests(t *testing.T) {
	f := testutil.NewFakeTMDB(t)
	c := client(f, "")
	ctx := context.Background()
	if _, err := c.Search(ctx, store.Movie, "Sintel", nil, "en-US"); !errors.Is(err, ErrDisabled) {
		t.Errorf("Search: %v", err)
	}
	if _, err := c.Details(ctx, store.Movie, testutil.TMDBSintel, "en-US"); !errors.Is(err, ErrDisabled) {
		t.Errorf("Details: %v", err)
	}
	if _, err := c.Season(ctx, testutil.TMDBPioneerOne, 1, "en-US"); !errors.Is(err, ErrDisabled) {
		t.Errorf("Season: %v", err)
	}
	if _, err := c.Image(ctx, PosterSize, "/sintelposter.jpg"); !errors.Is(err, ErrDisabled) {
		t.Errorf("Image: %v", err)
	}
	if n := len(f.Requests()); n != 0 {
		t.Fatalf("%d requests without a key: %v", n, f.Requests())
	}
}

func TestCredentials(t *testing.T) {
	f := testutil.NewFakeTMDB(t)
	ctx := context.Background()
	for _, key := range []string{testutil.TMDBKey, testutil.TMDBToken} {
		if _, err := client(f, key).Search(ctx, store.Movie, "Sintel", nil, "en-US"); err != nil {
			t.Errorf("key %.8s…: %v", key, err)
		}
	}
	// The token goes in a header, never in the URL.
	for _, r := range f.Requests() {
		if strings.Contains(r, "eyJ") {
			t.Errorf("token in URL: %s", r)
		}
	}
	_, err := client(f, "wrong").Search(ctx, store.Movie, "Sintel", nil, "en-US")
	if !errors.Is(err, ErrUnauthorized) || !IsProviderError(err) {
		t.Errorf("wrong key: %v", err)
	}
}

func TestSearchAndDetails(t *testing.T) {
	f := testutil.NewFakeTMDB(t)
	c := client(f, testutil.TMDBKey)
	ctx := context.Background()

	cands, err := c.Search(ctx, store.Movie, "Sintel", nil, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, cd := range cands {
		ids = append(ids, cd.ID)
	}
	if len(cands) != 2 || cands[1].ID != testutil.TMDBSintel || *cands[1].Year != 2010 || cands[1].Poster != "/sintelposter.jpg" {
		t.Fatalf("candidates = %v %+v", ids, cands)
	}
	if !strings.Contains(f.Requests()[0], "include_adult=false") {
		t.Errorf("search did not exclude adult results: %s", f.Requests()[0])
	}
	if _, err := c.Search(ctx, store.Movie, "Sintel", year(2010), "en-US"); err != nil {
		t.Fatal(err)
	}
	if last := f.Requests()[len(f.Requests())-1]; !strings.Contains(last, "primary_release_year=2010") {
		t.Errorf("year not sent: %s", last)
	}

	d, err := c.Details(ctx, store.Movie, testutil.TMDBBigBuckBunny, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Big Buck Bunny" || *d.Year != 2008 || *d.Runtime != 10 || *d.Rating != 7.25 ||
		strings.Join(d.Genres, ",") != "Animation,Comedy" || len(d.Cast) != 2 || d.Cast[0].Photo != "/castbunny.jpg" ||
		d.Cast[1].Photo != "" || d.Poster != "/bbbposter.jpg" {
		t.Errorf("details = %+v", d)
	}

	// Image paths that are not TMDB paths are dropped, not fetched.
	d, err = c.Details(ctx, store.Movie, testutil.TMDBTearsOfSteel, "en-US")
	if err != nil || d.Poster != "" || d.Backdrop != "" {
		t.Errorf("bad image paths kept: %+v, %v", d, err)
	}
	if _, err := c.Image(ctx, PosterSize, "http://images.example.com/steel.jpg"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Image with a URL: %v", err)
	}
	if _, err := c.Image(ctx, "w9999", "/sintelposter.jpg"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Image with an unknown size: %v", err)
	}
	for _, r := range f.Requests() {
		if strings.Contains(r, "steel") || strings.Contains(r, "passwd") || strings.Contains(r, "w9999") {
			t.Errorf("fetched %s", r)
		}
	}

	show, err := c.Details(ctx, store.Show, testutil.TMDBPioneerOne, "en-US")
	if err != nil || show.Title != "Pioneer One" || *show.Runtime != 35 || len(show.Seasons) != 2 ||
		len(show.Cast) != 1 || show.Cast[0].Role != "Agent" {
		t.Fatalf("show = %+v, %v", show, err)
	}
	eps, err := c.Season(ctx, testutil.TMDBPioneerOne, 1, "en-US")
	if err != nil || len(eps) != 3 || eps[1].Name != "Quarantine" || eps[1].AirDate != "2010-06-23" || eps[1].Still == "" {
		t.Fatalf("season = %+v, %v", eps, err)
	}
	if _, err := c.Details(ctx, store.Movie, 424242, "en-US"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing entry: %v", err)
	}
}

func TestImages(t *testing.T) {
	f := testutil.NewFakeTMDB(t)
	c := client(f, testutil.TMDBKey)
	ctx := context.Background()
	data, err := c.Image(ctx, PosterSize, "/sintelposter.jpg")
	if err != nil || http.DetectContentType(data) != "image/jpeg" {
		t.Fatalf("image: %d bytes, %v", len(data), err)
	}
	if _, err := c.Image(ctx, PosterSize, "/broken.jpg"); err == nil {
		t.Error("an HTML page was accepted as an image")
	}
	// No key goes to the image host.
	for _, r := range f.Requests() {
		if strings.HasPrefix(r, "/t/p/") && strings.Contains(r, "api_key") {
			t.Errorf("key sent to the image host: %s", r)
		}
	}
}

func TestBackoff(t *testing.T) {
	var calls atomic.Int32
	var down atomic.Bool
	var agents []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agents = append(agents, r.UserAgent())
		n := calls.Add(1)
		switch {
		case down.Load():
			w.WriteHeader(http.StatusServiceUnavailable)
		case n == 1:
			w.WriteHeader(http.StatusTooManyRequests)
		case n == 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"results":[]}`))
		}
	}))
	defer srv.Close()
	c := NewTMDB(TMDBOptions{Key: func() string { return "k" }, Version: "1.2.3", APIBase: srv.URL, Retry: time.Millisecond})
	if _, err := c.Search(context.Background(), store.Movie, "x", nil, "en-US"); err != nil {
		t.Fatalf("after retries: %v", err)
	}
	if calls.Load() != 3 || agents[0] != "Phinema/1.2.3" {
		t.Errorf("calls %d, agents %v", calls.Load(), agents)
	}

	// Giving up after the retries, without the key in the message.
	calls.Store(0)
	down.Store(true)
	_, err := c.Search(context.Background(), store.Movie, "x", nil, "en-US")
	if err == nil || !IsProviderError(err) || strings.Contains(err.Error(), "api_key") {
		t.Errorf("persistent failure: %v", err)
	}
	if got := calls.Load(); got != maxRetries+1 {
		t.Errorf("%d attempts, want %d", got, maxRetries+1)
	}
}
