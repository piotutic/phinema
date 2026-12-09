package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

const hash = "0123456789abcdef0123456789abcdef01234567"

// tracker answers scrapes as an HTTP tracker does, for whatever is asked.
func tracker(t *testing.T, seeders, leechers, completed int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/scrape" {
			http.NotFound(w, r)
			return
		}
		bencode.NewEncoder(w).Encode(map[string]any{"files": map[string]any{
			r.URL.Query().Get("info_hash"): map[string]int{"complete": seeders, "incomplete": leechers, "downloaded": completed},
		}})
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/announce"
}

func TestScrapeTakesTheAnswerWithMostSeeders(t *testing.T) {
	s, l, ok := scrape(context.Background(), []string{tracker(t, 3, 9, 50), tracker(t, 41, 7, 900)}, hash)
	if !ok || s != 41 || l != 7 {
		t.Fatalf("scrape = %d, %d, %v; want 41, 7, true", s, l, ok)
	}
}

func TestScrapeKnowsADeadTorrent(t *testing.T) {
	// Nobody has it now, but the tracker has seen it downloaded.
	s, _, ok := scrape(context.Background(), []string{tracker(t, 0, 0, 12)}, hash)
	if !ok || s != 0 {
		t.Fatalf("scrape = %d, %v; want 0, true", s, ok)
	}
}

func TestScrapeWithoutAnAnswer(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for name, trackers := range map[string][]string{
		"no trackers":                        nil,
		"a tracker that fails":               {failing.URL + "/announce"},
		"a tracker that is gone":             {closed.URL + "/announce"},
		"a tracker that knows nothing of it": {tracker(t, 0, 0, 0)},
	} {
		if _, _, ok := scrape(context.Background(), trackers, hash); ok {
			t.Errorf("%s: ok = true, want false", name)
		}
	}
	if _, _, ok := scrape(context.Background(), []string{tracker(t, 5, 1, 9)}, "xyz"); ok {
		t.Error("a bad info hash: ok = true, want false")
	}
}

func TestScrapeDoesNotWaitForASilentTracker(t *testing.T) {
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(silent.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	s, l, ok := scrape(ctx, []string{silent.URL + "/announce", tracker(t, 5, 1, 9)}, hash)
	if !ok || s != 5 || l != 1 {
		t.Fatalf("scrape = %d, %d, %v; want 5, 1, true", s, l, ok)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("scrape took %v, want it bounded by the context", took)
	}
}

func TestTrackersOf(t *testing.T) {
	file, err := bencode.Marshal(metainfo.MetaInfo{AnnounceList: [][]string{{"http://b.test/announce"}, {"udp://c.test:6969/announce"}}})
	if err != nil {
		t.Fatal(err)
	}
	magnet := "magnet:?xt=urn:btih:" + hash + "&tr=http%3A%2F%2Fa.test%2Fannounce&tr=http%3A%2F%2Fb.test%2Fannounce&tr=wss%3A%2F%2Fd.test"
	got := trackersOf(magnet, file)
	want := []string{"http://a.test/announce", "http://b.test/announce", "udp://c.test:6969/announce"}
	if !slices.Equal(got, want) {
		t.Fatalf("trackersOf = %v, want %v", got, want)
	}
	if got := trackersOf("", nil); len(got) != 0 {
		t.Fatalf("nothing to read = %v, want none", got)
	}
	var many []string
	for i := range 30 {
		many = append(many, fmt.Sprintf("&tr=http%%3A%%2F%%2Ft%d.test%%2Fannounce", i))
	}
	if got := trackersOf("magnet:?xt=urn:btih:"+hash+strings.Join(many, ""), nil); len(got) != maxTrackers {
		t.Fatalf("%d trackers, want %d", len(got), maxTrackers)
	}
}

func TestSwarmAsksNobodyWhenOffline(t *testing.T) {
	var asked atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Store(true) }))
	t.Cleanup(srv.Close)
	e, err := New(Config{DataDir: t.TempDir(), Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	magnet := "magnet:?xt=urn:btih:" + hash + "&tr=" + url.QueryEscape(srv.URL+"/announce")
	if _, _, ok := e.Swarm(context.Background(), hash, magnet, nil); ok || asked.Load() {
		t.Fatalf("offline: ok = %v, asked = %v; want false, false", ok, asked.Load())
	}
}
