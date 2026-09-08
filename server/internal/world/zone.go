package world

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mmo/server/internal/anticheat"
	"mmo/server/internal/db"
	"mmo/server/internal/gamedata"
	inet "mmo/server/internal/net"
	"mmo/server/internal/persist"
	"mmo/server/internal/protocol"
)

// Tuning constants for the MVP. Player attack, defence and maximum HP are not
// here: they are derived from level, status points and the equipped weapon in
// stats.go. Attack speed and move speed are still flat because DX and mounts
// are later phases; mob stats come from mobs.yaml.
const (
	PlayerMoveSpeed = 5.0 // world units per second

	// MoveBudgetSeconds is how much travel a player may bank while idle.
	// Movement is validated against this budget rather than against the elapsed
	// time of a single packet: a tick drains several queued moves at once, and
	// per-packet timing would reject the later ones as zero-elapsed teleports.
	MoveBudgetSeconds = 0.5

	// MaxMovesPerTick rate-limits movement packets so a client cannot spend the
	// whole budget in one burst of tiny hops.
	MaxMovesPerTick = 8

	// PlayerAttackRange is the reach of a melee swing. It doubles as the ceiling
	// on a mob's attack_range: a mob that can hit from further than a player can
	// reach cannot be fought, only endured. TestNoMobOutreachesThePlayer pins it.
	PlayerAttackRange    = 2.5
	PlayerAttackCooldown = 800 * time.Millisecond

	// PickupRange has to cover a whole scattered pile from wherever the killing
	// blow was struck, not just from the body: a stack lands up to
	// DropScatterRadius from the corpse and the killer stands up to
	// PlayerAttackRange from it. With 2.5 + 0.9 the far side of a pile is 3.4
	// away, so a 3.0 reach left part of a kill's own loot permanently
	// uncollectable -- it read as an item that refuses to be picked up.
	// TestAKillNeverScattersLootOutOfItsKillersReach pins the relationship.
	PickupRange = 3.5

	// CheckpointInterval is how often a player's position is written back.
	// This write is allowed to be lossy; item ownership writes are not.
	CheckpointInterval = 30 * time.Second

	inboundQueue = 4096
	replyQueue   = 4096

	maxSpawnPlacementTries = 32
)

// ---------------------------------------------------------------- commands

// Cmd is a message from a connection's read goroutine into the zone actor.
// Every mutation of entity state happens on the zone goroutine as a result of
// one of these, which is what makes the whole zone lock-free.
type Cmd interface{ isCmd() }

type CmdEnter struct {
	Conn    *inet.Conn
	Char    db.Character
	Inv     []db.InventoryItem
	Skills  []db.CharacterSkill
	Quests  []db.CharacterQuest
	Friends []string
	Blocks  []string
}

type CmdBlockSync struct {
	ConnID      uint64
	BlockedName string
	Add         bool
}

func (CmdBlockSync) isCmd() {}

type CmdLeave struct{ ConnID uint64 }

type CmdMove struct {
	ConnID uint64
	Seq    uint32
	X, Y   float32
	Yaw    float32
	Moving bool
	RecvAt time.Time
}

type CmdAttack struct {
	ConnID   uint64
	TargetID uint32
}

type CmdPickup struct {
	ConnID   uint64
	GroundID uint32
}

type CmdRespawnReq struct {
	ConnID uint64
	Type   uint8
}

// CmdAllocStatPoint spends one status point. Stat is a protocol.StatType value
// and is validated on the zone goroutine, like everything else in a command.
type CmdAllocStatPoint struct {
	ConnID uint64
	Stat   uint8
}

type CmdMoveItem struct {
	ConnID    uint64
	SrcWindow int
	SrcSlot   int
	DstWindow int
	DstSlot   int
}

type CmdUseItem struct {
	ConnID uint64
	Window int
	Slot   int
}

type CmdNpcInteract struct {
	ConnID      uint64
	NpcEntityID uint32
}

type CmdShopBuy struct {
	ConnID      uint64
	NpcEntityID uint32
	ItemVnum    int
	Count       int
}

type CmdShopSell struct {
	ConnID      uint64
	NpcEntityID uint32
	Window      int
	Slot        int
	Count       int
}

type CmdRefineItem struct {
	ConnID     uint64
	Slot       int
	UseScroll  bool
	ScrollVnum uint32
}

type CmdSocketItem struct {
	ConnID     uint64
	StoneSlot  int
	TargetSlot int
}

type CmdSelectJob struct {
	ConnID uint64
	Job    uint8
}

type CmdAllocSkillPoint struct {
	ConnID    uint64
	SkillVnum uint32
}

type CmdSkillUse struct {
	ConnID    uint64
	SkillVnum uint32
	TargetID  uint32
	X         float32
	Y         float32
}

func (CmdEnter) isCmd()           {}
func (CmdLeave) isCmd()           {}
func (CmdMove) isCmd()            {}
func (CmdAttack) isCmd()          {}
func (CmdPickup) isCmd()          {}
func (CmdRespawnReq) isCmd()      {}
func (CmdAllocStatPoint) isCmd()  {}
func (CmdMoveItem) isCmd()        {}
func (CmdUseItem) isCmd()         {}
func (CmdNpcInteract) isCmd()     {}
func (CmdShopBuy) isCmd()         {}
func (CmdShopSell) isCmd()        {}
func (CmdRefineItem) isCmd()      {}
func (CmdSocketItem) isCmd()      {}
func (CmdSelectJob) isCmd()       {}
func (CmdAllocSkillPoint) isCmd() {}
func (CmdSkillUse) isCmd()        {}
func (CmdTeleportSelect) isCmd()  {}
func (CmdChangeChannel) isCmd()   {}
func (CmdEnterInstance) isCmd()   {}

type CmdTeleportSelect struct {
	ConnID         uint64
	NpcEntityID    uint32
	DestinationIdx uint8
}

type CmdChangeChannel struct {
	ConnID        uint64
	TargetChannel int
}

type CmdEnterInstance struct {
	ConnID       uint64
	TargetZoneID int
	SpawnX       float32
	SpawnY       float32
	MinLevel     int
}

// Phase 7: Social commands
type CmdChat struct {
	ConnID  uint64
	Message string
}

type CmdPartySync struct {
	ConnID   uint64
	PartyID  uint64
	LeaderID int64
}

type CmdGuildSync struct {
	ConnID    uint64
	GuildID   int64
	GuildName string
}

type CmdOpenPrivateShop struct {
	ConnID uint64
	Title  string
	Items  []protocol.PrivateShopItem
}

type CmdClosePrivateShop struct {
	ConnID uint64
}

type CmdTradeCheckDistance struct {
	ConnID         uint64
	TargetEntityID uint32
	Callback       func(p1CharID int64, p1EntityID uint32, p1Name string, p1Conn *inet.Conn, p2CharID int64, p2EntityID uint32, p2Name string, p2Conn *inet.Conn, ok bool, reason string)
}

type CmdTradeApply struct {
	ConnID uint64
	Items  []db.InventoryItem
	Gold   int64
}

type CmdCheckGuardianProximity struct {
	ConnID   uint64
	Callback func(ok bool, reason string)
}

func (CmdChat) isCmd()                   {}
func (CmdPartySync) isCmd()              {}
func (CmdGuildSync) isCmd()              {}
func (CmdOpenPrivateShop) isCmd()        {}
func (CmdClosePrivateShop) isCmd()       {}
func (CmdTradeCheckDistance) isCmd()     {}
func (CmdTradeApply) isCmd()             {}
func (CmdCheckGuardianProximity) isCmd() {}

// Phase 8: PvP & Empires
type CmdSetPKMode struct {
	ConnID uint64
	PKMode uint8
}

func (CmdSetPKMode) isCmd() {}

type CmdDuelRequest struct {
	ConnID   uint64
	TargetID uint32
}

func (CmdDuelRequest) isCmd() {}

type CmdDuelResponse struct {
	ConnID      uint64
	RequesterID uint32
	Accept      bool
}

func (CmdDuelResponse) isCmd() {}

// Phase 9: Quests & Horses
type CmdQuestAction struct {
	ConnID  uint64
	QuestID uint32
	Action  uint8
}

func (CmdQuestAction) isCmd() {}

type CmdMountToggle struct {
	ConnID uint64
}

func (CmdMountToggle) isCmd() {}

// ---------------------------------------------------------------- zone

// warpReq is a queued departure. The warp is copied rather than referenced
// because a content reload may swap the set out from under the tick.
type warpReq struct {
	entity        EntityID
	warp          gamedata.Warp
	targetZoneID  int
	targetChannel int
}

type spawnSlot struct {
	spawn     gamedata.Spawn
	mob       EntityID
	respawnAt time.Time
	pending   bool // dead and waiting to respawn
}

// Zone is one map, driven by a single goroutine. Nothing outside that goroutine
// touches entity state; the outside world communicates through In and replies.
type Zone struct {
	ID        int
	ChannelID int
	MapID     int

	IsInstance  bool
	OwnerID     int64
	FallbackMap int
	FallbackX   float32
	FallbackY   float32

	emptySince        time.Time
	teardownRequested bool
	cancel            context.CancelFunc
	onTeardown        func(zoneID int)

	coll *CollisionMap
	grid *Grid

	// The collision grid, deflated and encoded into finished frames once at
	// construction. Frames rather than packets: Conn.Send re-encodes and copies
	// on the *calling* goroutine, which for an arriving player is this one, so
	// handing it packets would put a fresh encode of the whole grid on the zone
	// goroutine at every login. This is the encode-once idiom broadcastToCells
	// already uses. Nil when the grid could not be packed, which is logged at
	// boot and leaves the client on its flat fallback rather than refusing the
	// login.
	mapFrames [][]byte
	slab      *Slab
	data      *gamedata.Store
	wr        *persist.Writer
	pool      *pgxpool.Pool
	rng       *rand.Rand

	// groundTTL is how long a drop lies where it fell. Configurable so the e2e
	// suite can watch one expire without the durability tests, which restart the
	// server twice and walk back to a drop, racing the same clock.
	groundTTL time.Duration

	// in carries client commands and may be dropped when full (the offending
	// client is disconnected). replies carries committed database outcomes and
	// is never dropped: losing one would leave a row in Postgres that no player
	// can see until the next restart.
	in      chan Cmd
	replies chan persist.Result

	byConn  map[uint64]EntityID
	byChar  map[int64]EntityID
	spawns  []spawnSlot
	tickDur time.Duration

	// Tick health. A tick that regularly exceeds its budget means the zone is
	// falling behind and every player in it feels it, so it is reported rather
	// than left to be inferred from lag complaints.
	tickCount   int
	tickSum     time.Duration
	tickMax     time.Duration
	lastStatsAt time.Time

	// The same figures, republished as atomics for the metrics endpoint, which
	// reads them from an HTTP goroutine. recordTick is the only writer and it
	// runs on the zone goroutine, so nothing else here needs to be atomic.
	metTickAvgUs atomic.Int64
	metTickMaxUs atomic.Int64
	metEntities  atomic.Int64
	metPlayers   atomic.Int64

	// Scratch buffers reused every tick so broadcasting allocates nothing.
	cellsA  []int
	cellsB  []int
	idsBuf  []EntityID
	deadBuf []EntityID

	// A metin stone's waves are queued here when the hit lands and applied at the
	// end of the tick, beside expireGroundItems and tickRespawns. applyDamage is
	// reachable from inside slab.Each -- a mob's own swing runs there -- and
	// Slab.Each forbids allocating or freeing a slot from inside the walk. Doing
	// it here instead costs one tick and needs no argument about which callers
	// are safe. Both are reused with [:0], so a settled zone allocates nothing.
	pendingWaves    []waveReq
	pendingDespawns []EntityID
	// Departures, drained at the end of the tick beside the rest of the
	// deferred work: a warp frees a slab slot.
	pendingWarps []warpReq

	// The pads on this map, and where a departure is handed to. warpOut is nil
	// in tests that never warp; drainWarps says so rather than panicking.
	warps   []gamedata.Warp
	warpOut chan<- WarpRequest
}

// waveReq is one rung of a stone's schedule, crossed and waiting to be summoned.
// It carries IDs rather than pointers because a slab slot can be freed and
// reused between the hit and the drain; resolving them again is what makes a
// stale entry harmless.
type waveReq struct {
	metin    EntityID
	attacker EntityID
	wave     gamedata.MetinWave
}

func NewZone(mapID int, coll *CollisionMap, data *gamedata.Store, wr *persist.Writer,
	pool *pgxpool.Pool, tick time.Duration, capacity int, groundTTL time.Duration) *Zone {

	// Pack the grid once, here, rather than per login: it is 262 KB for map01
	// and 150 arriving loadtest clients must not each pay for deflating it, nor
	// for re-encoding the frames. A failure is not fatal -- the client falls
	// back to a flat plane and loses click-to-move, which is worth strictly more
	// than a zone that will not boot.
	var frames [][]byte
	chunks, err := BuildMapChunks(coll)
	if err != nil {
		slog.Error("zone: could not pack the collision grid for the client",
			"map", mapID, "err", err)
	}
	for _, chunk := range chunks {
		frame, err := inet.EncodeShared(chunk)
		if err != nil {
			slog.Error("zone: could not encode a collision grid chunk",
				"map", mapID, "chunk", chunk.Chunk, "err", err)
			frames = nil
			break
		}
		frames = append(frames, frame)
	}

	return &Zone{
		ID:        mapID,
		ChannelID: 1,
		MapID:     mapID,
		groundTTL: groundTTL,
		coll:      coll,
		mapFrames: frames,
		warps:     warpsFor(data.Current(), mapID),
		grid:      NewGrid(coll.Width, coll.Height, coll.TileSize),
		slab:      NewSlab(capacity),
		data:      data,
		wr:        wr,
		pool:      pool,
		rng:       rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), uint64(mapID))),
		in:        make(chan Cmd, inboundQueue),
		replies:   make(chan persist.Result, replyQueue),
		byConn:    make(map[uint64]EntityID),
		byChar:    make(map[int64]EntityID),
		tickDur:   tick,
		cellsA:    make([]int, 0, 9),
		cellsB:    make([]int, 0, 9),
		idsBuf:    make([]EntityID, 0, 64),
		deadBuf:   make([]EntityID, 0, 16),
	}
}

// SetWarpChannel wires where this zone hands departing players. It is called
// once, before Run, by whoever owns the registry -- the channel is read by the
// tick and must not be swapped while it is running.
func (z *Zone) SetWarpChannel(ch chan<- WarpRequest) { z.warpOut = ch }

// Submit queues a command. It reports false when the zone's mailbox is full,
// which the caller must treat as grounds for disconnecting that client --
// blocking here would stall every player in the zone.
func (z *Zone) Submit(c Cmd) bool {
	select {
	case z.in <- c:
		return true
	default:
		return false
	}
}

// Boot loads persisted state and populates the world. It runs before the tick
// loop starts and is the read half of durability: without the ground-item load,
// drops committed before a restart would sit in Postgres invisible to everyone.
func (z *Zone) Boot(ctx context.Context) error {
	set := z.data.Current()
	if z.pool != nil && !z.IsInstance {
		// Sweep before hydrating. A drop whose lifetime ran out while the server was
		// down must not come back for one tick and then vanish -- and clearing it
		// here is also what keeps the row count from growing without bound across
		// restarts.
		swept, err := db.DeleteExpiredGroundItems(ctx, z.pool, z.MapID)
		if err != nil {
			return err
		}
		if swept > 0 {
			slog.Info("zone: swept drops that expired while the server was down",
				"map", z.MapID, "count", swept)
		}

		ground, err := db.LoadGroundItems(ctx, z.pool, z.MapID)
		if err != nil {
			return err
		}
		for _, g := range ground {
			name := itemName(set, g.Vnum)
			if e := z.spawnGroundEntity(g.GroundID, g.InstanceID, g.Vnum, g.Count, name,
				g.X, g.Y, g.ExpiresAt, g.IsGold); e == nil {
				slog.Warn("zone: slab full while restoring ground items", "map", z.MapID)
				break
			}
		}
		slog.Info("zone: restored ground items", "map", z.MapID, "count", len(ground))
	}

	for _, sp := range set.Spawns {
		if sp.MapID != z.MapID {
			continue
		}
		for i := 0; i < sp.Count; i++ {
			slot := spawnSlot{spawn: sp}
			idx := len(z.spawns)
			z.spawns = append(z.spawns, slot)
			z.spawnFromSlot(idx)
		}
	}
	slog.Info("zone: spawned mobs", "map", z.MapID, "count", len(z.spawns))
	return nil
}

// Run is the actor loop. Commands are handled as they arrive rather than
// batched, so input latency is not tied to the tick rate; the tick drives
// simulation (mob AI, budget refill, checkpoints).
func (z *Zone) Run(ctx context.Context) {
	ticker := time.NewTicker(z.tickDur)
	defer ticker.Stop()

	slog.Info("zone running", "map", z.MapID, "tick", z.tickDur)
	for {
		select {
		case <-ctx.Done():
			z.shutdown()
			return
		case cmd := <-z.in:
			z.handleCmd(cmd)
		case res := <-z.replies:
			z.handleReply(res)
		case <-ticker.C:
			started := time.Now()
			z.tick()
			z.recordTick(time.Since(started), started)
			if z.teardownRequested {
				z.shutdown()
				if z.onTeardown != nil {
					z.onTeardown(z.ID)
				}
				return
			}
		}
	}
}

// StatsInterval is how often zone tick health is logged.
const StatsInterval = 10 * time.Second

func (z *Zone) recordTick(d time.Duration, now time.Time) {
	z.tickCount++
	z.tickSum += d
	if d > z.tickMax {
		z.tickMax = d
	}
	if z.lastStatsAt.IsZero() {
		z.lastStatsAt = now
		return
	}
	if now.Sub(z.lastStatsAt) < StatsInterval {
		return
	}

	avg := z.tickSum / time.Duration(z.tickCount)
	players := len(z.byConn)

	// Published for the metrics endpoint. Entity count and tick timings are
	// zone-goroutine state; an HTTP handler reading them directly would be a
	// data race, so they are copied into atomics here, on the goroutine that
	// already owns them.
	z.metTickAvgUs.Store(avg.Microseconds())
	z.metTickMaxUs.Store(z.tickMax.Microseconds())
	z.metEntities.Store(int64(z.slab.Live()))
	z.metPlayers.Store(int64(players))

	over := ""
	if z.tickMax > z.tickDur {
		over = " (budget exceeded)"
	}
	slog.Info("zone stats"+over,
		"map", z.MapID,
		"players", players,
		"entities", z.slab.Live(),
		"tick_avg_ms", float64(avg.Microseconds())/1000,
		"tick_max_ms", float64(z.tickMax.Microseconds())/1000,
		"budget_ms", float64(z.tickDur.Microseconds())/1000,
	)
	z.tickCount, z.tickSum, z.tickMax, z.lastStatsAt = 0, 0, 0, now
}

// Metrics is a snapshot of one zone's health.
//
// Tick timings, entity and player counts are read from the atomics recordTick
// publishes, and so lag one stats interval behind. Mailbox depths are read
// straight off the channels, which is safe from any goroutine and is the number
// that matters when the zone is falling behind.
type Metrics struct {
	MapID        int     `json:"map_id"`
	Players      int64   `json:"players"`
	Entities     int64   `json:"entities"`
	TickAvgMs    float64 `json:"tick_avg_ms"`
	TickMaxMs    float64 `json:"tick_max_ms"`
	TickBudgetMs float64 `json:"tick_budget_ms"`
	MailboxDepth int     `json:"mailbox_depth"`
	MailboxCap   int     `json:"mailbox_cap"`
	RepliesDepth int     `json:"replies_depth"`
	RepliesCap   int     `json:"replies_cap"`
}

func (z *Zone) Metrics() Metrics {
	return Metrics{
		MapID:        z.MapID,
		Players:      z.metPlayers.Load(),
		Entities:     z.metEntities.Load(),
		TickAvgMs:    float64(z.metTickAvgUs.Load()) / 1000,
		TickMaxMs:    float64(z.metTickMaxUs.Load()) / 1000,
		TickBudgetMs: float64(z.tickDur.Microseconds()) / 1000,
		MailboxDepth: len(z.in),
		MailboxCap:   cap(z.in),
		RepliesDepth: len(z.replies),
		RepliesCap:   cap(z.replies),
	}
}

func (z *Zone) handleCmd(cmd Cmd) {
	switch c := cmd.(type) {
	case CmdEnter:
		z.onEnter(c)
	case CmdLeave:
		z.onLeave(c)
	case CmdMove:
		z.onMove(c)
	case CmdAttack:
		z.onAttack(c)
	case CmdPickup:
		z.onPickup(c)
	case CmdRespawnReq:
		z.onRespawnReq(c)
	case CmdAllocStatPoint:
		z.onAllocStatPoint(c)
	case CmdMoveItem:
		z.onMoveItem(c)
	case CmdUseItem:
		z.onUseItem(c)
	case CmdNpcInteract:
		z.onNpcInteract(c)
	case CmdShopBuy:
		z.onShopBuy(c)
	case CmdShopSell:
		z.onShopSell(c)
	case CmdRefineItem:
		z.onRefineItem(c)
	case CmdSocketItem:
		z.onSocketItem(c)
	case CmdSelectJob:
		z.onSelectJob(c)
	case CmdAllocSkillPoint:
		z.onAllocSkillPoint(c)
	case CmdSkillUse:
		z.onSkillUse(c)
	case CmdTeleportSelect:
		z.onTeleportSelect(c)
	case CmdChangeChannel:
		z.onChangeChannel(c)
	case CmdEnterInstance:
		z.onEnterInstance(c)
	case CmdChat:
		z.onChat(c)
	case CmdPartySync:
		z.onPartySync(c)
	case CmdGuildSync:
		z.onGuildSync(c)
	case CmdBlockSync:
		z.onBlockSync(c)
	case CmdOpenPrivateShop:
		z.onOpenPrivateShop(c)
	case CmdClosePrivateShop:
		z.onClosePrivateShop(c)
	case CmdTradeCheckDistance:
		z.onTradeCheckDistance(c)
	case CmdTradeApply:
		z.onTradeApply(c)
	case CmdSetPKMode:
		z.onSetPKMode(c)
	case CmdDuelRequest:
		z.onDuelRequest(c)
	case CmdDuelResponse:
		z.onDuelResponse(c)
	case CmdQuestAction:
		z.onQuestAction(c)
	case CmdMountToggle:
		z.onMountToggle(c)
	case CmdGMCommand:
		z.onGMCommand(c)
	case CmdCheckGuardianProximity:
		z.onCheckGuardianProximity(c)
	}
}

// ---------------------------------------------------------------- entering

func (z *Zone) onEnter(c CmdEnter) {
	// A character already in the world (a reconnect that raced the old
	// connection's cleanup) is evicted first, so one character is never two
	// entities. Its live progression is carried over rather than re-read from
	// the row: the row was read on the connection goroutine and can lag a
	// level-up whose write is still in flight, and the entity that levelled is
	// the authority until that write lands. Slab.Free zeroes the slot, so the
	// state is taken before the eviction.
	var carried progressState
	hasCarried := false
	if prev, ok := z.byChar[c.Char.ID]; ok {
		if old := z.slab.Get(prev); old != nil {
			carried, hasCarried = old.progress(), true
		}
		z.removeEntity(prev, true)
		// removeEntity issued the logout snapshot, which took the next version.
		carried.version++
	}

	e := z.slab.Alloc()
	if e == nil {
		c.Conn.Send(&protocol.ServerError{Code: 1, Message: "world is full"})
		c.Conn.Close()
		return
	}
	e.Kind = KindPlayer
	e.Name = c.Char.Name
	// vnum is the entity's content identity, which on the client selects the
	// model. Mobs use their proto vnum; players use their chosen appearance
	// index. A row from before appearance was persisted, or a value the client
	// should never have sent, falls back to the stable name hash.
	if a := c.Char.Appearance; a >= 0 && a < PlayerAppearanceCount {
		e.Vnum = a
	} else {
		e.Vnum = int(PlayerAppearance(c.Char.Name))
	}
	e.X, e.Y = c.Char.X, c.Char.Y
	e.HP = c.Char.HP
	e.level = c.Char.Level
	e.exp = c.Char.Exp
	e.st, e.ht, e.dx, e.iq = c.Char.ST, c.Char.HT, c.Char.DX, c.Char.IQ
	e.statusPoints = c.Char.StatusPoints
	e.sp = c.Char.SP
	e.progressVersion = c.Char.ProgressVersion
	e.job = c.Char.Job
	e.skillPoints = c.Char.SkillPoints
	e.skills = make(map[int]*SkillEntry, len(c.Skills))
	e.cooldowns = make(map[int]time.Time)
	e.activeBuffs = make(map[string]ActiveBuff)
	for _, s := range c.Skills {
		e.skills[s.SkillVnum] = &SkillEntry{
			Vnum:       s.SkillVnum,
			Level:      s.Level,
			Mastery:    s.Mastery,
			BooksRead:  s.BooksRead,
			LastReadAt: s.LastReadAt,
		}
	}
	set := z.data.Current()
	if hasCarried {
		e.X, e.Y = carried.x, carried.y
		e.HP, e.sp = carried.hp, carried.sp
		e.level, e.exp = carried.level, carried.exp
		e.st, e.ht, e.dx, e.iq = carried.st, carried.ht, carried.dx, carried.iq
		e.statusPoints = carried.statusPoints
		e.pearlsAwarded = carried.pearlsAwarded
		e.job = carried.job
		e.skillPoints = carried.skillPoints
		if len(carried.skills) > 0 {
			e.skills = carried.skills
		}
		if carried.version > e.progressVersion {
			e.progressVersion = carried.version
		}
	} else {
		req := set.ExpToNext(e.level)
		if req > 0 {
			e.pearlsAwarded = int((e.exp * 4) / req)
			if e.pearlsAwarded > 3 {
				e.pearlsAwarded = 3
			}
		}
	}
	if e.level < 1 || e.st < 1 || e.ht < 1 || e.dx < 1 || e.iq < 1 {
		// Migration 0004 backfilled every row and CreateCharacter writes the
		// class base, so this is a row written around both. The derived
		// numbers below will be wrong for it; say so rather than guess.
		slog.Warn("player entered with unset progression", "char", c.Char.Name,
			"level", e.level, "st", e.st, "ht", e.ht, "dx", e.dx, "iq", e.iq)
	}
	e.conn = c.Conn
	e.connID = c.Conn.ID
	e.charID = c.Char.ID
	e.accountID = c.Char.AccountID
	e.isGM = c.Char.IsGM
	e.horseLevel = c.Char.HorseLevel
	e.isMounted = c.Char.HorseRiding
	e.quests = make(map[int]*QuestProgress, len(c.Quests))
	for _, q := range c.Quests {
		e.quests[q.QuestID] = &QuestProgress{
			QuestID:  q.QuestID,
			State:    q.State,
			Progress: q.Progress,
		}
	}
	e.moveBudget = e.effectiveMoveSpeed() * MoveBudgetSeconds
	e.maxStamina = 1000
	e.stamina = 1000
	e.pendingPickups = make(map[int64]bool)
	e.lastSaveAt = time.Now()

	e.gold = c.Char.Gold
	e.empire = c.Char.Empire
	if e.empire <= 0 {
		e.empire = 1
	}
	e.alignment = c.Char.Alignment
	e.lastAlignmentTick = time.Now()
	e.pkMode = c.Char.PKMode
	e.friends = make(map[string]bool, len(c.Friends))
	for _, f := range c.Friends {
		e.friends[f] = true
		e.friends[strings.ToLower(f)] = true
	}
	e.blocks = make(map[string]bool, len(c.Blocks))
	for _, b := range c.Blocks {
		e.blocks[b] = true
		e.blocks[strings.ToLower(b)] = true
	}
	e.inventory = make([]InventoryEntry, 0, len(c.Inv))
	for _, it := range c.Inv {
		proto := set.Items[it.Vnum]
		width := 1
		if proto != nil && proto.Width > 0 {
			width = proto.Width
		}
		height := 1
		if proto != nil && proto.Height > 0 {
			height = proto.Height
		}
		entry := InventoryEntry{
			InstanceID:  it.InstanceID,
			Vnum:        it.Vnum,
			Count:       it.Count,
			Window:      it.Window,
			Slot:        it.Slot,
			RefineLevel: it.RefineLevel,
			Sockets:     it.Sockets,
			Attrs:       it.Attrs,
			Width:       width,
			Height:      height,
		}
		if it.Window == db.WindowEquipment {
			if it.Slot >= 0 && it.Slot < db.EquipmentSlots {
				e.equipment[it.Slot] = &entry
			}
		} else if it.Window == db.WindowInventory {
			e.inventory = append(e.inventory, entry)
			e.MarkGrid(it.Slot, width, height, it.InstanceID)
		} else if it.Window == db.WindowStorage {
			e.storage = append(e.storage, entry)
			e.MarkGridIn(db.WindowStorage, it.Slot, width, height, it.InstanceID)
		}
	}
	if e.equipment[EquipSlotWeapon] != nil {
		if weaponProto := set.Items[e.equipment[EquipSlotWeapon].Vnum]; weaponProto != nil {
			e.Weapon, e.weaponVnum = ParseWeaponType(weaponProto.WeaponType), weaponProto.Vnum
		}
	} else {
		e.Weapon, e.weaponVnum = WeaponUnarmed, 0
	}
	// The maxima are derived, not read: the row's max_hp is a cache for the
	// character list, and a stale one must not cap a character in the world.
	z.recomputeStats(e)

	// A character whose stored position has since become blocked (a map edit,
	// or a logout inside a mob) would otherwise be stuck forever.
	if !z.coll.Walkable(e.X, e.Y) {
		e.X, e.Y = z.coll.SpawnX, z.coll.SpawnY
	}

	e.cellIdx = z.grid.CellAt(e.X, e.Y)
	z.grid.Add(e.cellIdx, e.ID)
	z.byConn[c.Conn.ID] = e.ID
	z.byChar[c.Char.ID] = e.ID

	// The collision grid goes out BEFORE EnterWorld. The client needs a walkable
	// path before it can honour a click-to-move, and it reassembles the chunks
	// while still on the character-select screen -- the world scene that would
	// otherwise be the listener does not exist yet.
	for _, frame := range z.mapFrames {
		c.Conn.SendRaw(frame)
	}

	z.emptySince = time.Time{}

	c.Conn.Send(&protocol.EnterWorld{
		MapID:      uint16(z.MapID),
		SelfID:     uint32(e.ID),
		X:          e.X,
		Y:          e.Y,
		MapW:       uint16(z.coll.Width),
		MapH:       uint16(z.coll.Height),
		TileSize:   z.coll.TileSize,
		Vnum:       uint32(e.Vnum),
		Weapon:     uint8(e.Weapon),
		HP:         int32(e.HP),
		MaxHP:      int32(e.MaxHP),
		Channel:    uint8(z.ChannelID),
		Empire:     uint8(e.empire),
		Alignment:  int32(e.alignment),
		PkMode:     uint8(e.pkMode),
		IsMounted:  e.isMounted,
		HorseLevel: uint8(e.horseLevel),
	})

	// Inventory is sent before anything else so the bag is populated the moment
	// the world appears. The rows were read during character select.
	slots := make([]protocol.InvSlot, 0, len(c.Inv))
	for _, it := range c.Inv {
		proto := set.Items[it.Vnum]
		width := uint8(1)
		height := uint8(1)
		if proto != nil && proto.Width > 0 {
			width = uint8(proto.Width)
		}
		if proto != nil && proto.Height > 0 {
			height = uint8(proto.Height)
		}
		slots = append(slots, protocol.InvSlot{
			Window:      uint8(it.Window),
			Slot:        uint16(it.Slot),
			InstanceID:  uint64(it.InstanceID),
			Vnum:        uint32(it.Vnum),
			Count:       uint32(it.Count),
			Name:        itemName(set, it.Vnum),
			RefineLevel: uint8(it.RefineLevel),
			Width:       width,
			Height:      height,
			Socket0:     uint32(it.Sockets[0]),
			Socket1:     uint32(it.Sockets[1]),
			Socket2:     uint32(it.Sockets[2]),
			AttrType0:   it.Attrs[0].Type,
			AttrVal0:    it.Attrs[0].Value,
			AttrType1:   it.Attrs[1].Type,
			AttrVal1:    it.Attrs[1].Value,
			AttrType2:   it.Attrs[2].Type,
			AttrVal2:    it.Attrs[2].Value,
			AttrType3:   it.Attrs[3].Type,
			AttrVal3:    it.Attrs[3].Value,
			AttrType4:   it.Attrs[4].Type,
			AttrVal4:    it.Attrs[4].Value,
		})
	}
	c.Conn.Send(&protocol.Inventory{Slots: slots})
	c.Conn.Send(&protocol.GoldUpdate{Gold: uint64(e.gold)})

	// The status window and SP. EnterWorld carries HP only; a client that has
	// not received these yet shows dashes rather than guessing.
	z.sendStatus(e)
	c.Conn.Send(vitalsPacketFor(e))
	c.Conn.Send(&protocol.SkillList{
		Job:         uint8(e.job),
		SkillPoints: uint16(e.skillPoints),
		Skills:      e.skillInfos(),
	})

	questEntries := make([]protocol.QuestEntry, 0, len(e.quests))
	for _, q := range e.quests {
		var targetCount uint32
		if proto := set.Quests[q.QuestID]; proto != nil {
			targetCount = uint32(proto.TargetCount)
		}
		questEntries = append(questEntries, protocol.QuestEntry{
			QuestID:     uint32(q.QuestID),
			State:       uint8(q.State),
			Progress:    uint32(q.Progress),
			TargetCount: targetCount,
		})
	}
	c.Conn.Send(&protocol.QuestList{Quests: questEntries})

	// Tell the newcomer about its surroundings, and its surroundings about it.
	z.cellsA = z.grid.Neighbourhood(e.cellIdx, z.cellsA)
	z.sendVisible(e, z.cellsA)
	z.broadcastToCells(z.cellsA, spawnPacketFor(e), e.ID)

	slog.Info("player entered", "map", z.MapID, "char", e.Name, "entity", uint32(e.ID), "appearance", e.Vnum)

	// A character whose stored position is on a pad has to cross on arrival,
	// not sit on it. Warps are otherwise only checked on movement, which would
	// leave anyone who logged out standing on one stuck there: their first step
	// takes them off it, and stepping back on is the only way through.
	//
	// Queued like any other warp, so it is drained at the end of the tick --
	// after this enter has finished, never in the middle of it.
	if len(z.warps) > 0 {
		if w := z.warpAt(e.X, e.Y); w != nil {
			z.queueWarp(e, w)
		}
	}
}

func (z *Zone) onLeave(c CmdLeave) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	delete(z.byConn, c.ConnID)
	e := z.slab.Get(id)
	if e != nil && e.isPrivateShop {
		e.conn = nil
		return
	}
	z.removeEntity(id, false)
}

// recomputeStats re-derives a player's cached combat numbers from level,
// status points and the equipped weapon. It never raises HP or SP; it only
// clamps them to a maximum that may have shrunk. Level-up sets them to full
// explicitly, because a full heal is a rule of levelling, not of recomputing.
func (z *Zone) recomputeStats(e *Entity) {
	set := z.data.Current()
	cls := set.ClassByID(int(ClassOf(e.Vnum)))
	if cls == nil {
		// validate guarantees every class row exists, so this is unreachable
		// unless content was swapped out from under a running zone.
		slog.Error("zone: no class row for appearance", "appearance", e.Vnum)
		if cls = set.ClassByID(int(ClassWarrior)); cls == nil {
			return
		}
	}
	e.stats = ComputeStats(cls, e.level, e.st, e.ht, e.dx, e.iq, set.Items[e.weaponVnum])
	for _, eq := range e.equipment {
		if eq == nil {
			continue
		}
		proto := set.Items[eq.Vnum]
		if proto == nil {
			continue
		}
		if proto.Defense > 0 {
			e.stats.Defense += proto.Defense + eq.RefineLevel*2
		}
		if proto.Type == "weapon" {
			e.stats.AttackMin += eq.RefineLevel * 3
			e.stats.AttackMax += eq.RefineLevel * 5
		}
	}
	if buff, ok := e.activeBuffs["attack"]; ok {
		e.stats.AttackMin += buff.Value
		e.stats.AttackMax += buff.Value
	}
	if buff, ok := e.activeBuffs["defense"]; ok {
		e.stats.Defense += buff.Value
	}
	// Leadership buff for party members
	if e.partyID != 0 && e.partyLeaderID != 0 {
		var leader *Entity
		if e.charID == e.partyLeaderID {
			leader = e
		} else if leaderID, ok := z.byChar[e.partyLeaderID]; ok {
			leader = z.slab.Get(leaderID)
		}
		if leader != nil && (leader == e || dist2D(e.X, e.Y, leader.X, leader.Y) <= float32(GuaranteedVisionRadius)) {
			if lsk, ok := leader.skills[121]; ok && (lsk.Level >= 5 || lsk.Mastery >= 1) { // 121: Leadership
				baseBonus := lsk.Level
				if lsk.Mastery == 1 {
					baseBonus = 20 + lsk.Level
				} else if lsk.Mastery >= 2 {
					baseBonus = 30 + lsk.Level
				}

				if e == leader {
					// Reflection to the leader: 5% at lvl 5, 10% at M1, 15% at G1
					reflectPct := 5
					if lsk.Mastery == 1 {
						reflectPct = 10
					} else if lsk.Mastery >= 2 {
						reflectPct = 15
					}
					// Charisma (123) amplifies reflected bonus
					if csk, ok := leader.skills[123]; ok && csk.Level > 0 {
						reflectPct += csk.Level * 2
					}
					reflectVal := (baseBonus * reflectPct) / 100
					if reflectVal < 1 {
						reflectVal = 1
					}
					e.stats.AttackMin += reflectVal
					e.stats.AttackMax += reflectVal
				} else {
					// Member buff amplified by Inspiration (122)
					memberBonus := baseBonus
					if isk, ok := e.skills[122]; ok && isk.Level > 0 {
						memberBonus += (memberBonus * (isk.Level * 5)) / 100
					}
					e.stats.AttackMin += memberBonus
					e.stats.AttackMax += memberBonus
				}
			}
		}
	}

	bonuses := e.gatherBonuses(set)
	if hp, ok := bonuses[gamedata.ApplyMaxHP]; ok {
		e.stats.MaxHP += hp
	}
	if sp, ok := bonuses[gamedata.ApplyMaxSP]; ok {
		e.stats.MaxSP += sp
	}
	if def, ok := bonuses[gamedata.ApplyDefense]; ok {
		e.stats.Defense += def
	}
	if atkSpd, ok := bonuses[gamedata.ApplyAttackSpeed]; ok {
		e.stats.AttackSpeed += atkSpd
	}
	if movSpd, ok := bonuses[gamedata.ApplyMovingSpeed]; ok {
		e.stats.MovingSpeed += movSpd
	}
	if castSpd, ok := bonuses[gamedata.ApplyCastingSpeed]; ok {
		e.stats.CastingSpeed += castSpd
	}
	if crit, ok := bonuses[gamedata.ApplyCriticalChance]; ok {
		e.stats.CritChance += crit
	}
	if pierce, ok := bonuses[gamedata.ApplyPiercingChance]; ok {
		e.stats.PierceChance += pierce
	}
	if block, ok := bonuses[gamedata.ApplyBlockChance]; ok {
		e.stats.BlockChance += block
	}
	if dodge, ok := bonuses[gamedata.ApplyDodgeChance]; ok {
		e.stats.DodgeChance += dodge
	}
	if e.stats.AttackSpeed < 10 {
		e.stats.AttackSpeed = 10
	}
	if e.stats.CastingSpeed < 10 {
		e.stats.CastingSpeed = 10
	}

	e.MaxHP = e.stats.MaxHP
	e.maxSP = e.stats.MaxSP
	if e.HP > e.MaxHP {
		e.HP = e.MaxHP
	}
	if e.sp > e.maxSP {
		e.sp = e.maxSP
	}
	if e.sp < 0 {
		e.sp = 0
	}
}

// removeEntity despawns a player and writes their full progression snapshot,
// position included. Logout is the one moment exp gained since the last
// level-up would otherwise be left to the lossy checkpoint's timer.
func (z *Zone) removeEntity(id EntityID, closeConn bool) {
	e := z.slab.Get(id)
	if e == nil {
		return
	}
	if e.Kind == KindPlayer {
		// A departing warper has already written its snapshot, and written it
		// against the *destination* map. Writing again here would carry a newer
		// version with this zone's map id and undo the crossing: the row would
		// say the starter field while holding highland coordinates, which is
		// precisely the state the map travelling with the position exists to
		// prevent.
		//
		// Keyed on warpSaved rather than on warping, because those are not the
		// same moment. A player who disconnects after stepping onto a pad but
		// before the tick drains it has not crossed, and skipping the save for
		// them would drop everything since the last checkpoint.
		if !e.warpSaved {
			z.saveProgress(e)
		}
		if e.duelPartnerID != 0 {
			if partner := z.slab.Get(e.duelPartnerID); partner != nil && partner.duelPartnerID == e.ID {
				partner.duelPartnerID = 0
				partner.duelExpireAt = time.Time{}
				z.broadcastAround(partner, &protocol.DuelEnd{WinnerID: uint32(partner.ID), LoserID: uint32(e.ID)}, 0)
			}
			e.duelPartnerID = 0
		}
		delete(z.byConn, e.connID)
		delete(z.byChar, e.charID)
		if closeConn && e.conn != nil {
			e.conn.Close()
		}
	}

	z.cellsA = z.grid.Neighbourhood(e.cellIdx, z.cellsA)
	z.broadcastToCells(z.cellsA, despawnPacketFor(e), id)
	z.grid.Remove(e.cellIdx, id)
	z.slab.Free(id)
}

// ---------------------------------------------------------------- movement

func (z *Zone) onMove(c CmdMove) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	e := z.slab.Get(id)
	if e == nil || e.HP <= 0 || e.Kind != KindPlayer {
		return
	}
	if e.isPrivateShop {
		z.rejectMove(e, c.Seq)
		return
	}

	// Out-of-order or replayed packets are ignored outright.
	if c.Seq <= e.lastMoveSeq {
		return
	}
	e.movesInTick++
	if e.movesInTick > MaxMovesPerTick {
		z.rejectMove(e, c.Seq)
		return
	}
	e.lastMoveSeq = c.Seq

	if !e.invisibleUntil.IsZero() && c.Moving {
		e.invisibleUntil = time.Time{}
		z.broadcastAround(e, &protocol.SetInvisible{ID: uint32(e.ID), Invisible: false}, 0)
	}

	// Server authority is two independent checks. Collision alone would let a
	// client teleport across walkable ground; speed alone would let it walk
	// through walls.
	if !z.coll.Walkable(c.X, c.Y) {
		if !e.isGM {
			if anticheat.GlobalTracker().RecordWallViolation(e.charID, e.Name, c.X, c.Y) {
				z.kickPlayer(e, "anti-cheat: wall collision violations exceeded threshold")
				return
			}
		}
		z.rejectMove(e, c.Seq)
		return
	}
	dist := dist2D(e.X, e.Y, c.X, c.Y)
	if dist > 25.0 && !e.isGM {
		anticheat.GlobalTracker().RecordTeleportViolation(e.charID, e.Name, e.X, e.Y, c.X, c.Y)
	}
	if dist > e.moveBudget {
		if !e.isGM {
			if anticheat.GlobalTracker().RecordSpeedViolation(e.charID, e.Name, c.X, c.Y, dist, e.moveBudget) {
				z.kickPlayer(e, "anti-cheat: speed limit violations exceeded threshold")
				return
			}
		}
		z.rejectMove(e, c.Seq)
		return
	}

	e.moveBudget -= dist
	if c.Moving && dist > 0 {
		drain := int(dist * 10)
		if drain < 1 {
			drain = 1
		}
		e.stamina -= drain
		if e.stamina < 0 {
			e.stamina = 0
		}
	}
	e.X, e.Y, e.Yaw = c.X, c.Y, c.Yaw
	z.moveEntity(e, &protocol.EntityMove{
		ID: uint32(e.ID), X: e.X, Y: e.Y, Yaw: e.Yaw, Moving: c.Moving,
	})

	// Warps are checked against the position the server just *accepted*, never
	// against what the packet asked for, so a move the collision map or the
	// speed budget refused cannot carry anyone through a portal.
	if len(z.warps) > 0 {
		if w := z.warpAt(e.X, e.Y); w != nil {
			z.queueWarp(e, w)
		} else if e.warpRefusedFor != "" {
			// Stepped off the pad: the next attempt is allowed to explain
			// itself again.
			e.warpRefusedFor = ""
		}
	}
}

func (z *Zone) rejectMove(e *Entity, seq uint32) {
	if e.conn != nil {
		e.conn.Send(&protocol.MoveCorrect{Seq: seq, X: e.X, Y: e.Y})
	}
}

func (z *Zone) kickPlayer(e *Entity, reason string) {
	if e.conn != nil {
		e.conn.Send(&protocol.ServerError{Code: 99, Message: reason})
		e.conn.Close()
	}
}

// moveEntity rebuckets an entity, emits the enter/leave diff if it changed
// cell, and broadcasts the movement packet to whoever can see it.
func (z *Zone) moveEntity(e *Entity, move protocol.Packet) {
	newCell := z.grid.CellAt(e.X, e.Y)
	if newCell == e.cellIdx {
		z.cellsA = z.grid.Neighbourhood(e.cellIdx, z.cellsA)
		z.broadcastToCells(z.cellsA, move, e.ID)
		return
	}

	oldCell := e.cellIdx
	z.grid.Remove(oldCell, e.ID)
	z.grid.Add(newCell, e.ID)
	e.cellIdx = newCell

	oldN := z.grid.Neighbourhood(oldCell, z.cellsA)
	newN := z.grid.Neighbourhood(newCell, z.cellsB)

	// Observers that just lost sight of this entity, and those that just gained
	// it. Cells present in both sets need no packet.
	z.forEachPlayerInDiff(oldN, newN, func(other *Entity) {
		other.conn.Send(despawnPacketFor(e))
	})
	z.forEachPlayerInDiff(newN, oldN, func(other *Entity) {
		other.conn.Send(spawnPacketFor(e))
	})

	// If the mover is a player, its own view changes symmetrically.
	if e.Kind == KindPlayer && e.conn != nil {
		z.forEachEntityInDiff(oldN, newN, e.ID, func(other *Entity) {
			e.conn.Send(despawnPacketFor(other))
		})
		z.forEachEntityInDiff(newN, oldN, e.ID, func(other *Entity) {
			e.conn.Send(spawnPacketFor(other))
		})
	}

	z.broadcastToCells(newN, move, e.ID)
}

// forEachPlayerInDiff visits players in cells that are in `from` but not in `to`.
func (z *Zone) forEachPlayerInDiff(from, to []int, fn func(*Entity)) {
	for _, cell := range from {
		if Contains(to, cell) {
			continue
		}
		z.grid.ForEach([]int{cell}, func(id EntityID) {
			other := z.slab.Get(id)
			if other != nil && other.Kind == KindPlayer && other.conn != nil {
				fn(other)
			}
		})
	}
}

// forEachEntityInDiff visits every entity (any kind) in cells that are in
// `from` but not in `to`, skipping `self`.
func (z *Zone) forEachEntityInDiff(from, to []int, self EntityID, fn func(*Entity)) {
	for _, cell := range from {
		if Contains(to, cell) {
			continue
		}
		z.grid.ForEach([]int{cell}, func(id EntityID) {
			if id == self {
				return
			}
			if other := z.slab.Get(id); other != nil {
				fn(other)
			}
		})
	}
}

// ---------------------------------------------------------------- broadcast

// broadcastToCells encodes the packet once and queues the same frame on every
// observer, instead of re-encoding per recipient.
func (z *Zone) broadcastToCells(cells []int, p protocol.Packet, exclude EntityID) {
	frame, err := inet.EncodeShared(p)
	if err != nil {
		slog.Error("zone: encode broadcast", "op", protocol.OpcodeName[p.Op()], "err", err)
		return
	}
	z.grid.ForEach(cells, func(id EntityID) {
		if id == exclude {
			return
		}
		e := z.slab.Get(id)
		if e != nil && e.Kind == KindPlayer && e.conn != nil {
			e.conn.SendRaw(frame)
		}
	})
}

// broadcastAround is the common case: everything that can see `origin`.
func (z *Zone) broadcastAround(origin *Entity, p protocol.Packet, exclude EntityID) {
	z.cellsA = z.grid.Neighbourhood(origin.cellIdx, z.cellsA)
	z.broadcastToCells(z.cellsA, p, exclude)
}

// sendVisible tells one player about everything already in its neighbourhood.
func (z *Zone) sendVisible(viewer *Entity, cells []int) {
	if viewer.conn == nil {
		return
	}
	z.grid.ForEach(cells, func(id EntityID) {
		if id == viewer.ID {
			return
		}
		if other := z.slab.Get(id); other != nil {
			viewer.conn.Send(spawnPacketFor(other))
		}
	})
}

// spawnPacketFor is kind-aware: ground items get their own packet, so hydrated
// drops reach clients through the ordinary area-of-interest path rather than a
// special restart case.
func spawnPacketFor(e *Entity) protocol.Packet {
	if e.Kind == KindGround {
		return &protocol.GroundItemSpawn{
			GroundID: uint32(e.ID), Vnum: uint32(e.Vnum),
			Count: uint32(e.count), Name: e.Name, X: e.X, Y: e.Y,
			IsGold: e.isGold,
		}
	}
	return &protocol.Spawn{
		ID: uint32(e.ID), Kind: uint8(e.Kind), Vnum: uint32(e.Vnum), Name: e.Name,
		X: e.X, Y: e.Y, Yaw: e.Yaw, HP: int32(e.HP), MaxHP: int32(e.MaxHP),
		Weapon: uint8(e.Weapon),
		// A viewer arriving mid-grace-period never saw the SetInvisible that
		// started it, so the spawn has to carry the state rather than assume
		// everyone was watching when it changed.
		Invisible:  e.invisible(time.Now()),
		Empire:     uint8(e.empire),
		Alignment:  int32(e.alignment),
		PkMode:     uint8(e.pkMode),
		PvpFlag:    !e.pvpFlagUntil.IsZero() && time.Now().Before(e.pvpFlagUntil),
		IsMounted:  e.isMounted,
		HorseLevel: uint8(e.horseLevel),
	}
}

func despawnPacketFor(e *Entity) protocol.Packet {
	if e.Kind == KindGround {
		return &protocol.GroundItemRemove{GroundID: uint32(e.ID)}
	}
	return &protocol.Despawn{ID: uint32(e.ID)}
}

// ---------------------------------------------------------------- helpers

func dist2D(x1, y1, x2, y2 float32) float32 {
	dx := float64(x2 - x1)
	dy := float64(y2 - y1)
	return float32(math.Sqrt(dx*dx + dy*dy))
}

// yawTo is the heading from one point to another, in radians, matching the
// client's convention of yaw 0 pointing along +X.
func yawTo(x1, y1, x2, y2 float32) float32 {
	return float32(math.Atan2(float64(y2-y1), float64(x2-x1)))
}

// yawDelta is the shortest signed turn from b to a. Both headings come out of
// atan2 and wrap at +/-pi, so plain subtraction reports a small turn across the
// wrap as very nearly a full circle.
func yawDelta(a, b float32) float32 {
	d := math.Mod(float64(a-b), 2*math.Pi)
	if d > math.Pi {
		d -= 2 * math.Pi
	} else if d < -math.Pi {
		d += 2 * math.Pi
	}
	return float32(d)
}

func itemName(set *gamedata.Set, vnum int) string {
	if it, ok := set.Items[vnum]; ok {
		return it.Name
	}
	return "Unknown Item"
}

func (z *Zone) shutdown() {
	z.slab.Each(func(e *Entity) {
		if e.Kind == KindPlayer {
			if z.IsInstance && z.FallbackMap > 0 {
				e.X = z.FallbackX
				e.Y = z.FallbackY
				z.saveProgressTo(e, z.FallbackMap)
			} else {
				z.saveProgress(e)
			}
		}
	})
	slog.Info("zone stopped", "map", z.MapID, "zone", z.ID)
}

// ---------------------------------------------------------------- persistence

// checkpoint is the lossy write: position, vitals and within-level exp, on the
// 30 s timer and on death and respawn. A progress write the critical queue
// refused earlier is retried here instead, so a level is never left to the
// lossy path.
func (z *Zone) checkpoint(e *Entity) {
	if e.progressDirty {
		z.saveProgress(e)
		return
	}
	z.wr.SaveCharacter(db.CharacterState{
		CharID: e.charID, X: e.X, Y: e.Y, HP: e.HP, SP: e.sp, Level: e.level, Exp: e.exp,
	})
}

// saveProgress is the critical write: the full progression snapshot under a
// bumped version, on level-up, allocation, logout and shutdown. Position rides
// along so a logout needs one write, not two. The zone has already applied the
// change; the version lets Postgres discard a snapshot a newer one overtook,
// and a refusal is remembered so the next checkpoint retries it.
func (z *Zone) saveProgress(e *Entity) {
	z.saveProgressOpt(e, false)
}

func (z *Zone) saveProgressOpt(e *Entity, allowExpRegression bool) {
	targetMap := z.MapID
	if z.IsInstance {
		targetMap = z.ID
	}
	z.saveProgressToOpt(e, targetMap, allowExpRegression)
}

// saveProgressTo writes the snapshot against a given map. A warp is the only
// caller that passes anything but this zone's own id, and it is why map and
// position travel together: a crash between the write and the arrival must
// leave the character on exactly one map, at coordinates that belong to it.
func (z *Zone) saveProgressTo(e *Entity, mapID int) {
	z.saveProgressToOpt(e, mapID, false)
}

func (z *Zone) saveProgressToOpt(e *Entity, mapID int, allowExpRegression bool) {
	e.progressVersion++
	ok := z.wr.SaveCharacterProgress(db.CharacterProgress{
		CharID: e.charID, Version: e.progressVersion, MapID: mapID, X: e.X, Y: e.Y,
		Level:              e.level,
		Exp:                e.exp,
		AllowExpRegression: allowExpRegression,
		ST:                 e.st, HT: e.ht, DX: e.dx, IQ: e.iq, StatusPoints: e.statusPoints,
		MaxHP: e.MaxHP, MaxSP: e.maxSP, HP: e.HP, SP: e.sp,
		Gold:        e.gold,
		Job:         e.job,
		SkillPoints: e.skillPoints,
		Alignment:   e.alignment,
		PKMode:      e.pkMode,
		HorseLevel:  e.horseLevel,
		HorseRiding: e.isMounted,
	}, z.replies)
	e.progressDirty = !ok
}

// onProgressRefused handles a snapshot that did not land. The zone applied the
// change long ago; what is at stake is only whether it survives a crash. A
// newer snapshot for the same character supersedes the refused one and carries
// everything, so only a report about the latest version is acted on. A version
// the row had already moved past -- a fast relog that loaded the row before
// the previous session's logout snapshot landed -- is climbed past and written
// again at once. A database error marks the character dirty for the next
// checkpoint instead, so a database that is down is not hammered from here.
func (z *Zone) onProgressRefused(r persist.ProgressResult) {
	id, ok := z.byChar[r.CharID]
	if !ok {
		// The logout snapshot itself, and the character is gone. The row keeps
		// whatever the previous snapshot left; nothing here can retry it.
		slog.Error("zone: progress write refused for a character no longer in the zone",
			"map", z.MapID, "char_id", r.CharID, "version", r.Version, "err", r.Err)
		return
	}
	e := z.slab.Get(id)
	if e == nil || e.progressVersion != r.Version {
		return
	}
	if r.Err != nil {
		e.progressDirty = true
		return
	}
	if r.RowVersion > e.progressVersion {
		e.progressVersion = r.RowVersion
	}
	z.saveProgress(e)
}

// vitalsPacketFor is the HP/SP snapshot observers need after regeneration, a
// revive, a level-up or a raised maximum. Mobs have no SP and report 0.
func vitalsPacketFor(e *Entity) *protocol.VitalsUpdate {
	return &protocol.VitalsUpdate{
		ID: uint32(e.ID), HP: int32(e.HP), MaxHP: int32(e.MaxHP),
		SP: int32(e.sp), MaxSP: int32(e.maxSP),
	}
}

// sendStatus tells a player their own progression numbers. Nobody else gets
// it: an observer sees a level-up and a health bar, not a status window.
func (z *Zone) sendStatus(e *Entity) {
	if e.conn == nil {
		return
	}
	set := z.data.Current()
	e.conn.Send(&protocol.StatusUpdate{
		Level: uint16(e.level), Exp: uint64(e.exp), ExpNext: uint64(set.ExpToNext(e.level)),
		ST: uint16(e.st), HT: uint16(e.ht), DX: uint16(e.dx), IQ: uint16(e.iq),
		Points:    uint16(e.statusPoints),
		AttackMin: int32(e.stats.AttackMin), AttackMax: int32(e.stats.AttackMax),
		Defense:      int32(e.stats.Defense),
		Alignment:    int32(e.alignment),
		RankName:     RankTierName(e.alignment),
		PkMode:       uint8(e.pkMode),
		AttackSpeed:  uint16(e.stats.AttackSpeed),
		MovingSpeed:  uint16(e.stats.MovingSpeed),
		CastingSpeed: uint16(e.stats.CastingSpeed),
	})
}

// refuse answers a request the zone will not honour, the way pickup does: a
// silent drop is indistinguishable from a bug on the client.
func (z *Zone) refuse(e *Entity, code uint16, msg string) {
	if e.conn != nil {
		e.conn.Send(&protocol.ServerError{Code: code, Message: msg})
	}
}

// SpawnPoint is the map's default arrival position, used when creating a
// character and when an existing position turns out to be unwalkable.
func (z *Zone) SpawnPoint() (float32, float32) { return z.coll.SpawnX, z.coll.SpawnY }

// SpawnCoordinates returns the spawn point of the zone.
func (z *Zone) SpawnCoordinates() (float32, float32) {
	return z.SpawnPoint()
}

func (z *Zone) onTeleportSelect(c CmdTeleportSelect) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer || player.HP <= 0 || player.warping {
		return
	}

	npc := z.slab.Get(EntityID(c.NpcEntityID))
	if npc == nil || npc.Kind != KindNPC {
		z.refuse(player, 50, "npc not found")
		return
	}
	if dist2D(player.X, player.Y, npc.X, npc.Y) > NpcInteractionRange {
		z.refuse(player, 51, "too far away from NPC")
		return
	}
	set := z.data.Current()
	proto := set.NPCs[npc.Vnum]
	if proto == nil || proto.Type != "teleporter" {
		z.refuse(player, 52, "not a teleporter")
		return
	}
	if int(c.DestinationIdx) >= len(proto.Destinations) {
		z.refuse(player, 53, "invalid destination")
		return
	}
	dest := proto.Destinations[c.DestinationIdx]
	if player.level < dest.MinLevel {
		z.refuse(player, ErrWarpLevelTooLow, fmt.Sprintf("you must be level %d to go there", dest.MinLevel))
		return
	}
	price := int64(dest.Price)
	if player.gold < price {
		z.refuse(player, 55, "not enough Yang")
		return
	}

	player.gold -= price
	if player.conn != nil {
		player.conn.Send(&protocol.GoldUpdate{Gold: uint64(player.gold)})
	}

	player.warping = true
	warp := gamedata.Warp{
		ID:        fmt.Sprintf("teleport_%d_%d", npc.Vnum, c.DestinationIdx),
		TargetMap: dest.TargetMap,
		TargetX:   dest.TargetX,
		TargetY:   dest.TargetY,
		MinLevel:  dest.MinLevel,
	}
	z.pendingWarps = append(z.pendingWarps, warpReq{
		entity:        player.ID,
		warp:          warp,
		targetChannel: z.ChannelID,
	})
}

func (z *Zone) onChangeChannel(c CmdChangeChannel) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer || player.HP <= 0 || player.warping {
		return
	}
	if z.IsInstance {
		if player.conn != nil {
			player.conn.Send(&protocol.ChangeChannelResult{
				OK:      false,
				Channel: uint8(z.ChannelID),
				Reason:  "cannot change channel in instance",
			})
		}
		return
	}
	if c.TargetChannel == z.ChannelID {
		if player.conn != nil {
			player.conn.Send(&protocol.ChangeChannelResult{
				OK:      false,
				Channel: uint8(z.ChannelID),
				Reason:  "already on this channel",
			})
		}
		return
	}

	player.warping = true
	warp := gamedata.Warp{
		ID:        fmt.Sprintf("ch_change_%d_to_%d", z.ChannelID, c.TargetChannel),
		TargetMap: z.MapID,
		TargetX:   player.X,
		TargetY:   player.Y,
	}
	z.pendingWarps = append(z.pendingWarps, warpReq{
		entity:        player.ID,
		warp:          warp,
		targetChannel: c.TargetChannel,
	})
}

func (z *Zone) onEnterInstance(c CmdEnterInstance) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer || player.HP <= 0 || player.warping {
		return
	}
	if player.level < c.MinLevel {
		z.refuse(player, ErrWarpLevelTooLow, fmt.Sprintf("you must be level %d to enter this dungeon", c.MinLevel))
		return
	}

	player.warping = true
	warp := gamedata.Warp{
		ID:        fmt.Sprintf("instance_%d", c.TargetZoneID),
		TargetMap: c.TargetZoneID,
		TargetX:   c.SpawnX,
		TargetY:   c.SpawnY,
	}
	z.pendingWarps = append(z.pendingWarps, warpReq{
		entity:        player.ID,
		warp:          warp,
		targetZoneID:  c.TargetZoneID,
		targetChannel: z.ChannelID,
	})
}

// ---------------------------------------------------------------- social (Phase 7)

func (z *Zone) playerByConn(connID uint64) *Entity {
	id, ok := z.byConn[connID]
	if !ok {
		return nil
	}
	return z.slab.Get(id)
}

func (z *Zone) onChat(c CmdChat) {
	p := z.playerByConn(c.ConnID)
	if p == nil || p.HP <= 0 {
		return
	}
	msg := strings.TrimSpace(c.Message)
	if msg == "" || len(msg) > 128 {
		return
	}
	z.broadcastChatRadial(p, msg, ChatNormalRadius)
}

// broadcastChatRadial sends normal chat to all players within radius of sender,
// checking all grid cells in the bounding box [X-radius, X+radius] x [Y-radius, Y+radius]
// so observers crossing cell boundaries beyond 3x3 receive the broadcast reliably
// per Invariant 3. Cross-empire recipients receive text scrambled by the language
// barrier.
func (z *Zone) broadcastChatRadial(sender *Entity, msg string, radius float32) {
	cellSize := z.grid.cellSize
	if cellSize <= 0 {
		return
	}

	minCol := int((sender.X - radius) / cellSize)
	maxCol := int((sender.X + radius) / cellSize)
	minRow := int((sender.Y - radius) / cellSize)
	maxRow := int((sender.Y + radius) / cellSize)

	if minCol < 0 {
		minCol = 0
	}
	if minRow < 0 {
		minRow = 0
	}
	if maxCol >= z.grid.cols {
		maxCol = z.grid.cols - 1
	}
	if maxRow >= z.grid.rows {
		maxRow = z.grid.rows - 1
	}

	scrambled := ScrambleMessage(msg, sender.empire)

	for cy := minRow; cy <= maxRow; cy++ {
		for cx := minCol; cx <= maxCol; cx++ {
			cell := cy*z.grid.cols + cx
			if cell < 0 || cell >= len(z.grid.cells) {
				continue
			}
			for _, id := range z.grid.cells[cell] {
				other := z.slab.Get(id)
				if other == nil || other.Kind != KindPlayer || other.conn == nil {
					continue
				}
				if dist2D(sender.X, sender.Y, other.X, other.Y) > radius {
					continue
				}
				if other.ID != sender.ID && other.blocks != nil {
					if other.blocks[sender.Name] || other.blocks[strings.ToLower(sender.Name)] {
						continue
					}
				}
				outMsg := msg
				if other.ID != sender.ID && ShouldScramble(sender.empire, other.empire, sender.isGM, other.isGM) {
					outMsg = scrambled
				}
				other.conn.Send(&protocol.ChatBroadcast{
					Type:       protocol.ChatTypeNormal,
					SenderID:   uint32(sender.ID),
					SenderName: sender.Name,
					Message:    outMsg,
				})
			}
		}
	}
}

func (z *Zone) onBlockSync(c CmdBlockSync) {
	p := z.playerByConn(c.ConnID)
	if p == nil {
		return
	}
	if p.blocks == nil {
		p.blocks = make(map[string]bool)
	}
	if c.Add {
		p.blocks[c.BlockedName] = true
		p.blocks[strings.ToLower(c.BlockedName)] = true
	} else {
		delete(p.blocks, c.BlockedName)
		delete(p.blocks, strings.ToLower(c.BlockedName))
	}
}

func (z *Zone) onPartySync(c CmdPartySync) {
	p := z.playerByConn(c.ConnID)
	if p == nil {
		return
	}
	p.partyID = c.PartyID
	p.partyLeaderID = c.LeaderID
}

func (z *Zone) onGuildSync(c CmdGuildSync) {
	p := z.playerByConn(c.ConnID)
	if p == nil {
		return
	}
	p.guildID = c.GuildID
	p.guildName = c.GuildName
}

func (z *Zone) onOpenPrivateShop(c CmdOpenPrivateShop) {
	p := z.playerByConn(c.ConnID)
	if p == nil || p.HP <= 0 {
		return
	}
	if !z.coll.IsSafezone(p.X, p.Y) {
		if p.conn != nil {
			p.conn.Send(&protocol.OpenPrivateShopResult{OK: false, Reason: "can only open shop in safezone"})
		}
		return
	}
	if p.isPrivateShop {
		if p.conn != nil {
			p.conn.Send(&protocol.OpenPrivateShopResult{OK: false, Reason: "shop already open"})
		}
		return
	}
	if len(c.Items) == 0 {
		if p.conn != nil {
			p.conn.Send(&protocol.OpenPrivateShopResult{OK: false, Reason: "no items to sell"})
		}
		return
	}
	title := strings.TrimSpace(c.Title)
	if title == "" {
		title = fmt.Sprintf("%s's Shop", p.Name)
	}
	p.isPrivateShop = true
	p.shopTitle = title
	p.shopItems = c.Items
	if p.conn != nil {
		p.conn.Send(&protocol.OpenPrivateShopResult{OK: true})
	}
}

func (z *Zone) onClosePrivateShop(c CmdClosePrivateShop) {
	p := z.playerByConn(c.ConnID)
	if p == nil {
		return
	}
	p.isPrivateShop = false
	p.shopTitle = ""
	p.shopItems = nil
}

func (z *Zone) onTradeCheckDistance(c CmdTradeCheckDistance) {
	p1 := z.playerByConn(c.ConnID)
	if p1 == nil || p1.HP <= 0 {
		c.Callback(0, 0, "", nil, 0, 0, "", nil, false, "invalid player")
		return
	}
	p2 := z.slab.Get(EntityID(c.TargetEntityID))
	if p2 == nil || p2.Kind != KindPlayer || p2.HP <= 0 || p1 == p2 {
		c.Callback(0, 0, "", nil, 0, 0, "", nil, false, "invalid trade target")
		return
	}
	if dist2D(p1.X, p1.Y, p2.X, p2.Y) > 5.0 {
		c.Callback(0, 0, "", nil, 0, 0, "", nil, false, "target is too far")
		return
	}
	c.Callback(p1.charID, uint32(p1.ID), p1.Name, p1.conn, p2.charID, uint32(p2.ID), p2.Name, p2.conn, true, "")
}

func (z *Zone) onCheckGuardianProximity(c CmdCheckGuardianProximity) {
	p := z.playerByConn(c.ConnID)
	if p == nil || p.HP <= 0 {
		c.Callback(false, "player not found")
		return
	}
	found := false
	z.slab.Each(func(e *Entity) {
		if !found && e.Kind == KindNPC && e.Vnum == 9006 {
			if dist2D(p.X, p.Y, e.X, e.Y) <= NpcInteractionRange {
				found = true
			}
		}
	})
	if !found {
		c.Callback(false, "You must speak to the Village Guardian to create a guild.")
		return
	}
	c.Callback(true, "")
}

func (z *Zone) onTradeApply(c CmdTradeApply) {
	p := z.playerByConn(c.ConnID)
	if p == nil {
		return
	}
	p.gold = c.Gold
	p.inventory = nil
	p.ResetInventoryGrid()
	set := z.data.Current()
	for _, it := range c.Items {
		if it.Window != db.WindowInventory {
			continue
		}
		proto := set.Items[it.Vnum]
		width := 1
		if proto != nil && proto.Width > 0 {
			width = proto.Width
		}
		height := 1
		if proto != nil && proto.Height > 0 {
			height = proto.Height
		}
		entry := InventoryEntry{
			InstanceID:  it.InstanceID,
			Vnum:        it.Vnum,
			Count:       it.Count,
			Window:      it.Window,
			Slot:        it.Slot,
			RefineLevel: it.RefineLevel,
			Sockets:     it.Sockets,
			Attrs:       it.Attrs,
			Width:       width,
			Height:      height,
		}
		p.inventory = append(p.inventory, entry)
		p.MarkGrid(it.Slot, width, height, it.InstanceID)
	}
	if p.conn != nil {
		p.conn.Send(&protocol.GoldUpdate{Gold: uint64(p.gold)})
		z.sendInventory(p)
	}
}

func (z *Zone) sendInventory(p *Entity) {
	if p.conn == nil {
		return
	}
	set := z.data.Current()
	slots := make([]protocol.InvSlot, 0, len(p.inventory))
	for _, it := range p.inventory {
		slots = append(slots, protocol.InvSlot{
			Window:      uint8(it.Window),
			Slot:        uint16(it.Slot),
			InstanceID:  uint64(it.InstanceID),
			Vnum:        uint32(it.Vnum),
			Count:       uint32(it.Count),
			Name:        itemName(set, it.Vnum),
			RefineLevel: uint8(it.RefineLevel),
			Width:       uint8(it.Width),
			Height:      uint8(it.Height),
			Socket0:     uint32(it.Sockets[0]),
			Socket1:     uint32(it.Sockets[1]),
			Socket2:     uint32(it.Sockets[2]),
			AttrType0:   it.Attrs[0].Type,
			AttrVal0:    it.Attrs[0].Value,
			AttrType1:   it.Attrs[1].Type,
			AttrVal1:    it.Attrs[1].Value,
			AttrType2:   it.Attrs[2].Type,
			AttrVal2:    it.Attrs[2].Value,
			AttrType3:   it.Attrs[3].Type,
			AttrVal3:    it.Attrs[3].Value,
			AttrType4:   it.Attrs[4].Type,
			AttrVal4:    it.Attrs[4].Value,
		})
	}
	p.conn.Send(&protocol.Inventory{Slots: slots})
}
