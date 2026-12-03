package server

import (
	"fmt"
	"math"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/piotutic/phinema/internal/library"
	"github.com/piotutic/phinema/internal/media"
)

// JSON shapes of the player endpoints. Durations and times are in seconds,
// sizes in bytes, rates in bytes per second, bit rates in bits per second.

type hintJSON struct {
	Verdict string  `json:"verdict"` // "yes", "maybe" or "no"
	Reason  *string `json:"reason"`
}

type videoJSON struct {
	Index       int      `json:"index"`
	Codec       string   `json:"codec"`
	Profile     string   `json:"profile"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	FrameRate   float64  `json:"frameRate"`
	BitDepth    int      `json:"bitDepth"`
	PixelFormat string   `json:"pixelFormat"`
	HDR         *string  `json:"hdr"`
	Direct      hintJSON `json:"direct"`
}

type audioJSON struct {
	Index         int      `json:"index"`
	Codec         string   `json:"codec"`
	Profile       string   `json:"profile"`
	Channels      int      `json:"channels"`
	ChannelLayout string   `json:"channelLayout"`
	Language      *string  `json:"language"`
	Title         string   `json:"title"`
	Default       bool     `json:"default"`
	Direct        hintJSON `json:"direct"`
}

type subtitleJSON struct {
	ID              string  `json:"id"`
	Source          string  `json:"source"` // "embedded" or "file"
	Index           *int    `json:"index"`
	FileIndex       *int    `json:"fileIndex"`
	Path            *string `json:"path"`
	Codec           string  `json:"codec"`
	Kind            string  `json:"kind"` // "text", "image" or "unknown"
	Supported       bool    `json:"supported"`
	Ready           bool    `json:"ready"`
	Language        *string `json:"language"`
	Title           string  `json:"title"`
	Default         bool    `json:"default"`
	Forced          bool    `json:"forced"`
	HearingImpaired bool    `json:"hearingImpaired"`
	URL             *string `json:"url"`
}

type extractionJSON struct {
	State    string  `json:"state"` // "none", "running", "ready" or "failed"
	Progress float64 `json:"progress"`
	Error    *string `json:"error"`
}

type mediaJSON struct {
	Container  string          `json:"container"`
	Duration   *float64        `json:"duration"`
	Bitrate    *int64          `json:"bitrate"`
	Video      *videoJSON      `json:"video"`
	Audio      []audioJSON     `json:"audio"`
	Subtitles  []subtitleJSON  `json:"subtitles"`
	Direct     directJSON      `json:"direct"`
	Extraction *extractionJSON `json:"subtitleExtraction"`
	// PreviewInterval is the spacing of seek preview frames in seconds.
	PreviewInterval int `json:"previewInterval"`
}

type directJSON struct {
	Verdict string   `json:"verdict"`
	Reasons []string `json:"reasons"`
}

func toHintJSON(h media.Hint) hintJSON {
	return hintJSON{Verdict: h.Verdict, Reason: nonEmpty(h.Reason)}
}

func toExtractionJSON(e library.Extraction) *extractionJSON {
	return &extractionJSON{State: e.State, Progress: e.Progress, Error: nonEmpty(e.Error)}
}

// sidecarCodecs names subtitle file formats as ffprobe names the codecs.
var sidecarCodecs = map[string]string{"srt": "subrip", "vtt": "webvtt", "ass": "ass"}

func toMediaJSON(id int64, m library.MediaInfo) mediaJSON {
	out := mediaJSON{
		Container: m.Container,
		Audio:     []audioJSON{}, Subtitles: []subtitleJSON{},
		Direct:          directJSON{Verdict: m.Direct.Verdict, Reasons: m.Direct.Reasons},
		PreviewInterval: library.PreviewInterval,
	}
	if m.Duration > 0 {
		out.Duration = &m.Duration
	}
	if m.Bitrate > 0 {
		out.Bitrate = &m.Bitrate
	}
	if v := m.Video; v != nil {
		out.Video = &videoJSON{
			Index: v.Index, Codec: v.Codec, Profile: v.Profile, Width: v.Width, Height: v.Height,
			FrameRate: v.FrameRate, BitDepth: v.BitDepth, PixelFormat: v.PixelFormat, HDR: nonEmpty(v.HDR),
			Direct: toHintJSON(media.VideoHint(*v)),
		}
	}
	for _, a := range m.Audio {
		out.Audio = append(out.Audio, audioJSON{
			Index: a.Index, Codec: a.Codec, Profile: a.Profile, Channels: a.Channels, ChannelLayout: a.ChannelLayout,
			Language: nonEmpty(a.Language), Title: a.Title, Default: a.Default, Direct: toHintJSON(media.AudioHint(a)),
		})
	}
	for _, s := range m.Subtitles {
		// Embedded text tracks are extracted as they are asked for, so they
		// are ready at once (see getSubtitle).
		sj := subtitleJSON{
			ID: "e" + strconv.Itoa(s.Index), Source: "embedded", Index: &s.Index, Codec: s.Codec, Kind: s.Kind,
			Supported: s.Kind == media.Text, Ready: s.Kind == media.Text,
			Language: nonEmpty(s.Language), Title: s.Title,
			Default: s.Default, Forced: s.Forced, HearingImpaired: s.HearingImpaired,
		}
		out.Subtitles = append(out.Subtitles, withURL(id, sj))
	}
	for _, s := range m.Sidecars {
		sj := subtitleJSON{
			ID: "s" + strconv.Itoa(s.FileIndex), Source: "file", FileIndex: &s.FileIndex, Path: &s.Path,
			Codec: sidecarCodecs[s.Format], Kind: media.Text, Supported: true, Ready: true,
			Language: nonEmpty(s.Language), Title: s.Title, Forced: s.Forced, HearingImpaired: s.HearingImpaired,
		}
		out.Subtitles = append(out.Subtitles, withURL(id, sj))
	}
	if m.Extraction != nil {
		out.Extraction = toExtractionJSON(*m.Extraction)
	}
	return out
}

func withURL(id int64, s subtitleJSON) subtitleJSON {
	if s.Supported {
		u := fmt.Sprintf("/api/items/%d/subtitles/%s", id, s.ID)
		s.URL = &u
	}
	return s
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Server) getMedia(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	m, err := s.lib.Media(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toMediaJSON(id, m))
}

// getSubtitle serves a subtitle track as WebVTT. The text comes from the
// torrent, so it is served with a fixed type, no sniffing and a sandbox.
//
// An embedded text track that has not been extracted whole is extracted
// while it is asked for (see library/live.go), and served in parts. The
// player asks every few seconds with ?at= its playback position in seconds,
// player= a name of its own (so players far apart in one video each keep
// their run) and, after the first answer, run= and from= copied from the
// last answer's
// X-Subtitles-Run and X-Subtitles-Next headers; each answer has the cues
// extracted since the last. Such an answer says "X-Subtitles: partial", and
// X-Subtitles-Reached says how far into the file, in seconds, extraction
// has read, and X-Subtitles-State whether it is "queued" (waiting for other
// extractions), "running" or "done" (it read to the end: nothing more comes
// unless the player moves back). A whole track says "X-Subtitles: complete".
func (s *Server) getSubtitle(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	var c library.Cursor
	q := r.URL.Query()
	if v := q.Get("at"); v != "" {
		at, err := strconv.ParseFloat(v, 64)
		if err != nil || !(at >= 0) || math.IsInf(at, 1) {
			writeError(w, http.StatusBadRequest, "at must be a time in seconds")
			return
		}
		c.At = at
	}
	if v := q.Get("from"); v != "" {
		from, err := strconv.ParseInt(v, 10, 64)
		if err != nil || from < 0 {
			writeError(w, http.StatusBadRequest, "from must be a byte offset")
			return
		}
		c.From = from
	}
	c.Run, c.Player = q.Get("run"), q.Get("player")
	if len(c.Run) > 64 || len(c.Player) > 64 {
		writeError(w, http.StatusBadRequest, "run and player are short names")
		return
	}
	text, err := s.lib.Subtitle(r.Context(), id, r.PathValue("track"), c)
	if err != nil {
		s.fail(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/vtt; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	if text.File == "" {
		h.Set("Cache-Control", "no-store")
		h.Set("X-Subtitles", "partial")
		h.Set("X-Subtitles-Run", text.Run)
		h.Set("X-Subtitles-Next", strconv.FormatInt(text.Next, 10))
		h.Set("X-Subtitles-Reached", strconv.FormatFloat(text.Reached, 'f', 1, 64))
		h.Set("X-Subtitles-State", text.State)
		_, _ = w.Write(text.Cues)
		return
	}
	f, err := os.Open(text.File)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer f.Close()
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("X-Subtitles", "complete")
	http.ServeContent(w, r, "", time.Time{}, f)
}

func (s *Server) getItemStats(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	st, err := s.lib.ItemStats(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"loaded": st.Loaded, "peers": st.Peers, "seeders": st.Seeders,
		"downloadRate": st.DownloadRate, "uploadRate": st.UploadRate,
		"size": st.Size, "completed": st.Completed, "ranges": st.Ranges,
	})
}

func (s *Server) getPreview(w http.ResponseWriter, r *http.Request) {
	id, ok := itemID(w, r)
	if !ok {
		return
	}
	t, err := strconv.ParseFloat(r.URL.Query().Get("t"), 64)
	if err != nil || t < 0 {
		writeError(w, http.StatusBadRequest, "t must be a time in seconds")
		return
	}
	file, err := s.lib.Preview(r.Context(), id, t)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, file)
}

type transferJSON struct {
	InfoHash     string  `json:"infoHash"`
	Name         string  `json:"name"`
	State        string  `json:"state"`
	DownloadRate int64   `json:"downloadRate"`
	UploadRate   int64   `json:"uploadRate"`
	Peers        int     `json:"peers"`
	Seeders      int     `json:"seeders"`
	Completed    int64   `json:"completed"`
	Size         *int64  `json:"size"`
	Streaming    bool    `json:"streaming"`
	ItemIDs      []int64 `json:"itemIds"`
}

func (s *Server) getActivity(w http.ResponseWriter, r *http.Request) {
	transfers, err := s.lib.Activity()
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]transferJSON, 0, len(transfers))
	for _, t := range transfers {
		tj := transferJSON{
			InfoHash: t.InfoHash, Name: t.Name, State: t.State,
			DownloadRate: t.DownloadRate, UploadRate: t.UploadRate, Peers: t.Peers, Seeders: t.Seeders,
			Completed: t.Completed, Streaming: t.Streaming, ItemIDs: t.ItemIDs,
		}
		if t.Ready {
			tj.Size = &t.Size
		}
		out = append(out, tj)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"torrents": out})
}
