package server

import (
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
)

// stream serves one file of a torrent with HTTP Range support. The player
// seeks by asking for a new range; the engine fetches those pieces first.
// With ?cached=1 only data already downloaded is served and the response
// breaks off where it ends; ffmpeg reads preview frames this way. With
// ?session=<id> the file is a conversion session's input, and reads wait
// while that session is far enough ahead of its player.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	f, err := s.lib.Open(r.Context(), r.PathValue("hash"), index, r.URL.Query().Get("cached") == "1")
	if err != nil {
		s.fail(w, err)
		return
	}
	defer f.Close()
	var content io.ReadSeeker = f
	if sid := r.URL.Query().Get("session"); sid != "" {
		if content, err = s.conv.Pace(r.Context(), sid, f); err != nil {
			s.fail(w, err)
			return
		}
	} else if run := r.URL.Query().Get("subtitles"); run != "" {
		if content, err = s.lib.PaceSubtitles(r.Context(), run, f, f.Size); err != nil {
			s.fail(w, err)
			return
		}
	}

	if ct := contentType(f.Name); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	// The zero time disables If-Modified-Since handling; torrent data is
	// immutable, so the info hash and index in the URL identify it fully.
	http.ServeContent(w, r, f.Name, time.Time{}, content)
}

// contentType maps the containers browsers care about. Returning "" lets
// ServeContent fall back to its own detection.
func contentType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".mov":
		return "video/quicktime"
	case ".ogv":
		return "video/ogg"
	}
	return ""
}
