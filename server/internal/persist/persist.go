// Package persist runs every database write on its own goroutines so a zone
// actor never blocks on Postgres.
//
// Two classes of write, deliberately different:
//
//   - Lossy: character position and HP checkpoints. Dropped under overload,
//     because losing a few seconds of walking is acceptable.
//   - Critical: anything that moves item ownership. Never dropped, and the
//     caller is told the outcome so it can announce the item only after the
//     transaction has committed.
//
// Results are posted back to a channel the zone owns and drains on its tick,
// rather than the zone blocking on a reply. That keeps a slow database from
// stalling every player in the zone.
package persist

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mmo/server/internal/db"
)

// Result is delivered back to the requesting zone.
type Result interface{ isResult() }

// DropResult reports a completed mob-death drop transaction. Token is echoed
// from the request so the zone can correlate it without keeping a map.
type DropResult struct {
	Token  uint64
	Ground db.GroundItem
	Name   string
	Err    error
}

// PickupResult reports a completed pickup attempt. GroundEntity is the zone's
// own entity id for the drop, echoed back untouched.
type PickupResult struct {
	ConnID       uint64
	CharID       int64
	GroundEntity uint32
	GroundID     int64
	Item         db.InventoryItem
	Name         string
	Err          error
}

func (DropResult) isResult()   {}
func (PickupResult) isResult() {}

// ErrOverloaded means the critical queue was full. It surfaces to the player as
// a failed pickup rather than being silently swallowed.
var ErrOverloaded = errors.New("persistence queue is overloaded")

const (
	criticalQueue = 4096
	lossyQueue    = 1024
	jobTimeout    = 15 * time.Second
)

type job func(ctx context.Context)

type Writer struct {
	pool     *pgxpool.Pool
	critical chan job
	lossy    chan job

	// Enqueue failures, for the metrics endpoint. A non-zero criticalDropped is
	// the signal that durability work is being shed and someone should be
	// looking; lossyDropped is expected under load and is only interesting as a
	// trend.
	criticalDropped atomic.Uint64
	lossyDropped    atomic.Uint64
}

func New(pool *pgxpool.Pool) *Writer {
	return &Writer{
		pool:     pool,
		critical: make(chan job, criticalQueue),
		lossy:    make(chan job, lossyQueue),
	}
}

// Start launches the worker pool. Critical workers outnumber lossy ones because
// a player is waiting on every critical job.
func (w *Writer) Start(ctx context.Context, criticalWorkers, lossyWorkers int) {
	for i := 0; i < criticalWorkers; i++ {
		go w.run(ctx, w.critical)
	}
	for i := 0; i < lossyWorkers; i++ {
		go w.run(ctx, w.lossy)
	}
}

func (w *Writer) run(ctx context.Context, queue chan job) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-queue:
			jobCtx, cancel := context.WithTimeout(ctx, jobTimeout)
			j(jobCtx)
			cancel()
		}
	}
}

// deliver posts a result without blocking forever if the zone has stopped.
func deliver(ctx context.Context, reply chan<- Result, r Result) {
	select {
	case reply <- r:
	case <-ctx.Done():
	}
}

// CreateDrop writes the item instance and its ground placement in one
// transaction. The zone must wait for the DropResult before broadcasting: a
// drop players can see is a drop that already survived to disk.
func (w *Writer) CreateDrop(mapID int, x, y float32, vnum, count int, name string,
	ttl time.Duration, token uint64, reply chan<- Result) {

	j := func(ctx context.Context) {
		g, err := db.CreateGroundDrop(ctx, w.pool, mapID, x, y, vnum, count, ttl)
		deliver(ctx, reply, DropResult{Token: token, Ground: g, Name: name, Err: err})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, drop lost", "vnum", vnum, "map", mapID)
		go deliver(context.Background(), reply, DropResult{Token: token, Name: name, Err: ErrOverloaded})
	}
}

// Pickup transfers a ground drop into a character's inventory atomically.
func (w *Writer) Pickup(groundID, charID int64, connID uint64, groundEntity uint32,
	name string, reply chan<- Result) {

	j := func(ctx context.Context) {
		item, err := db.PickupGroundItem(ctx, w.pool, groundID, charID)
		deliver(ctx, reply, PickupResult{
			ConnID: connID, CharID: charID, GroundEntity: groundEntity,
			GroundID: groundID, Item: item, Name: name, Err: err,
		})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, pickup refused", "ground_id", groundID)
		go deliver(context.Background(), reply, PickupResult{
			ConnID: connID, CharID: charID, GroundEntity: groundEntity,
			GroundID: groundID, Err: ErrOverloaded,
		})
	}
}

// RemoveGroundItem deletes an expired drop and the item behind it. There is no
// reply: the zone has already despawned its entity, and nothing a player can see
// depends on the outcome.
//
// It goes on the critical queue because it destroys an item, but losing one is
// survivable in a way a lost pickup is not -- the row simply lies there until
// the next boot sweeps it, and no client ever sees it again.
func (w *Writer) RemoveGroundItem(groundID int64) {
	j := func(ctx context.Context) {
		if err := db.DeleteGroundItem(ctx, w.pool, groundID); err != nil {
			slog.Warn("persist: expired drop not deleted, boot will sweep it",
				"ground_id", groundID, "err", err)
		}
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, expired drop left for the next boot",
			"ground_id", groundID)
	}
}

// SaveCharacter checkpoints position and HP. Deliberately fire-and-forget: it
// is dropped under load rather than delaying anything a player is waiting on.
func (w *Writer) SaveCharacter(charID int64, x, y float32, hp int) {
	j := func(ctx context.Context) {
		if err := db.SaveCharacterState(ctx, w.pool, charID, x, y, hp); err != nil {
			slog.Warn("persist: character checkpoint failed", "char_id", charID, "err", err)
		}
	}
	select {
	case w.lossy <- j:
	default:
		w.lossyDropped.Add(1)
		slog.Debug("persist: lossy queue full, skipping checkpoint", "char_id", charID)
	}
}

// Metrics is a snapshot of the persistence queues. Channel lengths are safe to
// read from any goroutine, so no republishing is needed here.
type Metrics struct {
	CriticalDepth   int    `json:"critical_depth"`
	CriticalCap     int    `json:"critical_cap"`
	CriticalDropped uint64 `json:"critical_dropped"`
	LossyDepth      int    `json:"lossy_depth"`
	LossyCap        int    `json:"lossy_cap"`
	LossyDropped    uint64 `json:"lossy_dropped"`
}

func (w *Writer) Metrics() Metrics {
	return Metrics{
		CriticalDepth:   len(w.critical),
		CriticalCap:     cap(w.critical),
		CriticalDropped: w.criticalDropped.Load(),
		LossyDepth:      len(w.lossy),
		LossyCap:        cap(w.lossy),
		LossyDropped:    w.lossyDropped.Load(),
	}
}

// Flush blocks until both queues have drained or the deadline passes. Used on
// graceful shutdown; correctness never depends on it, since every critical
// write is already committed before its result is announced.
func (w *Writer) Flush(timeout time.Duration) {
	deadline := time.After(timeout)
	for {
		if len(w.critical) == 0 && len(w.lossy) == 0 {
			return
		}
		select {
		case <-deadline:
			slog.Warn("persist: flush timed out", "critical", len(w.critical), "lossy", len(w.lossy))
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}
