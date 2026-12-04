package server

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"

	"github.com/piotutic/phinema/internal/settings"
)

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
