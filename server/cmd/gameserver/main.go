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

	coll, err := world.LoadCollisionMap(filepath.Join(cfg.DataDir, "maps", "map01.grid"))
	if err != nil {
		fatal("collision map (run `make seed` to generate it)", err)
	}
	slog.Info("map loaded",
		"map", coll.MapID, "tiles", fmt.Sprintf("%dx%d", coll.Width, coll.Height),
		"spawn", fmt.Sprintf("%.0f,%.0f", coll.SpawnX, coll.SpawnY))

	zone := world.NewZone(DefaultMapID, coll, data, writer, pool, cfg.TickInterval(), zoneCapacity,
		cfg.GroundItemTTL)
	// Boot restores persisted ground drops and spawns mobs *before* the tick
	// loop starts, so the world is complete the moment the first client can
	// connect.
	if err := zone.Boot(ctx); err != nil {
		fatal("zone boot", err)
	}
	zones := map[int]*world.Zone{DefaultMapID: zone}
	zoneDone := make(chan struct{})
	go func() {
		zone.Run(ctx)
		close(zoneDone)
	}()

	handler := game.NewServer(ctx, pool, rdb, data, zones, DefaultMapID,
		cfg.LoginMaxFailures, cfg.LoginFailureWindow)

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
	metrics.Publish("zones", func() any {
		out := make([]world.Metrics, 0, len(zones))
		for _, z := range zones {
			out = append(out, z.Metrics())
		}
		return out
	})
	go metrics.Serve(ctx, cfg.MetricsAddr)

	if *readyFile != "" {
		if err := os.WriteFile(*readyFile, []byte(srv.Addr()), 0o644); err != nil {
			fatal("write ready file", err)
		}
	}

	if err := srv.Serve(ctx); err != nil {
		slog.Error("serve", "err", err)
	}

	// The zone's shutdown enqueues a progression snapshot for everyone still in
	// the world. Wait for it, then let the workers drain before they are
	// stopped. Item writes never depend on this -- each was committed before it
	// was announced -- but exp gained since the last level-up and the last few
	// seconds of position do.
	select {
	case <-zoneDone:
	case <-time.After(5 * time.Second):
		slog.Warn("zone did not stop in time; final snapshots may be missing")
	}
	writer.Flush(5 * time.Second)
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
