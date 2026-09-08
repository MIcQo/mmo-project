package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"mmo/server/internal/admin"
	"mmo/server/internal/cache"
	"mmo/server/internal/config"
	"mmo/server/internal/db"
	"mmo/server/internal/game"
	"mmo/server/internal/gamedata"
	"mmo/server/internal/metrics"
	inet "mmo/server/internal/net"
	"mmo/server/internal/persist"
	"mmo/server/internal/world"
)

const (
	// DefaultMapID is the only map in the MVP.
	DefaultMapID = 1

	// zoneCapacity bounds the entity slab: players, mobs and ground drops all
	// come out of it. Preallocated so the tick path never grows the heap.
	zoneCapacity = 8192

	criticalWorkers = 8
	lossyWorkers    = 2
)

func main() {
	migrateOnly := flag.Bool("migrate-only", false, "apply database migrations and exit")
	mode := flag.String("mode", "all", "server mode: 'all' (unified auth+game), 'game' (game shard), 'auth' (auth service)")
	// readyFile lets a supervising process (the e2e harness) wait for a real
	// listening socket instead of sleeping and hoping.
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
	slog.Info("migrations applied")
	if *migrateOnly {
		return
	}

	rdb, err := cache.Open(ctx, cfg.RedisAddr)
	if err != nil {
		fatal("redis", err)
	}
	defer rdb.Close()
	// Anyone Redis still lists as online is a leftover from a previous process;
	// nobody can be connected to this one yet.
	if err := rdb.ClearOnline(ctx); err != nil {
		slog.Warn("clear online set", "err", err)
	}

	data, err := gamedata.NewStore(filepath.Join(cfg.DataDir, "protos"))
	if err != nil {
		fatal("game data", err)
	}
	set := data.Current()
	slog.Info("game data loaded",
		"items", len(set.Items), "mobs", len(set.Mobs),
		"drop_tables", len(set.DropTables), "spawns", len(set.Spawns))
	go watchReloads(ctx, data)

	// The persistence workers outlive the signal context on purpose. The zone
	// writes its final progression snapshots from its own shutdown, which runs
	// *after* the signal arrives; workers cancelled by that same signal would
	// refuse every one of them with context.Canceled. They stop only once the
	// zone has finished and the queues have drained, at the bottom of main.
	writerCtx, stopWriter := context.WithCancel(context.Background())
	defer stopWriter()
	writer := persist.New(pool)
	writer.Start(writerCtx, criticalWorkers, lossyWorkers)

	var zones *world.Registry
	var zoneDone <-chan struct{}

	if *mode != "auth" {
		// Every map content names, loaded and validated together. The set of zones
		// comes from spawns.yaml and warps.yaml rather than from a list here, so
		// adding a field map is a content change.
		z, err := world.LoadRegistry(cfg.DataDir, data, writer, pool,
			cfg.TickInterval(), zoneCapacity, cfg.GroundItemTTL)
		if err != nil {
			fatal("zones", err)
		}
		if !z.Has(DefaultMapID) {
			fatal("zones", fmt.Errorf("the default map %d is not among %v", DefaultMapID, z.IDs()))
		}
		// Boot restores persisted ground drops and spawns mobs on every map *before*
		// any tick loop starts, so no map is reachable half-loaded.
		if err := z.Boot(ctx); err != nil {
			fatal("zone boot", err)
		}
		zones = z
		zoneDone = zones.Run(ctx)
	}

	handler := game.NewServer(ctx, pool, rdb, data, zones, DefaultMapID,
		cfg.LoginMaxFailures, cfg.LoginFailureWindow)
	handler.SetMode(game.ServerMode(*mode))

	tlsCfg, selfSigned, err := inet.TLSConfig(cfg.TLSCert, cfg.TLSKey)
	if err != nil {
		fatal("tls", err)
	}
	if selfSigned {
		slog.Warn("no MMO_TLS_CERT configured, using a self-signed certificate; " +
			"clients must skip verification and this must not ship")
	}

	srv, err := inet.Listen(cfg.ListenAddr, handler, tlsCfg)
	if err != nil {
		fatal("listen", err)
	}
	slog.Info("gameserver listening", "addr", srv.Addr(), "tick_hz", cfg.TickHz, "tls", true)

	metrics.Publish("net", func() any { return inet.Snapshot() })
	metrics.Publish("session", func() any { return handler.Metrics() })
	metrics.Publish("persist", func() any { return writer.Metrics() })
	if zones != nil {
		metrics.Publish("zones", func() any {
			ids := zones.IDs()
			out := make([]world.Metrics, 0, len(ids))
			for _, id := range ids {
				out = append(out, zones.Get(id).Metrics())
			}
			return out
		})
	}
	go metrics.Serve(ctx, cfg.MetricsAddr)

	if cfg.AdminAddr != "" {
		adminSrv := admin.NewServer(ctx, handler, cfg.AdminAddr, cfg.AdminUser, cfg.AdminPass)
		if _, err := adminSrv.Start(); err != nil {
			slog.Warn("admin server failed to start", "err", err)
		}
	}

	if *readyFile != "" {
		if err := os.WriteFile(*readyFile, []byte(srv.Addr()), 0o644); err != nil {
			fatal("write ready file", err)
		}
	}

	if err := srv.Serve(ctx); err != nil {
		slog.Error("serve", "err", err)
	}

	// Every zone's shutdown enqueues a progression snapshot for everyone still
	// in the world. Wait for it, then let the workers drain before they are
	// stopped. Item writes never depend on this -- each was committed before it
	// was announced -- but exp gained since the last level-up and the last few
	// seconds of position do.
	if zoneDone != nil {
		select {
		case <-zoneDone:
		case <-time.After(15 * time.Second):
			slog.Warn("zones did not all stop in time; final snapshots may be missing")
		}
	}
	writer.Flush(15 * time.Second)
	stopWriter()
	slog.Info("gameserver stopped")
}

// watchReloads swaps in new content on SIGHUP. A parse error leaves the running
// set untouched.
func watchReloads(ctx context.Context, data *gamedata.Store) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	for {
		select {
		case <-ctx.Done():
			return
		case <-hup:
			if err := data.Reload(); err != nil {
				slog.Error("content reload failed, keeping previous set", "err", err)
				continue
			}
			set := data.Current()
			slog.Info("content reloaded", "items", len(set.Items), "mobs", len(set.Mobs))
		}
	}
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
