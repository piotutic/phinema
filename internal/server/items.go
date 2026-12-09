package server

import (
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/piotutic/phinema/internal/library"
)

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
	// Health is how quickly the item would start playing: ready, good, slow,
	// unavailable or unknown.
	Health string `json:"health"`
	// Seeders is null until a tracker has answered.
	Seeders *int `json:"seeders"`
	// SwarmAt is when trackers were last asked, in Unix seconds; 0 for never.
	SwarmAt int64 `json:"swarmCheckedAt"`
	// Speed is the last download speed in bytes per second; 0 when unknown.
	Speed int64 `json:"speed"`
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
		Health: it.Health, SwarmAt: it.SwarmAt, Speed: it.Speed,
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
	if it.Seeders >= 0 {
		out.Seeders = &it.Seeders
	}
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
