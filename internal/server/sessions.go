package server

import (
	"fmt"
	"net/http"

	"github.com/piotutic/phinema/internal/convert"
)

// sessionJSON describes a conversion session. Times are in seconds of the
// file; the session's own media time 0 is at start.
type sessionJSON struct {
	ID          string `json:"id"`
	ItemID      int64  `json:"itemId"`
	PlaylistURL string `json:"playlistUrl"`
	// Start is where the output begins, which for copied video is the
	// keyframe at or before the requested time.
	Start float64 `json:"start"`
	Video string  `json:"video"` // "copy" or "transcode"
	Audio string  `json:"audio"` // "copy", "transcode" or "none"
	// Height is the height a transcode is capped to; null keeps the source's.
	Height *int `json:"height"`
	// Hardware is the video hardware a transcode runs on, such as "vaapi";
	// null on the processor.
	Hardware *string `json:"hardware"`
	State    string  `json:"state"` // "starting", "running", "done" or "failed"
	Ready    bool    `json:"ready"`
	// From and To bound what can be played without a new session.
	From float64 `json:"from"`
	To   float64 `json:"to"`
	// Slow says why the session cannot keep up: "download" or "conversion".
	Slow  *string `json:"slow"`
	Error *string `json:"error"`
}

func toSessionJSON(in convert.Info) sessionJSON {
	out := sessionJSON{
		ID: in.ID, ItemID: in.Item, PlaylistURL: fmt.Sprintf("/api/sessions/%s/index.m3u8", in.ID),
		Start: in.Start, Video: in.Video, Audio: in.Audio, State: in.State, Ready: in.Ready,
		From: in.From, To: in.To, Slow: nonEmpty(in.Slow), Error: nonEmpty(in.Error),
		Hardware: nonEmpty(in.Hardware),
	}
	if in.Height > 0 {
		out.Height = &in.Height
	}
	return out
}

// startSession takes {"start": seconds, "audio": stream index or null for
// the default track, "quality": "original", "1080p", "720p", "480p" or
// null for the default, "plays": what the browser decodes beyond H.264 and
// AAC, such as ["hevc:10", "eac3"], "replace": a session to end first,
// "native": true for Apple's player, which plays HLS itself (see
// convert.Request.Native)}.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	var req struct {
		Start   float64  `json:"start"`
		Audio   *int     `json:"audio"`
		Quality *string  `json:"quality"`
		Plays   []string `json:"plays"`
		Replace string   `json:"replace"`
		Native  bool     `json:"native"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	cr := convert.Request{Item: id, Start: req.Start, Audio: -1, Plays: req.Plays, Replace: req.Replace, Native: req.Native}
	if req.Audio != nil {
		if *req.Audio < 0 {
			writeError(w, http.StatusBadRequest, "audio must be a stream index")
			return
		}
		cr.Audio = *req.Audio
	}
	if req.Quality != nil {
		cr.Quality = *req.Quality
	}
	in, err := s.conv.Start(r.Context(), cr)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toSessionJSON(in))
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	in, err := s.conv.Status(r.PathValue("sid"))
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, toSessionJSON(in))
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	if err := s.conv.Stop(r.PathValue("sid")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getPlaylist(w http.ResponseWriter, r *http.Request) {
	s.writePlaylist(w, r, "")
}

// getSegment serves a session's init segment or a media segment. The name
// is checked against the session's own file names before it becomes a path.
func (s *Server) getSegment(w http.ResponseWriter, r *http.Request) {
	s.writeFile(w, r, "")
}

// getStreamFile serves the playlist, init segment or a media segment of one
// of a session's separate streams, "video" or "audio".
func (s *Server) getStreamFile(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("name") == "index.m3u8" {
		s.writePlaylist(w, r, r.PathValue("stream"))
		return
	}
	s.writeFile(w, r, r.PathValue("stream"))
}

func (s *Server) writePlaylist(w http.ResponseWriter, r *http.Request, stream string) {
	data, err := s.conv.Playlist(r.Context(), r.PathValue("sid"), stream)
	if err != nil {
		s.fail(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/vnd.apple.mpegurl")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) writeFile(w http.ResponseWriter, r *http.Request, stream string) {
	file, err := s.conv.File(r.PathValue("sid"), stream, r.PathValue("name"))
	if err != nil {
		s.fail(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "video/mp4")
	h.Set("X-Content-Type-Options", "nosniff")
	// A session's files never change, and its id is never reused.
	h.Set("Cache-Control", "private, max-age=3600, immutable")
	http.ServeFile(w, r, file)
}
