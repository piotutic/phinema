package server

import (
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// compressible are the text types worth compressing. Video, images and
// anything unknown are sent as they are.
var compressible = map[string]bool{
	"application/json":              true,
	"text/javascript":               true,
	"application/javascript":        true,
	"text/css":                      true,
	"text/html":                     true,
	"image/svg+xml":                 true,
	"text/vtt":                      true,
	"application/vnd.apple.mpegurl": true,
}

var gzipWriters = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(nil, gzip.DefaultCompression)
	return zw
}}

// compress gzips text responses for clients that accept it. Only complete
// 200 responses are compressed: a range request, a partial or error answer,
// and everything under /stream/ pass through untouched, and nothing is
// buffered beyond what gzip itself holds until the next flush.
func compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/stream/") {
			next.ServeHTTP(w, r)
			return
		}
		// A HEAD answer has no body to compress; its headers stay as the
		// handler set them.
		cw := &gzipResponse{ResponseWriter: w, accepts: r.Method != http.MethodHead &&
			r.Header.Get("Range") == "" && acceptsGzip(r.Header.Get("Accept-Encoding"))}
		defer cw.close()
		next.ServeHTTP(cw, r)
	})
}

type gzipResponse struct {
	http.ResponseWriter
	accepts     bool
	wroteHeader bool
	zw          *gzip.Writer
}

func (w *gzipResponse) WriteHeader(status int) {
	if w.wroteHeader || (status >= 100 && status < 200) {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.wroteHeader = true
	h := w.Header()
	textType := compressible[mediaType(h.Get("Content-Type"))] && h.Get("Content-Encoding") == ""
	if textType || status == http.StatusNotModified {
		h.Add("Vary", "Accept-Encoding")
	}
	switch {
	case w.accepts && textType && status == http.StatusOK && h.Get("Content-Range") == "":
		h.Del("Content-Length")
		h.Del("Accept-Ranges")
		h.Set("Content-Encoding", "gzip")
		weakenETag(h)
		w.zw = gzipWriters.Get().(*gzip.Writer)
		w.zw.Reset(w.ResponseWriter)
	case w.accepts && status == http.StatusNotModified:
		// The client holds the compressed body, so it gets its validator.
		weakenETag(h)
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *gzipResponse) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.zw != nil {
		return w.zw.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

// ReadFrom keeps the inner writer's zero-copy path (sendfile) for the files
// ServeContent sends uncompressed: segments, images, subtitles.
func (w *gzipResponse) ReadFrom(src io.Reader) (int64, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.zw != nil {
		return io.Copy(w.zw, src)
	}
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	return io.Copy(w.ResponseWriter, src)
}

func (w *gzipResponse) Flush() {
	// Flushing commits the headers, so decide on compression first.
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.zw != nil {
		_ = w.zw.Flush()
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *gzipResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *gzipResponse) close() {
	if w.zw == nil {
		return
	}
	_ = w.zw.Close()
	w.zw.Reset(nil)
	gzipWriters.Put(w.zw)
	w.zw = nil
}

// weakenETag marks a strong validator weak: a strong one names exact bytes,
// and the compressed bytes are not the ones it was computed over.
// If-None-Match compares weakly, so the client's copy still matches.
func weakenETag(h http.Header) {
	if tag := h.Get("ETag"); strings.HasPrefix(tag, `"`) {
		h.Set("ETag", "W/"+tag)
	}
}

func mediaType(contentType string) string {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}
	return mt
}

// acceptsGzip reports whether an Accept-Encoding value allows gzip, either
// by name or through "*", with a nonzero quality.
func acceptsGzip(header string) bool {
	gzipQ, starQ := -1.0, -1.0
	for part := range strings.SplitSeq(header, ",") {
		coding, params, _ := strings.Cut(part, ";")
		q := 1.0
		for param := range strings.SplitSeq(params, ";") {
			if k, v, ok := strings.Cut(param, "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = f
				}
			}
		}
		switch strings.ToLower(strings.TrimSpace(coding)) {
		case "gzip", "x-gzip":
			gzipQ = q
		case "*":
			starQ = q
		}
	}
	if gzipQ >= 0 {
		return gzipQ > 0
	}
	return starQ > 0
}
