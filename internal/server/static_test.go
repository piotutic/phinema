package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestStaticCache(t *testing.T) {
	h := staticFiles(fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>Phinema</title>")},
		"favicon.svg":          {Data: []byte("<svg></svg>")},
		"assets/index-Ab12.js": {Data: []byte("console.log(1)")},
	})
	tests := []struct {
		path   string
		status int
		cache  string
	}{
		{"/", http.StatusOK, "no-cache"},
		{"/favicon.svg", http.StatusOK, "no-cache"},
		{"/assets/index-Ab12.js", http.StatusOK, "public, max-age=31536000, immutable"},
		// The directory, which the file server lists, is not a hashed file.
		{"/assets/", http.StatusOK, "no-cache"},
		// A missing asset must not be remembered as missing for a year.
		{"/assets/index-Zz99.js", http.StatusNotFound, ""},
	}
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", tt.path, nil))
		if rec.Code != tt.status || rec.Header().Get("Cache-Control") != tt.cache {
			t.Errorf("%s: status %d, Cache-Control %q; want %d, %q",
				tt.path, rec.Code, rec.Header().Get("Cache-Control"), tt.status, tt.cache)
		}
	}
}
