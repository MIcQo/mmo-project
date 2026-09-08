// Package persist runs every database write on its own goroutines so a zone
// actor never blocks on Postgres.
//
// Two classes of write, deliberately different:
//
//   - Lossy: character position and vitals checkpoints. Dropped under overload,
//     because losing a few seconds of walking is acceptable.
//   - Critical: anything that moves item ownership, and every progression
//     write (level, exp, status points). Never dropped. Item writes tell the
//     caller the outcome so it can announce the item only after the
//     transaction has committed; progression writes carry a version so the
//     database can discard a superseded one, and need no reply.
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
	IsGold       bool
	NewGold      int64
	Name         string
	Err          error
}

// ProgressResult reports a progression snapshot that did not land: a database
// error, or a version the row had already moved past. Snapshots that applied
// send nothing -- the zone has no decision to make about them, and the common
// case stays free of reply traffic.
type ProgressResult struct {
	CharID int64
	// Version is what the refused snapshot carried, so the zone can tell a
	// stale report from one about its latest write.
	Version int64
	// RowVersion is what the row holds, when the refusal was a version check
	// rather than an error; the zone climbs past it and writes again.
	RowVersion int64
	Err        error
}

type MoveResult struct {
	ConnID    uint64
	CharID    int64
	SrcWindow int
	SrcSlot   int
	DstWindow int
	DstSlot   int
	Err       error
}

type ShopBuyResult struct {
	ConnID     uint64
	CharID     int64
	Item       db.InventoryItem
	RemainGold int64
	Err        error
}

type ShopSellResult struct {
	ConnID  uint64
	CharID  int64
	Window  int
	Slot    int
	Count   int
	NewGold int64
	Err     error
}

type RefineResult struct {
	ConnID  uint64
	CharID  int64
	Slot    int
	Outcome db.RefineResultOutcome
	Err     error
}

type SocketResult struct {
	ConnID     uint64
	CharID     int64
	StoneSlot  int
	TargetSlot int
	Outcome    db.SocketStoneOutcome
	Err        error
}

type AllocSkillPointResult struct {
	ConnID       uint64
	CharID       int64
	SkillVnum    int
	NewLevel     int
	NewMastery   int
	RemainPoints int
	Err          error
}

type SetJobResult struct {
	ConnID     uint64
	CharID     int64
	Job        int
	SkillVnums []int
	Err        error
}

type SaveSkillResult struct {
	ConnID    uint64
	CharID    int64
	SkillVnum int
	Level     int
	Mastery   int
	BooksRead int
	Err       error
}

type CompleteQuestResult struct {
	ConnID         uint64
	CharID         int64
	QuestID        int
	ConsumVnum     int
	ConsumeCount   int
	RewardExp      int64
	RewardGold     int64
	RewardItem     *db.InventoryItem
	RewardHorseLvl int
	NewGold        int64
	NewHorseLevel  int
	Err            error
}

func (DropResult) isResult()            {}
func (PickupResult) isResult()          {}
func (ProgressResult) isResult()        {}
func (MoveResult) isResult()            {}
func (ShopBuyResult) isResult()         {}
func (ShopSellResult) isResult()        {}
func (RefineResult) isResult()          {}
func (SocketResult) isResult()          {}
func (AllocSkillPointResult) isResult() {}
func (SetJobResult) isResult()          {}
func (SaveSkillResult) isResult()       {}
func (CompleteQuestResult) isResult()   {}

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

	// inFlight counts jobs a worker has taken off a queue and not finished, so
	// Flush can wait for the last write to commit rather than merely dequeue.
	inFlight atomic.Int64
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
			w.inFlight.Add(1)
			jobCtx, cancel := context.WithTimeout(ctx, jobTimeout)
			j(jobCtx)
			cancel()
			w.inFlight.Add(-1)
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
func (w *Writer) CreateDrop(p db.GroundDropParams, name string, token uint64, reply chan<- Result) {
	j := func(ctx context.Context) {
		g, err := db.CreateGroundDrop(ctx, w.pool, p)
		deliver(ctx, reply, DropResult{Token: token, Ground: g, Name: name, Err: err})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, drop lost", "vnum", p.Vnum, "map", p.MapID)
		go deliver(context.Background(), reply, DropResult{Token: token, Name: name, Err: ErrOverloaded})
	}
}

// Pickup transfers a ground drop into a character's inventory atomically.
// stackable comes from the caller because it is content, and this package does
// not read content; see db.PickupGroundItem.
func (w *Writer) Pickup(groundID, charID int64, connID uint64, groundEntity uint32,
	name string, targetSlot int, stackable bool, reply chan<- Result) {

	j := func(ctx context.Context) {
		res, err := db.PickupGroundItem(ctx, w.pool, groundID, charID, targetSlot, stackable)
		deliver(ctx, reply, PickupResult{
			ConnID: connID, CharID: charID, GroundEntity: groundEntity,
			GroundID: groundID, Item: res.Item, IsGold: res.IsGold,
			NewGold: res.NewGold, Name: name, Err: err,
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

// MoveItem atomically updates item instance window/slot.
func (w *Writer) MoveItem(charID int64, connID uint64,
	srcWindow, srcSlot, dstWindow, dstSlot int, reply chan<- Result) {

	j := func(ctx context.Context) {
		err := db.MoveItem(ctx, w.pool, charID, srcWindow, srcSlot, dstWindow, dstSlot)
		deliver(ctx, reply, MoveResult{
			ConnID: connID, CharID: charID,
			SrcWindow: srcWindow, SrcSlot: srcSlot,
			DstWindow: dstWindow, DstSlot: dstSlot,
			Err: err,
		})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, move refused", "char_id", charID)
		go deliver(context.Background(), reply, MoveResult{
			ConnID: connID, CharID: charID,
			SrcWindow: srcWindow, SrcSlot: srcSlot,
			DstWindow: dstWindow, DstSlot: dstSlot,
			Err: ErrOverloaded,
		})
	}
}

// ShopBuy atomically inserts the bought item and charges character gold.
func (w *Writer) ShopBuy(charID int64, connID uint64,
	vnum, count int, cost int64, targetSlot int, reply chan<- Result) {

	j := func(ctx context.Context) {
		item, remainGold, err := db.ShopBuyItem(ctx, w.pool, charID, vnum, count, int(cost), targetSlot)
		deliver(ctx, reply, ShopBuyResult{
			ConnID: connID, CharID: charID,
			Item: item, RemainGold: remainGold, Err: err,
		})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, shop buy refused", "char_id", charID)
		go deliver(context.Background(), reply, ShopBuyResult{
			ConnID: connID, CharID: charID, Err: ErrOverloaded,
		})
	}
}

// ShopSell atomically deletes/decrements the item and credits character gold.
func (w *Writer) ShopSell(charID int64, connID uint64,
	window, slot, count int, goldGained int64, reply chan<- Result) {

	j := func(ctx context.Context) {
		newGold, err := db.ShopSellItem(ctx, w.pool, charID, window, slot, count, int(goldGained))
		deliver(ctx, reply, ShopSellResult{
			ConnID: connID, CharID: charID,
			Window: window, Slot: slot, Count: count,
			NewGold: newGold, Err: err,
		})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, shop sell refused", "char_id", charID)
		go deliver(context.Background(), reply, ShopSellResult{
			ConnID: connID, CharID: charID,
			Window: window, Slot: slot, Count: count,
			Err: ErrOverloaded,
		})
	}
}

// RefineItem atomically performs item upgrade, material deduction, and gold deduction.
func (w *Writer) RefineItem(charID int64, connID uint64, slot int,
	yangCost int, matVnums, matCounts []int, success bool, failMode int, reply chan<- Result) {

	j := func(ctx context.Context) {
		outcome, err := db.RefineItem(ctx, w.pool, charID, slot, yangCost, matVnums, matCounts, success, failMode)
		deliver(ctx, reply, RefineResult{
			ConnID: connID, CharID: charID, Slot: slot, Outcome: outcome, Err: err,
		})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, refine refused", "char_id", charID)
		go deliver(context.Background(), reply, RefineResult{
			ConnID: connID, CharID: charID, Slot: slot, Err: ErrOverloaded,
		})
	}
}

// SocketSpiritStone inserts a spirit stone into an equipment socket.
func (w *Writer) SocketSpiritStone(charID int64, connID uint64,
	stoneSlot, targetSlot int, reply chan<- Result) {

	j := func(ctx context.Context) {
		outcome, err := db.SocketSpiritStone(ctx, w.pool, charID, stoneSlot, targetSlot)
		deliver(ctx, reply, SocketResult{
			ConnID:     connID,
			CharID:     charID,
			StoneSlot:  stoneSlot,
			TargetSlot: targetSlot,
			Outcome:    outcome,
			Err:        err,
		})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, socket stone refused", "char_id", charID)
		go deliver(context.Background(), reply, SocketResult{
			ConnID:     connID,
			CharID:     charID,
			StoneSlot:  stoneSlot,
			TargetSlot: targetSlot,
			Err:        ErrOverloaded,
		})
	}
}

// AllocSkillPoint deducts 1 skill point and upgrades skill level atomically.
func (w *Writer) AllocSkillPoint(charID int64, connID uint64,
	skillVnum, newLevel, newMastery int, reply chan<- Result) {

	j := func(ctx context.Context) {
		remain, err := db.AllocSkillPoint(ctx, w.pool, charID, skillVnum, newLevel, newMastery)
		deliver(ctx, reply, AllocSkillPointResult{
			ConnID:       connID,
			CharID:       charID,
			SkillVnum:    skillVnum,
			NewLevel:     newLevel,
			NewMastery:   newMastery,
			RemainPoints: remain,
			Err:          err,
		})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, alloc skill point refused", "char_id", charID)
		go deliver(context.Background(), reply, AllocSkillPointResult{
			ConnID:    connID,
			CharID:    charID,
			SkillVnum: skillVnum,
			Err:       ErrOverloaded,
		})
	}
}

// SetCharacterJob chooses the player's class specialization and initializes tree skills.
func (w *Writer) SetCharacterJob(charID int64, connID uint64,
	job int, skillVnums []int, reply chan<- Result) {

	j := func(ctx context.Context) {
		err := db.SetCharacterJob(ctx, w.pool, charID, job, skillVnums)
		deliver(ctx, reply, SetJobResult{
			ConnID:     connID,
			CharID:     charID,
			Job:        job,
			SkillVnums: skillVnums,
			Err:        err,
		})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, set job refused", "char_id", charID)
		go deliver(context.Background(), reply, SetJobResult{
			ConnID: connID,
			CharID: charID,
			Job:    job,
			Err:    ErrOverloaded,
		})
	}
}

// SaveSkill saves a character's skill level, mastery, and books read.
func (w *Writer) SaveSkill(charID int64, connID uint64,
	skillVnum, level, mastery, booksRead int, reply chan<- Result) {

	j := func(ctx context.Context) {
		err := db.SaveCharacterSkill(ctx, w.pool, charID, skillVnum, level, mastery, booksRead)
		if reply != nil {
			deliver(ctx, reply, SaveSkillResult{
				ConnID:    connID,
				CharID:    charID,
				SkillVnum: skillVnum,
				Level:     level,
				Mastery:   mastery,
				BooksRead: booksRead,
				Err:       err,
			})
		}
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, save skill refused", "char_id", charID)
		if reply != nil {
			go deliver(context.Background(), reply, SaveSkillResult{
				ConnID:    connID,
				CharID:    charID,
				SkillVnum: skillVnum,
				Level:     level,
				Mastery:   mastery,
				BooksRead: booksRead,
				Err:       ErrOverloaded,
			})
		}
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

// SaveCharacter checkpoints position, vitals and within-level exp.
// Deliberately fire-and-forget: it is dropped under load rather than delaying
// anything a player is waiting on. It never writes level; see
// db.SaveCharacterState for how a stale checkpoint is kept harmless.
func (w *Writer) SaveCharacter(s db.CharacterState) {
	j := func(ctx context.Context) {
		if err := db.SaveCharacterState(ctx, w.pool, s); err != nil {
			slog.Warn("persist: character checkpoint failed", "char_id", s.CharID, "err", err)
		}
	}
	select {
	case w.lossy <- j:
	default:
		w.lossyDropped.Add(1)
		slog.Debug("persist: lossy queue full, skipping checkpoint", "char_id", s.CharID)
	}
}

// SaveCharacterProgress writes a full progression snapshot on the critical
// queue: a level may not be lossy the way a position is. The zone applied the
// change before enqueuing, and the version on the snapshot lets Postgres
// discard one that a newer write has overtaken. A snapshot that lands sends
// nothing back; one that does not -- an error, or a row already past this
// version -- is reported through reply so the zone can retry rather than log
// and forget.
//
// It reports false when the queue was full and the snapshot was not enqueued,
// so the zone can mark the character dirty and try again at its next
// checkpoint instead of losing the level silently.
func (w *Writer) SaveCharacterProgress(p db.CharacterProgress, reply chan<- Result) bool {
	j := func(ctx context.Context) {
		applied, rowVersion, err := db.SaveCharacterProgress(ctx, w.pool, p)
		if err != nil {
			slog.Warn("persist: progress write failed", "char_id", p.CharID, "version", p.Version, "err", err)
			deliver(ctx, reply, ProgressResult{CharID: p.CharID, Version: p.Version, Err: err})
			return
		}
		if !applied {
			slog.Debug("persist: progress write refused by version", "char_id", p.CharID,
				"version", p.Version, "row_version", rowVersion)
			deliver(ctx, reply, ProgressResult{CharID: p.CharID, Version: p.Version, RowVersion: rowVersion})
		}
	}
	select {
	case w.critical <- j:
		return true
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, progress write deferred", "char_id", p.CharID, "version", p.Version)
		return false
	}
}

// SaveCharacterQuest persists quest progress/state on the critical queue.
func (w *Writer) SaveCharacterQuest(charID int64, questID, state, progress int) {
	j := func(ctx context.Context) {
		if err := db.SaveCharacterQuest(ctx, w.pool, charID, questID, state, progress); err != nil {
			slog.Warn("persist: save character quest failed", "char_id", charID, "quest_id", questID, "err", err)
		}
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, quest write lost", "char_id", charID, "quest_id", questID)
	}
}

// SetCharacterHorseLevel updates a character's horse level on the critical queue.
func (w *Writer) SetCharacterHorseLevel(charID int64, level int) {
	j := func(ctx context.Context) {
		if err := db.SetCharacterHorseLevel(ctx, w.pool, charID, level); err != nil {
			slog.Warn("persist: set character horse level failed", "char_id", charID, "horse_level", level, "err", err)
		}
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, horse level write lost", "char_id", charID)
	}
}

// CompleteQuest executes the atomic quest completion transaction.
func (w *Writer) CompleteQuest(connID uint64, charID int64, questID int,
	consumeVnum, consumeCount int,
	rewardExp, rewardGold int64,
	rewardHorseLevel int,
	rewardItemVnum, rewardItemCount, targetSlot int,
	reply chan<- Result) {

	j := func(ctx context.Context) {
		item, newGold, newHorseLvl, err := db.CompleteQuest(ctx, w.pool, charID, questID,
			consumeVnum, consumeCount, rewardGold, rewardHorseLevel,
			rewardItemVnum, rewardItemCount, targetSlot)
		deliver(ctx, reply, CompleteQuestResult{
			ConnID:         connID,
			CharID:         charID,
			QuestID:        questID,
			ConsumVnum:     consumeVnum,
			ConsumeCount:   consumeCount,
			RewardExp:      rewardExp,
			RewardGold:     rewardGold,
			RewardItem:     item,
			RewardHorseLvl: rewardHorseLevel,
			NewGold:        newGold,
			NewHorseLevel:  newHorseLvl,
			Err:            err,
		})
	}
	select {
	case w.critical <- j:
	default:
		w.criticalDropped.Add(1)
		slog.Error("persist: critical queue full, quest complete lost", "char_id", charID, "quest_id", questID)
		go deliver(context.Background(), reply, CompleteQuestResult{
			ConnID:  connID,
			CharID:  charID,
			QuestID: questID,
			Err:     ErrOverloaded,
		})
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

// Flush blocks until both queues have drained and every job taken off them
// has finished, or the deadline passes. Used on graceful shutdown. Item
// durability never depends on it, since every item write is committed before
// its result is announced; the zone's final progression snapshots do, which is
// why the caller keeps the workers alive until this returns.
func (w *Writer) Flush(timeout time.Duration) {
	deadline := time.After(timeout)
	for {
		if len(w.critical) == 0 && len(w.lossy) == 0 && w.inFlight.Load() == 0 {
			return
		}
		select {
		case <-deadline:
			slog.Warn("persist: flush timed out", "critical", len(w.critical), "lossy", len(w.lossy),
				"in_flight", w.inFlight.Load())
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}
