package server

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/piotutic/phinema/internal/testutil"
)

func gunzip(t *testing.T, data []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("bad gzip: %v", err)
	}
	return out
}

func TestCompress(t *testing.T) {
	body := strings.Repeat(`{"title":"Night of the Living Dead"},`, 200)
	tests := []struct {
		name     string
		path     string
		accept   string
		rangeHdr string
		ctype    string
		status   int
		encoding string // set by the handler
		gzip     bool
		vary     bool
	}{
		{name: "json", path: "/api/library", accept: "gzip, deflate, br", ctype: "application/json", gzip: true, vary: true},
		{name: "javascript", path: "/assets/index.js", accept: "gzip", ctype: "text/javascript; charset=utf-8", gzip: true, vary: true},
		{name: "css", path: "/assets/index.css", accept: "gzip", ctype: "text/css; charset=utf-8", gzip: true, vary: true},
		{name: "html", path: "/", accept: "gzip", ctype: "text/html; charset=utf-8", gzip: true, vary: true},
		{name: "svg", path: "/icon.svg", accept: "gzip", ctype: "image/svg+xml", gzip: true, vary: true},
		{name: "vtt", path: "/api/items/1/subtitles/0", accept: "gzip", ctype: "text/vtt; charset=utf-8", gzip: true, vary: true},
		{name: "m3u8", path: "/api/sessions/s/index.m3u8", accept: "gzip", ctype: "application/vnd.apple.mpegurl", gzip: true, vary: true},
		{name: "any coding", path: "/api/library", accept: "*", ctype: "application/json", gzip: true, vary: true},
		{name: "q value", path: "/api/library", accept: "br;q=1.0, gzip;q=0.5", ctype: "application/json", gzip: true, vary: true},
		{name: "case", path: "/api/library", accept: "GZIP", ctype: "application/json", gzip: true, vary: true},

		{name: "no accept", path: "/api/library", ctype: "application/json", vary: true},
		{name: "other coding", path: "/api/library", accept: "br", ctype: "application/json", vary: true},
		{name: "gzip refused", path: "/api/library", accept: "gzip;q=0, *", ctype: "application/json", vary: true},
		{name: "gzip refused after other parameters", path: "/api/library", accept: "gzip;level=1;q=0, *", ctype: "application/json", vary: true},
		{name: "gzip refused by star", path: "/api/library", accept: "*;q=0", ctype: "application/json", vary: true},
		{name: "range request", path: "/api/items/1/subtitles/0", accept: "gzip", rangeHdr: "bytes=0-9", ctype: "text/vtt; charset=utf-8", vary: true},
		{name: "partial content", path: "/x", accept: "gzip", ctype: "application/json", status: http.StatusPartialContent, vary: true},
		{name: "error status", path: "/api/x", accept: "gzip", ctype: "application/json", status: http.StatusNotFound, vary: true},
		{name: "already encoded", path: "/x", accept: "gzip", ctype: "application/json", encoding: "br"},
		{name: "video", path: "/api/sessions/s/seg1.m4s", accept: "gzip", ctype: "video/mp4"},
		{name: "jpeg", path: "/api/items/1/thumb", accept: "gzip", ctype: "image/jpeg"},
		{name: "plain text", path: "/x", accept: "gzip", ctype: "text/plain; charset=utf-8"},
		{name: "no type", path: "/x", accept: "gzip"},
		{name: "stream", path: "/stream/abc/0", accept: "gzip", ctype: "text/html; charset=utf-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.ctype != "" {
					w.Header().Set("Content-Type", tt.ctype)
				}
				if tt.encoding != "" {
					w.Header().Set("Content-Encoding", tt.encoding)
				}
				w.Header().Set("Content-Length", fmt.Sprint(len(body)))
				w.Header().Set("Accept-Ranges", "bytes")
				w.WriteHeader(cmp.Or(tt.status, http.StatusOK))
				// Several writes, as a streaming handler would make.
				_, _ = io.WriteString(w, body[:10])
				_, _ = io.WriteString(w, body[10:])
			}))
			req := httptest.NewRequest("GET", tt.path, nil)
			if tt.accept != "" {
				req.Header.Set("Accept-Encoding", tt.accept)
			}
			if tt.rangeHdr != "" {
				req.Header.Set("Range", tt.rangeHdr)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			res := rec.Result()

			if got := res.Header.Get("Vary") == "Accept-Encoding"; got != tt.vary {
				t.Errorf("Vary = %q, want Accept-Encoding: %v", res.Header.Get("Vary"), tt.vary)
			}
			got := rec.Body.Bytes()
			if !tt.gzip {
				if enc := res.Header.Get("Content-Encoding"); enc != tt.encoding {
					t.Errorf("Content-Encoding = %q, want %q", enc, tt.encoding)
				}
				if res.Header.Get("Content-Length") != fmt.Sprint(len(body)) || res.Header.Get("Accept-Ranges") != "bytes" {
					t.Errorf("headers changed: %v", res.Header)
				}
				if string(got) != body {
					t.Errorf("body changed: %.40q", got)
				}
				return
			}
			if enc := res.Header.Get("Content-Encoding"); enc != "gzip" {
				t.Fatalf("Content-Encoding = %q, want gzip", enc)
			}
			if res.Header.Get("Content-Length") != "" || res.Header.Get("Accept-Ranges") != "" {
				t.Errorf("Content-Length or Accept-Ranges kept on a compressed body: %v", res.Header)
			}
			if string(gunzip(t, got)) != body {
				t.Error("body does not round-trip")
			}
		})
	}
}

// TestCompressETag: a compressed body is a different representation, so its
// strong validator turns weak, and a 304 carries the same one.
func TestCompressETag(t *testing.T) {
	h := compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"abc"`)
		if r.Header.Get("If-None-Match") != "" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}))
	for _, tt := range []struct {
		accept, ifNoneMatch string
		want                string
	}{
		{"gzip", "", `W/"abc"`},
		{"", "", `"abc"`},
		{"gzip", `W/"abc"`, `W/"abc"`},
		{"", `"abc"`, `"abc"`},
	} {
		req := httptest.NewRequest("GET", "/api/library", nil)
		if tt.accept != "" {
			req.Header.Set("Accept-Encoding", tt.accept)
		}
		if tt.ifNoneMatch != "" {
			req.Header.Set("If-None-Match", tt.ifNoneMatch)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Header().Get("ETag"); got != tt.want {
			t.Errorf("accept %q, If-None-Match %q: ETag = %q, want %q", tt.accept, tt.ifNoneMatch, got, tt.want)
		}
		if tt.ifNoneMatch != "" && (rec.Code != http.StatusNotModified || rec.Body.Len() != 0) {
			t.Errorf("If-None-Match %q: status %d, body %d bytes", tt.ifNoneMatch, rec.Code, rec.Body.Len())
		}
	}
}

// TestCompressFlushFirst: a flush before any write commits compressed
// headers, so the body that follows matches them.
func TestCompressFlushFirst(t *testing.T) {
	h := compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush: %v", err)
		}
		_, _ = io.WriteString(w, `{"a":1}`)
	}))
	req := httptest.NewRequest("GET", "/api/library", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	// Result holds the headers as they were when the status was sent.
	if enc := rec.Result().Header.Get("Content-Encoding"); enc != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", enc)
	}
	if string(gunzip(t, rec.Body.Bytes())) != `{"a":1}` {
		t.Error("body does not round-trip")
	}
}

// TestCompressFlush: a flush sends what was written so far, compressed.
func TestCompressFlush(t *testing.T) {
	h := compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"a":1}`)
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush: %v", err)
		}
		if rec := w.(interface{ Unwrap() http.ResponseWriter }).Unwrap().(*httptest.ResponseRecorder); !rec.Flushed || rec.Body.Len() == 0 {
			t.Error("nothing reached the client on flush")
		}
	}))
	req := httptest.NewRequest("GET", "/api/library", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if string(gunzip(t, rec.Body.Bytes())) != `{"a":1}` {
		t.Error("body does not round-trip")
	}
}

// TestCompressedServer: through the real server, JSON is compressed while
// a ranged stream and a full stream pass through byte for byte.
func TestCompressedServer(t *testing.T) {
	movie := testutil.RandomBytes(7, 3<<20+77)
	seed := testutil.Seed(t, "compress", map[string][]byte{"Nosferatu.1922.mp4": movie})
	a := newApp(t)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: status %d: %s", status, body)
	}
	if !seed.Connect(a.engine) {
		t.Fatal("torrent not loaded after add")
	}

	status, header, body := a.do("GET", "/api/library", "", nil, "Accept-Encoding", "gzip")
	if status != http.StatusOK || header.Get("Content-Encoding") != "gzip" || header.Get("Vary") != "Accept-Encoding" {
		t.Fatalf("library: status %d, headers %v", status, header)
	}
	if !bytes.Contains(gunzip(t, body), []byte("Nosferatu")) {
		t.Error("library body does not decompress to the library")
	}

	streamURL := a.library().Items[0]["streamUrl"].(string)
	const from, to = 1_000_000, 1_499_999
	status, header, body = a.do("GET", streamURL, "", nil,
		"Accept-Encoding", "gzip", "Range", fmt.Sprintf("bytes=%d-%d", from, to))
	if status != http.StatusPartialContent || header.Get("Content-Encoding") != "" {
		t.Fatalf("ranged stream: status %d, headers %v", status, header)
	}
	if want := fmt.Sprintf("bytes %d-%d/%d", from, to, len(movie)); header.Get("Content-Range") != want {
		t.Errorf("Content-Range = %q, want %q", header.Get("Content-Range"), want)
	}
	if !bytes.Equal(body, movie[from:to+1]) {
		t.Error("ranged stream bytes differ")
	}

	status, header, body = a.do("GET", streamURL, "", nil, "Accept-Encoding", "gzip")
	if status != http.StatusOK || header.Get("Content-Encoding") != "" || header.Get("Content-Length") != fmt.Sprint(len(movie)) {
		t.Fatalf("full stream: status %d, headers %v", status, header)
	}
	if !bytes.Equal(body, movie) {
		t.Error("full stream bytes differ")
	}
}

// TestCompressHead: a HEAD answer keeps the handler's headers as they are.
func TestCompressHead(t *testing.T) {
	h := compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest("HEAD", "/api/library", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	res := rec.Result()
	if res.Header.Get("Content-Encoding") != "" || res.Header.Get("Content-Length") != "100" || rec.Body.Len() != 0 {
		t.Errorf("HEAD: headers %v, %d body bytes", res.Header, rec.Body.Len())
	}
}

// readerFromRecorder notes whether the zero-copy path was taken.
type readerFromRecorder struct {
	*httptest.ResponseRecorder
	readFrom bool
}

func (r *readerFromRecorder) ReadFrom(src io.Reader) (int64, error) {
	r.readFrom = true
	return io.Copy(r.ResponseRecorder, src)
}

// TestCompressReadFrom: an uncompressed body keeps the inner writer's
// ReadFrom (sendfile for files); a compressed one goes through gzip.
func TestCompressReadFrom(t *testing.T) {
	body := strings.Repeat("segment ", 1000)
	for _, tt := range []struct {
		ctype    string
		gzip     bool
		readFrom bool
	}{
		{"video/mp4", false, true},
		{"image/jpeg", false, true},
		{"application/json", true, false},
	} {
		h := compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", tt.ctype)
			if _, ok := w.(io.ReaderFrom); !ok {
				t.Fatal("wrapper hides io.ReaderFrom")
			}
			// ServeContent copies this way, which reaches ReadFrom.
			_, _ = io.CopyN(w, strings.NewReader(body), int64(len(body)))
		}))
		req := httptest.NewRequest("GET", "/x", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := &readerFromRecorder{ResponseRecorder: httptest.NewRecorder()}
		h.ServeHTTP(rec, req)
		got := rec.Body.Bytes()
		if tt.gzip {
			if rec.Result().Header.Get("Content-Encoding") != "gzip" {
				t.Errorf("%s: not compressed", tt.ctype)
			}
			got = gunzip(t, got)
		}
		if string(got) != body {
			t.Errorf("%s: body changed", tt.ctype)
		}
		if rec.readFrom != tt.readFrom {
			t.Errorf("%s: inner ReadFrom used = %v, want %v", tt.ctype, rec.readFrom, tt.readFrom)
		}
	}
}
