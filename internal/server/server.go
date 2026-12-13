// Package server is the HTTP layer: the JSON API, the range-request stream
// endpoint, and the embedded web UI.
package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/piotutic/phinema/internal/convert"
	"github.com/piotutic/phinema/internal/library"
	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/settings"
)

// maxBody caps request bodies; the largest legitimate one is a .torrent file.
const maxBody = 10 << 20

// Server wires the library to HTTP.
type Server struct {
	lib      *library.Library
	meta     *metadata.Service
	conv     *convert.Manager
	settings *settings.Settings
	guard    *guard
	static   fs.FS
	version  string
	log      *slog.Logger
}

// Options configures the HTTP server.
type Options struct {
	Library  *library.Library
	Metadata *metadata.Service
	// Converter runs the conversion sessions of the player.
	Converter *convert.Manager
	// Static is the built web UI.
	Static fs.FS
	// Settings is served and changed by the settings API. Its allowed hosts
	// are the Host header values accepted besides the built-in local ones.
	Settings *settings.Settings
	Version  string
	Logger   *slog.Logger
}

// New builds the HTTP handler.
func New(opts Options) http.Handler {
	s := &Server{
		lib:      opts.Library,
		meta:     opts.Metadata,
		conv:     opts.Converter,
		settings: opts.Settings,
		guard: &guard{allowedHosts: func() string {
			return settings.Get(opts.Settings, settings.AllowedHosts)
		}},
		static:  opts.Static,
		version: opts.Version,
		log:     opts.Logger,
	}
	if s.log == nil {
		s.log = slog.Default()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/library", s.getLibrary)
	mux.HandleFunc("POST /api/torrents", s.addTorrent)
	mux.HandleFunc("DELETE /api/torrents/{hash}", s.deleteTorrent)
	mux.HandleFunc("GET /api/items/{id}", s.getItem)
	mux.HandleFunc("PATCH /api/items/{id}", s.patchItem)
	mux.HandleFunc("DELETE /api/items/{id}", s.deleteItem)
	mux.HandleFunc("PUT /api/items/{id}/progress", s.putProgress)
	mux.HandleFunc("GET /api/items/{id}/thumb", s.getThumb)
	mux.HandleFunc("GET /api/items/{id}/media", s.getMedia)
	mux.HandleFunc("GET /api/items/{id}/subtitles/{track}", s.getSubtitle)
	mux.HandleFunc("GET /api/items/{id}/stats", s.getItemStats)
	mux.HandleFunc("GET /api/items/{id}/preview", s.getPreview)
	mux.HandleFunc("POST /api/items/{id}/sessions", s.startSession)
	mux.HandleFunc("GET /api/sessions/{sid}", s.getSession)
	mux.HandleFunc("DELETE /api/sessions/{sid}", s.deleteSession)
	mux.HandleFunc("GET /api/sessions/{sid}/index.m3u8", s.getPlaylist)
	mux.HandleFunc("GET /api/sessions/{sid}/{name}", s.getSegment)
	mux.HandleFunc("GET /api/sessions/{sid}/{stream}/{name}", s.getStreamFile)
	mux.HandleFunc("GET /api/activity", s.getActivity)
	mux.HandleFunc("GET /api/titles/{id}", s.getTitle)
	mux.HandleFunc("PATCH /api/titles/{id}", s.patchTitle)
	mux.HandleFunc("DELETE /api/titles/{id}", s.deleteTitle)
	mux.HandleFunc("GET /api/titles/{id}/matches", s.getMatches)
	mux.HandleFunc("GET /api/titles/{id}/matches/{providerId}/poster", s.getCandidatePoster)
	mux.HandleFunc("PUT /api/titles/{id}/match", s.putMatch)
	mux.HandleFunc("DELETE /api/titles/{id}/match", s.deleteMatch)
	mux.HandleFunc("POST /api/titles/{id}/refresh", s.refreshTitle)
	mux.HandleFunc("GET /api/titles/{id}/poster", s.titleImage(metadata.Poster))
	mux.HandleFunc("GET /api/titles/{id}/backdrop", s.titleImage(metadata.Backdrop))
	mux.HandleFunc("GET /api/titles/{id}/seasons/{a}/episodes/{b}/still", s.titleImage(metadata.Still))
	mux.HandleFunc("GET /api/titles/{id}/cast/{a}/photo", s.titleImage(metadata.Profile))
	mux.HandleFunc("GET /api/status", s.getStatus)
	mux.HandleFunc("GET /api/settings", s.getSettings)
	mux.HandleFunc("PATCH /api/settings", s.patchSettings)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.HandleFunc("GET /stream/{hash}/{index}", s.stream)
	mux.Handle("/", staticFiles(s.static))
	return s.guard.wrap(compress(mux))
}

func itemID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return 0, false
	}
	return id, true
}

// readJSON decodes a JSON request body, answering 4xx itself on failure.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send application/json")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

// fail maps a library or metadata error to an HTTP response.
func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, library.ErrNotFound), errors.Is(err, metadata.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, metadata.ErrDisabled):
		writeError(w, http.StatusConflict, err.Error())
	case metadata.IsProviderError(err):
		s.log.Warn("metadata request failed", "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
	case errors.Is(err, library.ErrInvalid):
		writeError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), library.ErrInvalid.Error()+": "))
	case errors.Is(err, library.ErrPending):
		writeError(w, http.StatusConflict, strings.TrimPrefix(err.Error(), library.ErrPending.Error()+": "))
	case errors.Is(err, library.ErrUnsupported):
		writeError(w, http.StatusUnprocessableEntity, strings.TrimPrefix(err.Error(), library.ErrUnsupported.Error()+": "))
	case errors.Is(err, library.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, strings.TrimPrefix(err.Error(), library.ErrUnavailable.Error()+": "))
	case errors.Is(err, library.ErrBusy):
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusServiceUnavailable, strings.TrimPrefix(err.Error(), library.ErrBusy.Error()+": "))
	case errors.Is(err, convert.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, convert.ErrInvalid):
		writeError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), convert.ErrInvalid.Error()+": "))
	case errors.Is(err, convert.ErrOff):
		writeError(w, http.StatusConflict, strings.TrimPrefix(err.Error(), convert.ErrOff.Error()+": "))
	case errors.Is(err, convert.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, strings.TrimPrefix(err.Error(), convert.ErrUnavailable.Error()+": "))
	case errors.Is(err, convert.ErrBusy):
		writeError(w, http.StatusServiceUnavailable, strings.TrimPrefix(err.Error(), convert.ErrBusy.Error()+": "))
	default:
		s.log.Error("request failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
