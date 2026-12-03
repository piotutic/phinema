package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/piotutic/phinema/internal/store"
	"github.com/piotutic/phinema/internal/testutil"
)

// titleOf finds a title in a library response by its display title.
func titleOf(t *testing.T, lib libraryResponse, name string) map[string]any {
	t.Helper()
	for _, ti := range lib.Titles {
		if ti["title"] == name {
			return ti
		}
	}
	t.Fatalf("no title %q in %v", name, lib.Titles)
	return nil
}

func id(v any) int { return int(v.(float64)) }

// fetchImage gets an image URL and checks it is a cacheable JPEG.
func (a *app) fetchImage(url string) {
	a.t.Helper()
	status, header, body := a.do("GET", url, "", nil)
	if status != http.StatusOK || header.Get("Content-Type") != "image/jpeg" || len(body) < 4 || body[0] != 0xFF {
		a.t.Fatalf("GET %s: status %d, type %q, %d bytes", url, status, header.Get("Content-Type"), len(body))
	}
	if strings.Contains(url, "?v=") && !strings.Contains(header.Get("Cache-Control"), "immutable") {
		a.t.Errorf("GET %s: Cache-Control %q", url, header.Get("Cache-Control"))
	}
}

// TestMetadataFlow adds a film and two episodes of a show, lets them be
// matched against the fake TMDB, and walks the title API.
func TestMetadataFlow(t *testing.T) {
	seed := testutil.Seed(t, "pack", map[string][]byte{
		"Sintel.2010.mp4":        testutil.RandomBytes(1, 300_000),
		"Pioneer.One.S01E01.mp4": testutil.RandomBytes(2, 300_000),
		"Pioneer.One.S01E02.mp4": testutil.RandomBytes(3, 300_000),
	})
	a := newApp(t, "PHINEMA_TMDB_KEY", testutil.TMDBKey)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: %d %s", status, body)
	}

	var lib libraryResponse
	eventually(t, "both titles to be matched", func() bool {
		lib = a.library()
		done := len(lib.Titles) == 2
		for _, ti := range lib.Titles {
			done = done && ti["match"] == "matched"
		}
		return done
	})
	sintel := titleOf(t, lib, "Sintel")
	show := titleOf(t, lib, "Pioneer One")
	sintelID, showID := id(sintel["id"]), id(show["id"])
	if sintel["kind"] != "movie" || sintel["year"] != 2010.0 || sintel["rating"] != 7.25 || sintel["runtime"] != 15.0 ||
		sintel["posterUrl"] != fmt.Sprintf("/api/titles/%d/poster?v=sintelposter", sintelID) ||
		sintel["providerId"] != float64(testutil.TMDBSintel) || sintel["itemCount"] != 1.0 ||
		!strings.Contains(sintel["overview"].(string), "dragon") {
		t.Errorf("sintel = %v", sintel)
	}
	if _, has := sintel["seasonCount"]; has {
		t.Error("a movie has season counts")
	}
	if show["kind"] != "show" || show["seasonCount"] != 1.0 || show["episodeCount"] != 3.0 ||
		show["availableEpisodeCount"] != 2.0 || show["itemCount"] != 2.0 {
		t.Errorf("show = %v", show)
	}
	items := map[string]int{} // path -> id
	for _, it := range lib.Items {
		items[it["path"].(string)] = id(it["id"])
		want := showID
		if strings.HasPrefix(it["path"].(string), "Sintel") {
			want = sintelID
		}
		if it["titleId"] != float64(want) {
			t.Errorf("item %v has titleId %v, want %d", it["path"], it["titleId"], want)
		}
	}
	a.fetchImage(sintel["posterUrl"].(string))
	a.fetchImage(sintel["backdropUrl"].(string))

	// The show in full: every known episode, with the files there are.
	var detail struct {
		Title   string `json:"title"`
		Cast    []map[string]any
		Items   []map[string]any
		Seasons []struct {
			Season   int
			Episodes []struct {
				Episode  int
				Name     string
				AirDate  *string
				Runtime  *int
				StillURL *string
				ItemIDs  []int
			}
		}
	}
	a.getJSON(fmt.Sprintf("/api/titles/%d", showID), &detail)
	if len(detail.Seasons) != 1 || detail.Seasons[0].Season != 1 || len(detail.Seasons[0].Episodes) != 3 || len(detail.Items) != 2 {
		t.Fatalf("show detail = %+v", detail)
	}
	eps := detail.Seasons[0].Episodes
	if eps[0].Name != "Arrival" || *eps[0].AirDate != "2010-06-16" || *eps[0].Runtime != 35 ||
		len(eps[0].ItemIDs) != 1 || eps[0].ItemIDs[0] != items["Pioneer.One.S01E01.mp4"] || len(eps[2].ItemIDs) != 0 {
		t.Errorf("episodes = %+v", eps)
	}
	a.fetchImage(*eps[2].StillURL)
	if len(detail.Cast) != 1 || detail.Cast[0]["character"] != "Agent" {
		t.Fatalf("cast = %v", detail.Cast)
	}
	a.fetchImage(detail.Cast[0]["photoUrl"].(string))

	// Fixing a match: candidates (with posters through Phinema), pick one.
	titlePath := fmt.Sprintf("/api/titles/%d", sintelID)
	var matches struct {
		Candidates []map[string]any `json:"candidates"`
	}
	a.getJSON(titlePath+"/matches", &matches)
	if len(matches.Candidates) != 2 {
		t.Fatalf("candidates = %v", matches.Candidates)
	}
	for _, c := range matches.Candidates {
		u, _ := c["posterUrl"].(string)
		if !strings.HasPrefix(u, titlePath+"/matches/") {
			t.Fatalf("candidate poster URL %q", u)
		}
		status, header, _ := a.do("GET", u, "", nil)
		if status != http.StatusOK || header.Get("Content-Type") != "image/jpeg" {
			t.Errorf("candidate poster: %d %s", status, header.Get("Content-Type"))
		}
	}
	a.getJSON(titlePath+"/matches?q=Big+Buck&year=2008", &matches)
	if len(matches.Candidates) != 1 || matches.Candidates[0]["providerId"] != float64(testutil.TMDBBigBuckBunny) {
		t.Errorf("search with q and year = %v", matches.Candidates)
	}

	status, _, body := a.do("PUT", titlePath+"/match", "application/json", []byte(fmt.Sprintf(`{"providerId":%d}`, testutil.TMDBSintelExtras)))
	var got map[string]any
	json.Unmarshal(body, &got)
	if status != http.StatusOK || got["match"] != "manual" || got["title"] != "Sintel: Behind the Dragon" ||
		got["posterUrl"] != titlePath+"/poster?v=sintelextras" {
		t.Fatalf("manual match: %d %s", status, body)
	}
	a.fetchImage(got["posterUrl"].(string))
	if status, _, _ := a.do("PUT", titlePath+"/match", "application/json", []byte(`{"providerId":0}`)); status != http.StatusBadRequest {
		t.Errorf("match to 0: %d", status)
	}

	status, _, body = a.do("DELETE", titlePath+"/match", "", nil)
	json.Unmarshal(body, &got)
	if status != http.StatusOK || got["match"] != "unmatched" || got["title"] != "Sintel" || got["posterUrl"] != nil {
		t.Fatalf("unmatch: %d %s", status, body)
	}
	if status, _, _ := a.do("GET", titlePath+"/poster", "", nil); status != http.StatusNotFound {
		t.Errorf("poster after unmatch: %d", status)
	}

	if status, _, body := a.do("POST", titlePath+"/refresh", "", nil); status != http.StatusAccepted {
		t.Fatalf("refresh: %d %s", status, body)
	}
	eventually(t, "the refreshed title to be matched", func() bool {
		a.getJSON(titlePath, &got)
		return got["match"] == "matched"
	})

	// A manual edit of the name drops the match and looks it up again.
	status, _, body = a.do("PATCH", titlePath, "application/json", []byte(`{"title":"Big Buck Bunny","year":2008}`))
	json.Unmarshal(body, &got)
	if status != http.StatusOK || got["localTitle"] != "Big Buck Bunny" || got["localYear"] != 2008.0 {
		t.Fatalf("patch title: %d %s", status, body)
	}
	eventually(t, "the renamed title to be matched", func() bool {
		a.getJSON(titlePath, &got)
		return got["match"] == "matched" && got["providerId"] == float64(testutil.TMDBBigBuckBunny)
	})
	for _, bad := range []string{`{"title":" "}`, `{"year":"soon"}`, `{"year":1500}`} {
		if status, _, _ := a.do("PATCH", titlePath, "application/json", []byte(bad)); status != http.StatusBadRequest {
			t.Errorf("PATCH %s: %d", bad, status)
		}
	}

	var st map[string]any
	a.getJSON("/api/status", &st)
	if st["metadataEnabled"] != true || st["metadataPending"] != 0.0 || st["metadataError"] != "" {
		t.Errorf("status = %v", st)
	}

	// Renaming an episode's file moves it to another show; removing the
	// last file of a title removes the title and its images.
	ep2 := items["Pioneer.One.S01E02.mp4"]
	status, _, body = a.do("PATCH", fmt.Sprintf("/api/items/%d", ep2), "application/json", []byte(`{"title":"Pioneer Two"}`))
	json.Unmarshal(body, &got)
	if status != http.StatusOK || got["titleId"] == float64(showID) || got["title"] != "Pioneer Two" {
		t.Fatalf("rename episode: %d %s", status, body)
	}
	newShow := id(got["titleId"])
	a.getJSON(fmt.Sprintf("/api/titles/%d", showID), &got)
	if got["itemCount"] != 1.0 {
		t.Errorf("show keeps %v items", got["itemCount"])
	}
	a.do("DELETE", fmt.Sprintf("/api/items/%d", ep2), "", nil)
	if status, _, _ := a.do("GET", fmt.Sprintf("/api/titles/%d", newShow), "", nil); status != http.StatusNotFound {
		t.Errorf("title of a deleted item: %d", status)
	}
	a.do("DELETE", fmt.Sprintf("/api/items/%d", items["Pioneer.One.S01E01.mp4"]), "", nil)
	if status, _, _ := a.do("GET", fmt.Sprintf("/api/titles/%d", showID), "", nil); status != http.StatusNotFound {
		t.Errorf("show after its last item went: %d", status)
	}
	if _, err := os.Stat(filepath.Join(a.imageDir, fmt.Sprint(showID))); !os.IsNotExist(err) {
		t.Errorf("show images left on disk: %v", err)
	}

	// The browser is only ever sent to Phinema itself.
	_, _, body = a.do("GET", "/api/library", "", nil)
	_, _, detailBody := a.do("GET", titlePath, "", nil)
	for _, b := range [][]byte{body, detailBody} {
		if strings.Contains(string(b), "http") {
			t.Errorf("absolute URL in API output: %s", b)
		}
	}

	for _, path := range []string{"/api/titles/9999", "/api/titles/abc", "/api/titles/9999/poster",
		titlePath + "/seasons/1/episodes/1/still", titlePath + "/cast/99/photo", "/api/titles/9999/matches"} {
		if status, header, _ := a.do("GET", path, "", nil); status != http.StatusNotFound ||
			!strings.HasPrefix(header.Get("Content-Type"), "application/json") {
			t.Errorf("GET %s: %d %s", path, status, header.Get("Content-Type"))
		}
	}
}

func TestMetadataOff(t *testing.T) {
	seed := testutil.Seed(t, "Sintel.2010.mp4", map[string][]byte{"Sintel.2010.mp4": testutil.RandomBytes(1, 200_000)})
	a := newApp(t)
	a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile)
	lib := a.library()
	if len(lib.Titles) != 1 || lib.Titles[0]["title"] != "Sintel" || lib.Titles[0]["match"] != "pending" ||
		lib.Titles[0]["posterUrl"] != nil {
		t.Fatalf("titles = %v", lib.Titles)
	}
	titlePath := fmt.Sprintf("/api/titles/%d", id(lib.Titles[0]["id"]))
	for _, req := range []struct{ method, path, body string }{
		{"GET", titlePath + "/matches", ""},
		{"PUT", titlePath + "/match", `{"providerId":1002}`},
		{"POST", titlePath + "/refresh", ""},
	} {
		ct := ""
		if req.body != "" {
			ct = "application/json"
		}
		status, _, body := a.do(req.method, req.path, ct, []byte(req.body))
		if status != http.StatusConflict || !strings.Contains(string(body), "TMDB API key") {
			t.Errorf("%s %s: %d %s", req.method, req.path, status, body)
		}
	}
	var st map[string]any
	a.getJSON("/api/status", &st)
	if st["metadataEnabled"] != false || st["metadataPending"] != 1.0 {
		t.Errorf("status = %v", st)
	}
	if r := a.tmdb.Requests(); len(r) != 0 {
		t.Fatalf("requests to TMDB without a key: %v", r)
	}
}

// TestDeleteTitle removes a show with its files in one request and leaves
// the other title alone.
func TestDeleteTitle(t *testing.T) {
	seed := testutil.Seed(t, "pack", map[string][]byte{
		"Sintel.2010.mp4":        testutil.RandomBytes(4, 300_000),
		"Pioneer.One.S01E01.mp4": testutil.RandomBytes(5, 300_000),
		"Pioneer.One.S01E02.mp4": testutil.RandomBytes(6, 300_000),
	})
	a := newApp(t)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: %d %s", status, body)
	}
	var lib libraryResponse
	eventually(t, "the files to become items", func() bool {
		lib = a.library()
		return len(lib.Items) == 3 && len(lib.Titles) == 2
	})
	showPath := fmt.Sprintf("/api/titles/%d", id(titleOf(t, lib, "Pioneer One")["id"]))

	if status, _, body := a.do("DELETE", showPath, "", nil); status != http.StatusNoContent {
		t.Fatalf("DELETE %s: %d %s", showPath, status, body)
	}
	lib = a.library()
	if len(lib.Items) != 1 || lib.Items[0]["kind"] != "movie" || len(lib.Titles) != 1 {
		t.Fatalf("after deleting the show: %d items, %d titles", len(lib.Items), len(lib.Titles))
	}
	for _, path := range []string{showPath, "/api/titles/9999", "/api/titles/abc"} {
		if status, _, _ := a.do("DELETE", path, "", nil); status != http.StatusNotFound {
			t.Errorf("DELETE %s: %d", path, status)
		}
	}
}

// TestTitleGenres checks that titles are listed with film genres only.
func TestTitleGenres(t *testing.T) {
	got := toTitleJSON(store.Title{Kind: store.Show, Genres: []string{"Sci-Fi & Fantasy", "Action & Adventure", "Action"}}).Genres
	if want := []string{"Science Fiction", "Fantasy", "Action", "Adventure"}; !slices.Equal(got, want) {
		t.Errorf("genres = %q, want %q", got, want)
	}
	if got := toTitleJSON(store.Title{}).Genres; got == nil || len(got) != 0 {
		t.Errorf("no genres = %#v, want []", got)
	}
}

// TestItemEpisodeOf makes a file read as a film an episode of a show.
func TestItemEpisodeOf(t *testing.T) {
	seed := testutil.Seed(t, "pack", map[string][]byte{
		"Pioneer.One.S01E01.mp4":         testutil.RandomBytes(1, 300_000),
		"Pioneer One Quarantine Cut.mp4": testutil.RandomBytes(2, 300_000),
		"Sintel.2010.mp4":                testutil.RandomBytes(3, 300_000),
	})
	a := newApp(t)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: %d %s", status, body)
	}
	lib := a.library()
	show, sintel := titleOf(t, lib, "Pioneer One"), titleOf(t, lib, "Sintel")
	var stray int
	for _, it := range lib.Items {
		if strings.HasSuffix(it["path"].(string), "Quarantine Cut.mp4") {
			stray = id(it["id"])
		}
	}
	patch := func(item int, body string) (int, map[string]any) {
		t.Helper()
		status, _, raw := a.do("PATCH", fmt.Sprintf("/api/items/%d", item), "application/json", []byte(body))
		var out map[string]any
		json.Unmarshal(raw, &out)
		return status, out
	}

	body := fmt.Sprintf(`{"episodeOf": {"titleId": %d, "season": 1, "episode": 2}}`, id(show["id"]))
	status, it := patch(stray, body)
	if status != http.StatusOK || it["kind"] != "episode" || it["season"] != 1.0 || it["episode"] != 2.0 ||
		it["titleId"] != show["id"] || it["title"] != "Pioneer One" {
		t.Fatalf("PATCH: %d %v", status, it)
	}
	lib = a.library()
	if len(lib.Titles) != 2 {
		t.Errorf("the film's title is left: %v", lib.Titles)
	}
	if s := titleOf(t, lib, "Pioneer One"); s["availableEpisodeCount"] != 2.0 {
		t.Errorf("show = %v", s)
	}

	for _, c := range []struct {
		item   int
		body   string
		status int
	}{
		{stray, fmt.Sprintf(`{"episodeOf": {"titleId": %d, "season": 1, "episode": 1}}`, id(sintel["id"])), http.StatusBadRequest},
		{stray, fmt.Sprintf(`{"episodeOf": {"titleId": %d, "season": 1, "episode": 0}}`, id(show["id"])), http.StatusBadRequest},
		{stray, fmt.Sprintf(`{"episodeOf": {"titleId": %d, "season": -1, "episode": 1}}`, id(show["id"])), http.StatusBadRequest},
		{stray, `{"episodeOf": {"titleId": 9999, "season": 1, "episode": 1}}`, http.StatusNotFound},
		{9999, body, http.StatusNotFound},
		{stray, fmt.Sprintf(`{"episodeOf": {"titleId": %d, "season": 1000, "episode": 1}}`, id(show["id"])), http.StatusBadRequest},
		{stray, fmt.Sprintf(`{"episodeOf": {"titleId": %d, "season": 1, "episode": 10000}}`, id(show["id"])), http.StatusBadRequest},
	} {
		if status, out := patch(c.item, c.body); status != c.status {
			t.Errorf("PATCH %d %s: %d %v, want %d", c.item, c.body, status, out, c.status)
		}
	}
	if _, out := patch(stray, fmt.Sprintf(`{"episodeOf": {"titleId": %d, "season": 1000, "episode": 1}}`, id(show["id"]))); out["error"] != "season must be from 0 to 999 and episode from 1 to 9999" {
		t.Errorf("limit error = %v", out)
	}

	// A misnumbered episode is fixed within its own show.
	body = fmt.Sprintf(`{"episodeOf": {"titleId": %d, "season": 1, "episode": 5}}`, id(show["id"]))
	if status, it := patch(stray, body); status != http.StatusOK || it["episode"] != 5.0 || it["titleId"] != show["id"] {
		t.Errorf("renumbering in place: %d %v", status, it)
	}
}

// TestDoubleEpisode checks that a file of two episodes says so and is listed
// under both.
func TestDoubleEpisode(t *testing.T) {
	seed := testutil.Seed(t, "Pioneer One", map[string][]byte{
		"Pioneer.One.S01E01E02.mp4": testutil.RandomBytes(1, 300_000),
		"Pioneer.One.S01E03.mp4":    testutil.RandomBytes(2, 300_000),
	})
	a := newApp(t)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: %d %s", status, body)
	}
	lib := a.library()
	items := map[string]map[string]any{}
	for _, it := range lib.Items {
		items[strings.TrimPrefix(it["path"].(string), "Pioneer One/")] = it
	}
	double, single := items["Pioneer.One.S01E01E02.mp4"], items["Pioneer.One.S01E03.mp4"]
	if double["kind"] != "episode" || double["episode"] != 1.0 || double["episodeEnd"] != 2.0 {
		t.Errorf("double = %v", double)
	}
	if _, has := single["episodeEnd"]; has {
		t.Errorf("single episode has an end: %v", single)
	}
	show := titleOf(t, lib, "Pioneer One")
	if show["availableEpisodeCount"] != 3.0 || show["episodeCount"] != 3.0 {
		t.Errorf("show = %v", show)
	}
	var detail struct {
		Seasons []struct {
			Episodes []struct {
				Episode int
				ItemIDs []int
			}
		}
	}
	a.getJSON(fmt.Sprintf("/api/titles/%d", id(show["id"])), &detail)
	if len(detail.Seasons) != 1 || len(detail.Seasons[0].Episodes) != 3 {
		t.Fatalf("detail = %+v", detail)
	}
	for _, e := range detail.Seasons[0].Episodes[:2] {
		if len(e.ItemIDs) != 1 || e.ItemIDs[0] != id(double["id"]) {
			t.Errorf("episode %d lists %v, want the double episode", e.Episode, e.ItemIDs)
		}
	}
}
