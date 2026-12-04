// Command phinema runs the Phinema server: a torrent engine, a media library
// and the web UI.
package main

import (
	"context"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/piotutic/phinema/internal/convert"
	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/library"
	"github.com/piotutic/phinema/internal/media"
	"github.com/piotutic/phinema/internal/metadata"
	"github.com/piotutic/phinema/internal/server"
	"github.com/piotutic/phinema/internal/settings"
	"github.com/piotutic/phinema/internal/store"
	"github.com/piotutic/phinema/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("phinema stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := settings.New(os.LookupEnv)
	if err != nil {
		return err
	}
	// These come from the environment only: they are needed before the
	// database that holds saved settings is open.
	listen := settings.Get(cfg, settings.Listen)
	dataDir := settings.Get(cfg, settings.DataDir)
	offline := settings.Get(cfg, settings.Offline)

	cacheDir := filepath.Join(dataDir, "cache")
	dbDir := filepath.Join(dataDir, "db")
	thumbDir := filepath.Join(dbDir, "thumbs")
	imageDir := filepath.Join(dbDir, "metadata")
	mediaDir := filepath.Join(dbDir, "media")
	for _, dir := range []string{cacheDir, thumbDir, imageDir, mediaDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	db, err := store.Open(filepath.Join(dbDir, "phinema.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := cfg.Load(db, log); err != nil {
		return err
	}
	peerPort := settings.Get(cfg, settings.PeerPort)
	seed := settings.Get(cfg, settings.Seed)

	eng, err := engine.New(engine.Config{
		DataDir:      cacheDir,
		StateDir:     dbDir,
		ListenPort:   peerPort,
		Seed:         seed,
		UploadRate:   settings.Get(cfg, settings.UploadLimitKBps) << 10,
		DownloadRate: settings.Get(cfg, settings.DownloadLimitKBps) << 10,
		Offline:      offline,
	})
	if err != nil {
		return err
	}
	defer eng.Close()
	settings.Watch(cfg, settings.UploadLimitKBps, func(kbps int) { eng.SetUploadRate(kbps << 10) })
	settings.Watch(cfg, settings.DownloadLimitKBps, func(kbps int) { eng.SetDownloadRate(kbps << 10) })

	ffmpeg, _ := exec.LookPath("ffmpeg")
	ffprobe, _ := exec.LookPath("ffprobe")
	if ffmpeg == "" {
		log.Warn("ffmpeg not found; thumbnails are disabled")
	}
	if ffmpeg == "" || ffprobe == "" {
		log.Warn("ffmpeg or ffprobe not found; media info, subtitles, seek previews and conversion are disabled")
	}
	// One Tools for library and convert, so its process limits hold for both.
	tools := media.NewTools(ffmpeg, ffprobe)

	meta := metadata.New(metadata.Options{
		Store:    db,
		Settings: cfg,
		Dir:      imageDir,
		Version:  version,
		Logger:   log,
	})
	meta.Start()
	defer meta.Close()

	lib := library.New(library.Options{
		Store:    db,
		Engine:   eng,
		Metadata: meta,
		ThumbDir: thumbDir,
		Settings: cfg,
		Tools:    tools,
		MediaDir: mediaDir,
		Offline:  offline,
		Logger:   log,
	})
	defer lib.Close()

	conv, err := convert.New(convert.Options{
		Tools:    tools,
		Source:   lib,
		Dir:      filepath.Join(dataDir, "sessions"),
		Settings: cfg,
		Logger:   log,
	})
	if err != nil {
		return err
	}
	defer conv.Close() // again on the way out; a second Close does nothing

	static, err := fs.Sub(web.Files, "dist")
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	// ffmpeg reads video through our own stream endpoint, over loopback.
	addr := ln.Addr().(*net.TCPAddr)
	host := "127.0.0.1"
	if !addr.IP.IsUnspecified() {
		// Bound to one address only; loopback may not be it.
		host = addr.IP.String()
	}
	lib.SetLoopback("http://" + net.JoinHostPort(host, strconv.Itoa(addr.Port)))

	if err := lib.Start(); err != nil {
		ln.Close()
		return err
	}

	srv := &http.Server{
		Handler: server.New(server.Options{
			Library:   lib,
			Metadata:  meta,
			Converter: conv,
			Static:    static,
			Settings:  cfg,
			Version:   version,
			Logger:    log,
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("phinema listening", "addr", ln.Addr().String(), "data", dataDir,
		"peerPort", peerPort, "seed", seed, "offline", offline, "version", version)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	// Subtitle extraction before the streams close under it: a run whose
	// stream ended would look finished.
	lib.StopSubtitles()
	// Conversions first: their ffmpeg reads hold stream requests open.
	conv.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		// Open video streams never finish on their own; cut them off.
		_ = srv.Close()
	}
	return nil
}
