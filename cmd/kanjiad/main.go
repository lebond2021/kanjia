// Command kanjiad is the kanjia NVR daemon: it owns the SQLite store, the HTTP
// API/frontend and (from M1) the camera hub, recorder and event pipeline.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"kanjia/internal/auth"
	"kanjia/internal/config"
	"kanjia/internal/httpapi"
	"kanjia/internal/logs"
	"kanjia/internal/restore"
	"kanjia/internal/rtspserver"
	"kanjia/internal/runtime"
	"kanjia/internal/store"
	"kanjia/internal/version"
)

func main() {
	cfgPath := flag.String("config", "", "path to config.yaml (default: $KANJIA_CONFIG, then <data>/config.yaml)")
	printVer := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *printVer {
		fmt.Println(version.String())
		return
	}
	os.Exit(run(*cfgPath))
}

func run(cfgPath string) int {
	path := resolveConfigPath(cfgPath)
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "kanjiad: %v\n", err)
		return 1
	}
	if err := cfg.EnsureDirs(); err != nil {
		fmt.Fprintf(os.Stderr, "kanjiad: %v\n", err)
		return 1
	}

	log, logSink := newLogger(cfg)
	defer logSink.Close()
	slog.SetDefault(log)
	log.Info("starting", "version", version.String(), "config", path, "data_dir", cfg.DataDir)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := cfg.Save(path); err != nil {
			log.Warn("cannot write default config", "path", path, "err", err)
		} else {
			log.Info("wrote default config", "path", path)
		}
	}

	// A restore staged through the API is applied here, before SQLite opens:
	// swapping a database under live writers is how you corrupt one.
	if applied, err := restore.Apply(cfg.DataDir, path, cfg.DBPath(), log); err != nil {
		log.Error("apply pending restore", "err", err)
		return 1
	} else if applied {
		if c, err := config.Load(path); err == nil {
			cfg = c
		}
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		log.Error("open store", "err", err)
		return 1
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ash := auth.New(st, log)
	initialFile := filepath.Join(cfg.DataDir, "initial-admin.txt")
	if user, pass, created, err := ash.Bootstrap(ctx, initialFile); err != nil {
		log.Error("bootstrap", "err", err)
		return 1
	} else if created {
		log.Warn("first administrator created", "username", user, "password", pass, "also_written_to", initialFile)
	}

	rt := runtime.New(cfg, st, log)
	if err := rt.Start(ctx); err != nil {
		log.Error("runtime start", "err", err)
		return 1
	}
	defer rt.Stop()

	var rtsp *rtspserver.Server
	if cfg.RTSP.Enabled {
		rtsp = rtspserver.New(rtspserver.Options{
			Addr:     cfg.RTSP.Addr,
			Username: cfg.RTSP.Username,
			Password: cfg.RTSP.Password,
			Logger:   log,
			Open:     rt.OpenLens,
		})
		if err := rtsp.Start(); err != nil {
			log.Warn("rtsp server disabled", "err", err)
			rtsp = nil
		} else {
			defer rtsp.Close()
		}
	}

	handler := httpapi.New(httpapi.Deps{
		Cfg:     cfg,
		CfgPath: cfgPath,
		Store:   st,
		Auth:    ash,
		Log:     log,
		Logs:    logSink,
		Started: time.Now(),
		Live:    rt,
	})

	// Long-lived responses (MSE live, HLS, transcoded playback) never finish on
	// their own, so Shutdown would block until its deadline. They all derive
	// from this context, which is cancelled before Shutdown starts.
	streamCtx, stopStreams := context.WithCancel(context.Background())
	defer stopStreams()

	srv := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return streamCtx },
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("http listening", "addr", cfg.HTTP.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()

	select {
	case err := <-errc:
		log.Error("http server", "err", err)
		return 1
	case <-ctx.Done():
		log.Info("shutting down")
	}

	// Cut the long-lived streams first so Shutdown has nothing to wait for.
	stopStreams()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Warn("graceful shutdown", "err", err)
	}
	return 0
}

// resolveConfigPath picks the config file: explicit flag, $KANJIA_CONFIG, the
// fnOS data root if it exists, else ./config.yaml.
func resolveConfigPath(flagPath string) string {
	if flagPath != "" {
		return flagPath
	}
	if v := os.Getenv("KANJIA_CONFIG"); v != "" {
		return v
	}
	if st, err := os.Stat("/vol5/1000/kanjia"); err == nil && st.IsDir() {
		return "/vol5/1000/kanjia/config.yaml"
	}
	return "config.yaml"
}

func newLogger(cfg config.Config) (*slog.Logger, *logs.Sink) {
	var lvl slog.Level
	switch cfg.Log.Level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	var base slog.Handler
	if cfg.Log.Format == "json" {
		base = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		base = slog.NewTextHandler(os.Stdout, opts)
	}

	// Stdout stays the primary sink: `docker logs` is how the box is watched.
	// The file is the copy that survives a container rebuild, and the ring is
	// what the UI reads without shell access.
	dir := ""
	if cfg.Log.File {
		dir = filepath.Join(cfg.DataDir, "logs")
	}
	sink, err := logs.New(logs.Options{
		Dir:      dir,
		KeepDays: cfg.Log.KeepDays,
		Buffer:   cfg.Log.Buffer,
	})
	log := slog.New(logs.NewHandler(base, sink))
	if err != nil {
		log.Warn("log file disabled", "dir", dir, "err", err)
	}
	return log, sink
}
