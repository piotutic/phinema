// Package server is the HTTP layer: the JSON API, the range-request stream
// endpoint, and the embedded web UI.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/piotutic/phinema/internal/convert"
	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/library"
	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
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

// JSON shapes. These are the API contract the web UI is written against.

type progressJSON struct {
	Position  float64 `json:"position"`
	Duration  float64 `json:"duration"`
	UpdatedAt int64   `json:"updatedAt"`
}

type itemJSON struct {
	ID        int64         `json:"id"`
	InfoHash  string        `json:"infoHash"`
	FileIndex int           `json:"fileIndex"`
	Title     string        `json:"title"`
	Year      *int          `json:"year"`
	Kind      string        `json:"kind"`
	Season    *int          `json:"season"`
	Episode   *int          `json:"episode"`
	Path      string        `json:"path"`
	Size      int64         `json:"size"`
	Cached    int64         `json:"cached"`
	Pinned    bool          `json:"pinned"`
	ThumbURL  *string       `json:"thumbUrl"`
	StreamURL string        `json:"streamUrl"`
	AddedAt   int64         `json:"addedAt"`
	Progress  *progressJSON `json:"progress"`
	Peers     int           `json:"peers"`
	TitleID   *int64        `json:"titleId"`
	// NextID is the next episode of the same show in the library.
	NextID *int64 `json:"nextId"`
	// EpisodeEnd is the last episode of a file holding several.
	EpisodeEnd *int `json:"episodeEnd,omitempty"`
}

type pendingJSON struct {
	InfoHash string `json:"infoHash"`
	Name     string `json:"name"`
	Peers    int    `json:"peers"`
	AddedAt  int64  `json:"addedAt"`
}

func toItemJSON(it library.Item) itemJSON {
	out := itemJSON{
		ID: it.ID, InfoHash: it.InfoHash, FileIndex: it.FileIndex,
		Title: it.Title, Year: it.Year, Kind: it.Kind, Season: it.Season, Episode: it.Episode,
		Path: it.Path, Size: it.Size, Cached: it.Cached, Pinned: it.Pinned,
		StreamURL: fmt.Sprintf("/stream/%s/%d", it.InfoHash, it.FileIndex),
		AddedAt:   it.AddedAt, Peers: it.Peers,
	}
	if it.ThumbAt != 0 {
		u := fmt.Sprintf("/api/items/%d/thumb?v=%d", it.ID, it.ThumbAt)
		out.ThumbURL = &u
	}
	if p := it.Progress; p != nil {
		out.Progress = &progressJSON{Position: p.Position, Duration: p.Duration, UpdatedAt: p.UpdatedAt}
	}
	if it.TitleID != 0 {
		out.TitleID = &it.TitleID
	}
	if it.Next != 0 {
		out.NextID = &it.Next
	}
	out.EpisodeEnd = it.EpisodeEnd
	return out
}

func (s *Server) getLibrary(w http.ResponseWriter, r *http.Request) {
	items, pending, err := s.lib.Snapshot()
	if err != nil {
		s.fail(w, err)
		return
	}
	titles, err := s.lib.Titles()
	if err != nil {
		s.fail(w, err)
		return
	}
	out := struct {
		Items   []itemJSON    `json:"items"`
		Pending []pendingJSON `json:"pending"`
		Titles  []titleJSON   `json:"titles"`
	}{
		Items:   make([]itemJSON, 0, len(items)),
		Pending: make([]pendingJSON, 0, len(pending)),
		Titles:  make([]titleJSON, 0, len(titles)),
	}
	for _, it := range items {
		out.Items = append(out.Items, toItemJSON(it))
	}
	for _, p := range pending {
		out.Pending = append(out.Pending, pendingJSON(p))
	}
	for _, t := range titles {
		out.Titles = append(out.Titles, toTitleJSON(t))
	}
	// The UI polls this every few seconds and sends back the ETag.
	s.writeTaggedJSON(w, r, out)
}

// addTorrent accepts either JSON {"magnet": "..."} or a raw .torrent file
// with Content-Type application/x-bittorrent.
func (s *Server) addTorrent(w http.ResponseWriter, r *http.Request) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var (
		added library.Added
		err   error
	)
	switch mediaType {
	case "application/json":
		var req struct {
			Magnet string `json:"magnet"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		added, err = s.lib.AddMagnet(req.Magnet)
	case "application/x-bittorrent":
		data, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if readErr != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "torrent file too large")
			return
		}
		added, err = s.lib.AddTorrentFile(data)
	default:
		writeError(w, http.StatusUnsupportedMediaType,
			"send application/json with a magnet, or application/x-bittorrent")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("torrent added", "infoHash", added.InfoHash, "name", added.Name)
	writeJSON(w, http.StatusCreated, map[string]any{
		"infoHash": added.InfoHash, "name": added.Name, "ready": added.Ready,
	})
}

func (s *Server) deleteTorrent(w http.ResponseWriter, r *http.Request) {
	if err := s.lib.DeleteTorrent(r.PathValue("hash")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getItem(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	it, err := s.lib.Item(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toItemJSON(it))
}

func (s *Server) patchItem(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	var req struct {
		Title  *string `json:"title"`
		Pinned *bool   `json:"pinned"`
		// EpisodeOf is {"titleId": 12, "season": 1, "episode": 2}.
		EpisodeOf *struct {
			TitleID int64 `json:"titleId"`
			Season  int   `json:"season"`
			Episode int   `json:"episode"`
		} `json:"episodeOf"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	patch := library.ItemPatch{Title: req.Title, Pinned: req.Pinned}
	if e := req.EpisodeOf; e != nil {
		patch.EpisodeOf = &library.EpisodeOf{TitleID: e.TitleID, Season: e.Season, Episode: e.Episode}
	}
	it, err := s.lib.UpdateItem(id, patch)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toItemJSON(it))
}

func (s *Server) deleteItem(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	if err := s.lib.DeleteItem(id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putProgress(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	var req struct {
		Position float64 `json:"position"`
		Duration float64 `json:"duration"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.lib.SetProgress(id, req.Position, req.Duration); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getThumb(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	file, err := s.lib.ThumbPath(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	// The URL carries a version, so the image behind it never changes.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, file)
}

func (s *Server) getStatus(w http.ResponseWriter, r *http.Request) {
	st := s.lib.Status()
	meta, err := s.meta.Status()
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cacheUsed": st.CacheUsed, "cacheLimit": st.CacheLimit,
		"ffmpeg": st.FFmpeg, "media": st.Media, "conversion": s.conv.Available(),
		"offline": st.Offline, "version": s.version, "libraryNotice": st.Notice,
		"metadataEnabled": meta.Enabled, "metadataPending": meta.Waiting, "metadataError": meta.Error,
	})
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settings.Snapshot())
}

// patchSettings takes {"<key>": value, ...}; null resets a key to its
// default. Nothing is saved unless every key is valid.
func (s *Server) patchSettings(w http.ResponseWriter, r *http.Request) {
	var req map[string]json.RawMessage
	if !readJSON(w, r, &req) {
		return
	}
	err := s.settings.Update(req)
	if verr, ok := errors.AsType[*settings.ValidationError](err); ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "some settings were not saved", "fields": verr.Fields,
		})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("settings changed", "keys", slices.Sorted(maps.Keys(req)))
	s.getSettings(w, r)
}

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
	var f *engine.Stream
	if r.URL.Query().Get("cached") == "1" {
		f, err = s.lib.OpenCached(r.PathValue("hash"), index)
	} else {
		f, err = s.lib.Open(r.Context(), r.PathValue("hash"), index)
	}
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
	case errors.Is(err, library.ErrNotFound), errors.Is(err, engine.ErrNotFound),
		errors.Is(err, metadata.ErrNotFound), errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, metadata.ErrDisabled):
		writeError(w, http.StatusConflict, err.Error())
	case metadata.IsProviderError(err):
		s.log.Warn("metadata request failed", "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
	case errors.Is(err, engine.ErrNotReady):
		writeError(w, http.StatusConflict, err.Error())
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
