package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"mmo/server/internal/cache"
	"mmo/server/internal/config"
	"mmo/server/internal/db"
	"mmo/server/internal/game"
	"mmo/server/internal/gamedata"
	"mmo/server/internal/metrics"
	inet "mmo/server/internal/net"
)

func main() {
	readyFile := flag.String("ready-file", "", "write the listen address here once accepting connections")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		fatal("config", err)
	}
	setupLogging(cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DBURL)
	if err != nil {
		fatal("postgres", err)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		fatal("migrate", err)
	}

	rdb, err := cache.Open(ctx, cfg.RedisAddr)
	if err != nil {
		fatal("redis", err)
	}
	defer rdb.Close()

	data, err := gamedata.NewStore(filepath.Join(cfg.DataDir, "protos"))
	if err != nil {
		fatal("game data", err)
	}

	handler := game.NewServer(ctx, pool, rdb, data, nil, 1,
		cfg.LoginMaxFailures, cfg.LoginFailureWindow)
	handler.SetMode(game.ModeAuth)

	tlsCfg, selfSigned, err := inet.TLSConfig(cfg.TLSCert, cfg.TLSKey)
	if err != nil {
		fatal("tls", err)
	}
	if selfSigned {
		slog.Warn("using self-signed TLS certificate for authserver")
	}

	srv, err := inet.Listen(cfg.ListenAddr, handler, tlsCfg)
	if err != nil {
		fatal("listen", err)
	}
	slog.Info("authserver listening", "addr", srv.Addr(), "tls", true)

	metrics.Publish("net", func() any { return inet.Snapshot() })
	metrics.Publish("session", func() any { return handler.Metrics() })
	go metrics.Serve(ctx, cfg.MetricsAddr)

	if *readyFile != "" {
		if err := os.WriteFile(*readyFile, []byte(srv.Addr()), 0o644); err != nil {
			fatal("write ready file", err)
		}
	}

	if err := srv.Serve(ctx); err != nil {
		slog.Error("serve", "err", err)
	}
	slog.Info("authserver stopped")
}

func setupLogging(level string) {
	var lv slog.Level
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lv})))
}

func fatal(what string, err error) {
	slog.Error(what, "err", err)
	os.Exit(1)
}
