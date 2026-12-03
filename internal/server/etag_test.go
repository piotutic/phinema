package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/piotutic/phinema/internal/testutil"
)

func TestNoneMatch(t *testing.T) {
	const tag = `"abc"`
	tests := []struct {
		header string
		want   bool
	}{
		{"", false},
		{`"abc"`, true},
		{`W/"abc"`, true},
		{`"x", "abc"`, true},
		{`"x",W/"abc" , "y"`, true},
		{`*`, true},
		{`"abcd"`, false},
		{`abc`, false},
		{`"x", "y"`, false},
	}
	for _, tt := range tests {
		req := httptest.NewRequest("GET", "/", nil)
		if tt.header != "" {
			req.Header.Set("If-None-Match", tt.header)
		}
		if got := noneMatch(req, tag); got != tt.want {
			t.Errorf("noneMatch(%q) = %v, want %v", tt.header, got, tt.want)
		}
	}
}

// TestLibraryETag: an unchanged library answers a matching If-None-Match
// with 304 and no body; a change gives a new validator.
func TestLibraryETag(t *testing.T) {
	a := newApp(t)
	identity := []string{"Accept-Encoding", "identity"}

	status, header, body := a.do("GET", "/api/library", "", nil, identity...)
	tag := header.Get("ETag")
	if status != http.StatusOK || !strings.HasPrefix(tag, `"`) || !strings.HasSuffix(tag, `"`) || len(tag) < 10 {
		t.Fatalf("library: status %d, ETag %q", status, tag)
	}
	if header.Get("Cache-Control") != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", header.Get("Cache-Control"))
	}
	if _, again, _ := a.do("GET", "/api/library", "", nil, identity...); again.Get("ETag") != tag {
		t.Errorf("ETag changed without a change: %q, then %q", tag, again.Get("ETag"))
	}

	for _, inm := range []string{tag, "W/" + tag, `"other", ` + tag} {
		status, header, body := a.do("GET", "/api/library", "", nil, append(identity, "If-None-Match", inm)...)
		if status != http.StatusNotModified || len(body) != 0 || header.Get("ETag") != tag {
			t.Errorf("If-None-Match %s: status %d, %d bytes, ETag %q", inm, status, len(body), header.Get("ETag"))
		}
	}
	// The compressed answer's weak validator matches too.
	status, header, _ = a.do("GET", "/api/library", "", nil, "Accept-Encoding", "gzip")
	weak := header.Get("ETag")
	if status != http.StatusOK || weak != "W/"+tag {
		t.Fatalf("compressed library: status %d, ETag %q", status, weak)
	}
	if status, header, _ := a.do("GET", "/api/library", "", nil, "Accept-Encoding", "gzip", "If-None-Match", weak); status != http.StatusNotModified || header.Get("ETag") != weak {
		t.Errorf("compressed If-None-Match: status %d, ETag %q", status, header.Get("ETag"))
	}

	seed := testutil.Seed(t, "etag", map[string][]byte{"Metropolis.1927.mp4": testutil.RandomBytes(3, 1<<20)})
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: status %d: %s", status, body)
	}
	status, header, changed := a.do("GET", "/api/library", "", nil, append(identity, "If-None-Match", tag)...)
	if status != http.StatusOK || header.Get("ETag") == tag || string(changed) == string(body) {
		t.Errorf("after a change: status %d, ETag %q (was %q)", status, header.Get("ETag"), tag)
	}
}
