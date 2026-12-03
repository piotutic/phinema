package server

import (
	"io/fs"
	"net/http"
	"strings"
)

// staticFiles serves the built web UI. Vite names everything under assets/
// by its content hash, so those files never change and are cached for good;
// index.html and the rest keep their names across releases and are checked
// on every load. On an error the file server drops Cache-Control again.
func staticFiles(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") && !strings.HasSuffix(r.URL.Path, "/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}
