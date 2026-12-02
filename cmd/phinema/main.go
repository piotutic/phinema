// Command phinema runs the Phinema server: a torrent engine, a media library
// and the web UI.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/piotutic/phinema/internal/engine"
	"github.com/piotutic/phinema/internal/library"
	"github.com/piotutic/phinema/internal/server"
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
	listen := env("PHINEMA_LISTEN", ":8080")
	dataDir := env("PHINEMA_DATA", "data")
	peerPort, err := strconv.Atoi(env("PHINEMA_PEER_PORT", "42069"))
	if err != nil {
		return errors.New("PHINEMA_PEER_PORT must be a number")
	}
	cacheLimitGB, err := strconv.ParseFloat(env("PHINEMA_CACHE_LIMIT_GB", "20"), 64)
	if err != nil || cacheLimitGB <= 0 {
		return errors.New("PHINEMA_CACHE_LIMIT_GB must be a positive number")
	}
	seed := env("PHINEMA_SEED", "true") != "false"
	// Development aid: no DHT, trackers or port forwarding, loopback only.
	offline := os.Getenv("PHINEMA_OFFLINE") == "true"
	var allowedHosts []string
	if v := os.Getenv("PHINEMA_ALLOWED_HOSTS"); v != "" {
		allowedHosts = strings.Split(v, ",")
	}

	cacheDir := filepath.Join(dataDir, "cache")
	dbDir := filepath.Join(dataDir, "db")
	thumbDir := filepath.Join(dbDir, "thumbs")
	for _, dir := range []string{cacheDir, thumbDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	db, err := store.Open(filepath.Join(dbDir, "phinema.db"))
	if err != nil {
		return err
	}
	defer db.Close()

	eng, err := engine.New(engine.Config{
		DataDir:    cacheDir,
		StateDir:   dbDir,
		ListenPort: peerPort,
		Seed:       seed,
		Offline:    offline,
	})
	if err != nil {
		return err
	}
	defer eng.Close()

	ffmpeg, _ := exec.LookPath("ffmpeg")
	if ffmpeg == "" {
		log.Warn("ffmpeg not found; thumbnails are disabled")
	}

	lib := library.New(library.Options{
		Store:             db,
		Engine:            eng,
		ThumbDir:          thumbDir,
		DefaultCacheLimit: int64(cacheLimitGB * (1 << 30)),
		FFmpeg:            ffmpeg,
		Offline:           offline,
		Logger:            log,
	})
	defer lib.Close()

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
			Library:      lib,
			Static:       static,
			AllowedHosts: allowedHosts,
			Version:      version,
			Logger:       log,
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
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		// Open video streams never finish on their own; cut them off.
		_ = srv.Close()
	}
	return nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
