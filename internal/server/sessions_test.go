package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/piotutic/phinema/internal/testutil"
)

// TestConversionSessionAPI plays an MPEG-4 ASP file with AC-3 sound, which
// no Chromium or Firefox plays as it is, through a conversion session.
func TestConversionSessionAPI(t *testing.T) {
	ffmpeg, _ := needTools(t)
	video := filepath.Join(t.TempDir(), "Night.of.the.Living.Dead.1968.mkv")
	makeVideo(t, ffmpeg, video,
		"-f", "lavfi", "-i", "testsrc2=duration=600:size=160x120:rate=12",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=600",
		"-c:v", "mpeg4", "-q:v", "8", "-c:a", "ac3", "-b:a", "96k")
	seed := testutil.SeedPath(t, video)
	a := newApp(t)
	if status, _, body := a.do("POST", "/api/torrents", "application/x-bittorrent", seed.TorrentFile); status != http.StatusCreated {
		t.Fatalf("add: status %d: %s", status, body)
	}
	seed.Connect(a.engine)
	id := int64(a.library().Items[0]["id"].(float64))

	var st map[string]any
	a.getJSON("/api/status", &st)
	if st["conversion"] != true {
		t.Errorf("status: conversion = %v", st["conversion"])
	}

	start := func(body string) (int, sessionJSON, string) {
		t.Helper()
		status, _, data := a.do("POST", fmt.Sprintf("/api/items/%d/sessions", id), "application/json", []byte(body))
		var s sessionJSON
		_ = json.Unmarshal(data, &s)
		return status, s, string(data)
	}
	for _, bad := range []string{`{"start": -1}`, `{"quality": "4k"}`, `{"audio": 9}`, `{"audio": -2}`} {
		if status, _, body := start(bad); status != http.StatusBadRequest || !strings.Contains(body, `"error"`) {
			t.Errorf("%s: status %d: %s", bad, status, body)
		}
	}

	status, s, body := start(`{"start": 30, "audio": null, "quality": null}`)
	if status != http.StatusCreated {
		t.Fatalf("start: status %d: %s", status, body)
	}
	if s.Start != 30 || s.Video != "transcode" || s.Audio != "transcode" || s.Height != nil ||
		s.PlaylistURL != "/api/sessions/"+s.ID+"/index.m3u8" || len(s.ID) != 32 {
		t.Errorf("session: %s", body)
	}
	base := "/api/sessions/" + s.ID
	eventually(t, "the first segment", func() bool {
		a.getJSON(base, &s)
		return s.Ready
	})

	status, header, playlist := a.do("GET", s.PlaylistURL, "", nil)
	if status != http.StatusOK || header.Get("Content-Type") != "application/vnd.apple.mpegurl" ||
		!strings.Contains(string(playlist), "#EXT-X-START:TIME-OFFSET=0") || !strings.Contains(string(playlist), "\nseg0.m4s\n") {
		t.Fatalf("playlist: status %d\n%s", status, playlist)
	}
	for _, name := range []string{"init.mp4", "seg0.m4s"} {
		status, header, data := a.do("GET", base+"/"+name, "", nil)
		if status != http.StatusOK || header.Get("Content-Type") != "video/mp4" || len(data) < 8 {
			t.Errorf("%s: status %d, %d bytes", name, status, len(data))
		}
	}
	for _, name := range []string{"..%2f..%2fdb%2fphinema.db", "seg0.ts", "seg999.m4s", "index.m3u8.tmp", "%2e%2e"} {
		if status, _, _ := a.do("GET", base+"/"+name, "", nil); status != http.StatusNotFound {
			t.Errorf("%s: status %d", name, status)
		}
	}

	// ffmpeg's input is an open stream, which keeps the torrent from being
	// evicted; the throttle holds it open well before the end of the file.
	eventually(t, "the input to be held open", func() bool {
		a.getJSON(base, &s)
		return a.engine.Streaming(seed.Meta.InfoHash) && s.To < 300
	})

	if status, _, _ := a.do("DELETE", base, "", nil); status != http.StatusNoContent {
		t.Fatalf("delete: status %d", status)
	}
	if status, _, _ := a.do("GET", base, "", nil); status != http.StatusNotFound {
		t.Errorf("status after delete: %d", status)
	}
	if status, _, _ := a.do("GET", base+"/seg0.m4s", "", nil); status != http.StatusNotFound {
		t.Errorf("segment after delete: %d", status)
	}
	entries, _ := os.ReadDir(a.sessionDir)
	if len(entries) != 0 {
		t.Errorf("session files left: %v", entries)
	}
	eventually(t, "the input to be closed", func() bool { return !a.engine.Streaming(seed.Meta.InfoHash) })

	// Apple's player asks for picture and sound as separate streams.
	status, s, body = start(`{"start": 30, "native": true}`)
	if status != http.StatusCreated {
		t.Fatalf("start separate: status %d: %s", status, body)
	}
	base = "/api/sessions/" + s.ID
	eventually(t, "both streams' first segments", func() bool {
		a.getJSON(base, &s)
		return s.Ready
	})
	status, header, playlist = a.do("GET", s.PlaylistURL, "", nil)
	if status != http.StatusOK || header.Get("Content-Type") != "application/vnd.apple.mpegurl" ||
		!strings.Contains(string(playlist), "\nvideo/index.m3u8") || !strings.Contains(string(playlist), `URI="audio/index.m3u8"`) {
		t.Fatalf("multivariant playlist: status %d\n%s", status, playlist)
	}
	for _, stream := range []string{"video", "audio"} {
		status, header, list := a.do("GET", base+"/"+stream+"/index.m3u8", "", nil)
		if status != http.StatusOK || header.Get("Content-Type") != "application/vnd.apple.mpegurl" ||
			!strings.Contains(string(list), "#EXT-X-START:TIME-OFFSET=0") || !strings.Contains(string(list), "\nseg0.m4s\n") {
			t.Errorf("%s playlist: status %d\n%s", stream, status, list)
		}
		for _, name := range []string{"init_" + stream + ".mp4", "seg0.m4s"} {
			status, header, data := a.do("GET", base+"/"+stream+"/"+name, "", nil)
			if status != http.StatusOK || header.Get("Content-Type") != "video/mp4" || len(data) < 8 {
				t.Errorf("%s/%s: status %d, %d bytes", stream, name, status, len(data))
			}
		}
	}
	for _, path := range []string{"init.mp4", "seg0.m4s", "subs/index.m3u8", "video/init_audio.mp4",
		"video/..%2f..%2fdb%2fphinema.db", "audio/init_video.mp4", "video/seg0.ts", "video/seg999.m4s", "audio/index.m3u8.tmp"} {
		if status, _, _ := a.do("GET", base+"/"+path, "", nil); status != http.StatusNotFound {
			t.Errorf("%s: status %d", path, status)
		}
	}
	if status, _, _ := a.do("DELETE", base, "", nil); status != http.StatusNoContent {
		t.Fatalf("delete separate: status %d", status)
	}
	if entries, _ := os.ReadDir(a.sessionDir); len(entries) != 0 {
		t.Errorf("session files left: %v", entries)
	}
}

func TestConversionWithoutFFmpeg(t *testing.T) {
	a := startApp(t, false)
	var st map[string]any
	a.getJSON("/api/status", &st)
	if st["conversion"] != false {
		t.Errorf("status: conversion = %v", st["conversion"])
	}
	status, _, body := a.do("POST", "/api/items/1/sessions", "application/json", []byte(`{"start": 0}`))
	if status != http.StatusServiceUnavailable || !strings.Contains(string(body), "ffmpeg") {
		t.Errorf("start: status %d: %s", status, body)
	}
	if status, _, _ := a.do("GET", "/api/sessions/0123456789abcdef0123456789abcdef", "", nil); status != http.StatusNotFound {
		t.Errorf("unknown session: status %d", status)
	}
}
